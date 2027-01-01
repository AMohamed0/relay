//go:build appsmoke

// Command appsmoke runs the real app, wired exactly as people run it, without
// showing anything: the window stays hidden and has no Dock icon. The test
// that starts it sends JavaScript on standard input, one JSON string a line,
// and reads what each piece reports back on standard output.
//
// A request to /__smoke/size gives the window a new size. One to
// /__smoke/reach is counted, for a page that must not reach the app, and
// /__smoke/reached says how many came.
//
// Its environment says where it differs from a real run: RELAY_SMOKE_SUPPORT
// keeps the database and core out of the person's own data, and the optional
// RELAY_SMOKE_SOCKET, RELAY_SMOKE_PROVIDERS and RELAY_SMOKE_HOME swap in a
// throwaway core, stand-in providers and a scratch home folder.
package main

import (
	"bufio"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/AMohamed0/relay/internal/app"
	"github.com/AMohamed0/relay/internal/session"
)

func main() {
	options := app.Options{
		Hidden:  true,
		Support: os.Getenv("RELAY_SMOKE_SUPPORT"),
		Socket:  os.Getenv("RELAY_SMOKE_SOCKET"),
		Home:    os.Getenv("RELAY_SMOKE_HOME"),
		Chats:   os.Getenv("RELAY_SMOKE_CHATS"),
	}
	if options.Support == "" {
		log.Fatal("RELAY_SMOKE_SUPPORT must name a folder for this run's data")
	}
	if providers := os.Getenv("RELAY_SMOKE_PROVIDERS"); providers != "" {
		// The providers are the test's stand-ins. Git is the real one.
		options.Executable = func(name string) (string, error) {
			if name == "git" {
				return exec.LookPath("git")
			}
			return session.Find(providers, name)
		}
	}
	if host := os.Getenv("RELAY_SMOKE_HOST"); host != "" {
		// A stand-in provider is run by the test's own host, which shows
		// what it prints as a conversation.
		options.Host = func(provider string, flags []string) []string {
			return append([]string{host, provider}, flags...)
		}
	}
	var printing sync.Mutex
	var reached atomic.Int64
	var shown atomic.Pointer[application.WebviewWindow]
	// What a piece of JavaScript reports comes back as a request to the page's own server.
	options.Middleware = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/__smoke/blank" {
				// Let the test seed a saved layout after the old app has unloaded.
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				io.WriteString(w, `<!doctype html><title>Blank</title>`)
				return
			}
			if r.URL.Path == "/__smoke/reset" {
				// A page with none of the app on it, so nothing can save the
				// layout again between clearing it and loading the app afresh.
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				io.WriteString(w, `<!doctype html><title>Reset</title><script>localStorage.clear(); location.replace("/")</script>`)
				return
			}
			if r.URL.Path == "/__smoke/size" {
				// The test sizes the window as a person dragging its edge would.
				width, _ := strconv.Atoi(r.URL.Query().Get("width"))
				height, _ := strconv.Atoi(r.URL.Query().Get("height"))
				if window := shown.Load(); window != nil && width > 0 && height > 0 {
					window.SetSize(width, height)
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if r.URL.Path == "/__smoke/reach" {
				reached.Add(1)
				w.Header().Set("Access-Control-Allow-Origin", "*")
				w.WriteHeader(http.StatusOK)
				return
			}
			if r.URL.Path == "/__smoke/reached" {
				io.WriteString(w, strconv.FormatInt(reached.Load(), 10))
				return
			}
			if r.URL.Path != "/__smoke" {
				next.ServeHTTP(w, r)
				return
			}
			body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
			printing.Lock()
			os.Stdout.Write(append(body, '\n'))
			printing.Unlock()
			w.WriteHeader(http.StatusNoContent)
		})
	}
	options.Started = func(relay *application.App, window *application.WebviewWindow) {
		shown.Store(window)
		go func() {
			lines := bufio.NewScanner(os.Stdin)
			lines.Buffer(nil, 4<<20)
			for lines.Scan() {
				var script string
				if json.Unmarshal(lines.Bytes(), &script) == nil {
					window.ExecJS(script)
				}
			}
			relay.Quit()
		}()
	}
	if err := app.Run(options); err != nil {
		log.Fatal(err)
	}
}
