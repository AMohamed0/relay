//go:build frames

// Command frames opens the real window, wired as people run it but with its
// data in a throwaway folder, and measures how often the page draws: its
// animation frames, and the frames of a scroll the page makes itself, such
// as Jump to latest. It prints what it measured and quits. The window has to
// be on screen, since macOS draws a hidden window rarely or not at all.
// RELAY_REPORTER names the relay command, which an app bundle holds inside.
//
//	go build -o /tmp/relay ./cmd/relay
//	RELAY_REPORTER=/tmp/relay go run -tags frames,production ./tests/frames
package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/AMohamed0/relay/internal/app"
)

// measure runs in the page. It reports through the page's own server.
const measure = `(async () => {
  const wait = (ms) => new Promise((r) => setTimeout(r, ms));
  await wait(500);
  const raf = await new Promise((done) => {
    let n = 0, t0 = 0;
    const f = (t) => { if (!t0) t0 = t; n++; if (t - t0 < 1500) requestAnimationFrame(f); else done(Math.round((n - 1) / ((t - t0) / 1000))); };
    requestAnimationFrame(f);
  });
  const box = document.createElement("div");
  box.style.cssText = "position:fixed;inset:0;overflow:auto;z-index:2147483647;background:var(--base,#111)";
  box.innerHTML = '<div style="height:60000px"></div>';
  document.body.append(box);
  await wait(200);
  const times = [];
  let last = box.scrollTop;
  const t0 = performance.now();
  await new Promise((done) => {
    const s = (t) => { if (box.scrollTop !== last) { times.push(t); last = box.scrollTop; } if (t - t0 < 2500) requestAnimationFrame(s); else done(); };
    requestAnimationFrame(s);
    box.scrollTo({ top: 50000, behavior: "smooth" });
  });
  const span = times[times.length - 1] - times[0];
  await fetch("/__frames", { method: "POST", body: JSON.stringify({ animationFramesPerSecond: raf, smoothScrollFrames: times.length, smoothScrollMs: Math.round(span), smoothScrollFramesPerSecond: Math.round((times.length - 1) / (span / 1000)) }) });
})()`

func main() {
	support, err := os.MkdirTemp("/tmp", "rf-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(support)
	home, err := os.MkdirTemp("/tmp", "rfh-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(home)
	var relay *application.App
	options := app.Options{Support: support, Home: home}
	options.Middleware = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/__frames" {
				next.ServeHTTP(w, r)
				return
			}
			body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
			fmt.Println(string(body))
			w.WriteHeader(http.StatusNoContent)
			go relay.Quit()
		})
	}
	options.Started = func(started *application.App, window *application.WebviewWindow) {
		relay = started
		go func() {
			// The page loads, and the window takes its place on the screen.
			time.Sleep(4 * time.Second)
			window.Focus()
			window.ExecJS(measure)
		}()
		go func() {
			time.Sleep(30 * time.Second)
			log.Print("the page never reported")
			started.Quit()
		}()
	}
	if err := app.Run(options); err != nil {
		log.Fatal(err)
	}
}
