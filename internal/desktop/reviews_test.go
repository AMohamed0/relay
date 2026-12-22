package desktop

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AMohamed0/relay/internal/storage"
)

const reviewPage = `<!doctype html><html><head><title>Plan &amp;
  layout</title></head><body><button>Send</button><script>const row = '<img src="x.png">'</script></body></html>`

// reviewer is a session that can make pages, and what reads them. Only the
// ports in serving belong to it.
func reviewer(t *testing.T, ctx context.Context) (r *Reviews, folder, temporary string, serving map[int]string) {
	t.Helper()
	b := newBench(t, ctx)
	if err := b.backend.Store.CreateSession(ctx, storage.Session{ID: "one", Workspace: b.workspace.ID, Provider: "claude", Title: "Plan", Mode: "manual", Created: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	temporary, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	serving = map[int]string{}
	return &Reviews{Backend: b.backend, temporary: []string{temporary}, owner: func(_ context.Context, port int) (string, error) {
		if session := serving[port]; session != "" {
			return session, nil
		}
		return "", errors.New("nobody's")
	}}, b.workspace.Path, temporary, serving
}

func portOf(t *testing.T, address string) int {
	t.Helper()
	at, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(at.Port())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func TestOnlyPageFilesTheSessionMadeOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r, folder, temporary, _ := reviewer(t, ctx)
	elsewhere, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(path string) string {
		t.Helper()
		if err := os.WriteFile(path, []byte(reviewPage), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	inFolder, inTemporary := write(filepath.Join(folder, "plan one.html")), write(filepath.Join(temporary, "plan.htm"))
	for _, address := range []string{inFolder, "plan one.html", "file://" + strings.ReplaceAll(inFolder, " ", "%20"), inTemporary} {
		page, err := r.Open(ctx, "one", address)
		if err != nil || page.HTML != reviewPage || page.Title != "Plan & layout" || (page.Address != inFolder && page.Address != inTemporary) {
			t.Errorf("Open(%q) = %q at %q, %v", address, page.Title, page.Address, err)
		}
	}

	old := write(filepath.Join(folder, "docs.html"))
	if err := os.Chtimes(old, time.Time{}, time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	outside := write(filepath.Join(elsewhere, "other.html"))
	link := filepath.Join(temporary, "link.html")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(temporary, "secret.txt")
	write(secret)
	disguised := filepath.Join(temporary, "disguised.html")
	if err := os.Symlink(secret, disguised); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(temporary, "directory.html")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	large := write(filepath.Join(temporary, "large.html"))
	if err := os.Truncate(large, maxPage+1); err != nil {
		t.Fatal(err)
	}
	for what, address := range map[string]string{
		"a page from before the session": old, "a page elsewhere": outside, "a link to a page elsewhere": link,
		"a file that is not a page": secret, "a link to one": disguised, "a folder": directory, "a page that is too large": large,
		"a page that is not there": filepath.Join(temporary, "gone.html"), "a path out of the folder": "../../other.html",
		"another host's file": "file://example.com" + inTemporary, "a secure address": "https://localhost/plan.html", "a script": "javascript:alert(1)//.html",
	} {
		if page, err := r.Open(ctx, "one", address); err == nil || page.HTML != "" {
			t.Errorf("%s opened: %+v, %v", what, page.Address, err)
		}
	}
	if _, err := r.Open(ctx, "nobody", inFolder); err == nil {
		t.Error("a page opened for a session that is not there")
	}
}

func TestOnlyPagesTheSessionServesOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r, _, _, serving := reviewer(t, ctx)
	asked := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, reviewPage)
	}))
	defer other.Close()
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch q.URL.Path {
		case "/", "/fonts":
			if q.URL.Path == "/fonts" {
				_, _ = io.WriteString(w, `<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Inter"><img src="data:image/gif;base64,R0">`)
			}
			_, _ = io.WriteString(w, reviewPage)
		case "/moved":
			http.Redirect(w, q, "/", http.StatusFound)
		case "/away":
			http.Redirect(w, q, other.URL, http.StatusFound)
		case "/app":
			_, _ = io.WriteString(w, `<div id="app"></div><script type="module" src="/src/main.tsx"></script>`)
		case "/styled":
			_, _ = io.WriteString(w, `<link rel="stylesheet" href="/style.css">`+reviewPage)
		case "/data":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{}`)
		default:
			http.NotFound(w, q)
		}
	}))
	defer own.Close()
	serving[portOf(t, own.URL)], serving[portOf(t, other.URL)] = "one", "another"

	for _, path := range []string{"/", "/moved", "/fonts"} {
		if page, err := r.Open(ctx, "one", own.URL+path); err != nil || page.Title != "Plan & layout" || !strings.HasSuffix(page.HTML, reviewPage) || page.Address != own.URL+path {
			t.Errorf("%s: %+v, %v", path, page, err)
		}
	}
	if page, err := r.Open(ctx, "one", strings.Replace(own.URL, "127.0.0.1", "localhost", 1)); err != nil || page.HTML != reviewPage {
		t.Errorf("by the name localhost: %+v, %v", page, err)
	}
	// What is not the session's page, or needs more than itself, is for the browser.
	for _, address := range []string{
		other.URL, own.URL + "/away", own.URL + "/app", own.URL + "/styled", own.URL + "/data", own.URL + "/nothing",
		"http://example.com/", "http://192.168.0.1:8080/", "http://localhost/", "http://me@127.0.0.1:" + strconv.Itoa(portOf(t, own.URL)) + "/",
		"http://localhost.example.com:" + strconv.Itoa(portOf(t, own.URL)) + "/",
	} {
		if page, err := r.Open(ctx, "one", address); err != nil || page != (Page{}) {
			t.Errorf("Open(%q) = %+v, %v; want it left to the browser", address, page, err)
		}
	}
	if asked != 0 {
		t.Errorf("a server that is not the session's was asked %d times", asked)
	}
}

func TestAPagesAnswersReachOnlyTheSessionsOwnServerAndOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r, _, temporary, serving := reviewer(t, ctx)
	var took []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, reviewPage)
			return
		}
		body, _ := io.ReadAll(q.Body)
		took = append(took, q.Method+" "+q.URL.Path+" "+q.Header.Get("Content-Type")+" "+q.Header.Get("Origin")+" "+string(body))
		if q.URL.Path == "/away" {
			http.Redirect(w, q, "http://example.com/", http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	own, other := httptest.NewServer(handler), httptest.NewServer(handler)
	defer other.Close()
	serving[portOf(t, own.URL)], serving[portOf(t, other.URL)] = "one", "another"

	defer own.Close()
	opened, err := r.Open(ctx, "one", own.URL+"/plan")
	if err != nil || opened.HTML == "" {
		t.Fatal(err)
	}
	said, err := r.Submit(ctx, "one", opened.Address, "/submit", "application/json", `{"a":1}`)
	if want := (Reply{Delivered: true, Status: 201, Type: "application/json", Body: `{"ok":true}`}); err != nil || said != want {
		t.Errorf("Submit = %+v, %v", said, err)
	}
	// A file cannot post even when it names the server in full.
	if said, err := r.Submit(ctx, "one", filepath.Join(temporary, "plan.html"), own.URL+"/submit", "", "b"); err != nil || said.Delivered {
		t.Errorf("from a file: %+v, %v", said, err)
	}
	if said, err := r.Submit(ctx, "one", opened.Address, "/away", "", "c"); err != nil || said.Status != http.StatusTemporaryRedirect {
		t.Errorf("sent on elsewhere: %+v, %v", said, err)
	}
	want := []string{`POST /submit application/json ` + own.URL + ` {"a":1}`, "POST /away  " + own.URL + " c"}
	if strings.Join(took, "\n") != strings.Join(want, "\n") {
		t.Errorf("the server took %q, want %q", took, want)
	}
	// Nothing leaves this Mac.
	if _, err := r.Submit(ctx, "one", opened.Address, "https://example.com/submit", "", "d"); err == nil {
		t.Error("answers were sent out of this Mac")
	}
	if _, err := r.Submit(ctx, "one", opened.Address, "/submit", "", strings.Repeat("e", maxAnswer+1)); err == nil {
		t.Error("answers of any size were sent")
	}
	// With no server of its own, the window has to send them as a message.
	own.Close()
	for _, at := range [][2]string{{opened.Address, "/submit"}, {other.URL, "/submit"}, {filepath.Join(temporary, "plan.html"), "/submit"}} {
		if said, err := r.Submit(ctx, "one", at[0], at[1], "", "f"); err != nil || said.Delivered {
			t.Errorf("Submit from %q = %+v, %v; want nothing delivered", at[0], said, err)
		}
	}
	if len(took) != len(want) {
		t.Errorf("something else was delivered: %q", took[len(want):])
	}
}

func TestTheNearestProgramThatNamesASessionDecides(t *testing.T) {
	started := map[int]struct {
		session string
		parent  int
	}{5: {"", 4}, 4: {"worker", 3}, 3: {"lead", 1}, 9: {"", 1}, 7: {"", 7}}
	look := func(pid int) (string, int, error) { return started[pid].session, started[pid].parent, nil }
	if found, err := sessionAmong(5, look); err != nil || found != "worker" {
		t.Errorf("found %q, %v", found, err)
	}
	for _, pid := range []int{9, 7, 1} {
		if found, err := sessionAmong(pid, look); err == nil {
			t.Errorf("program %d belongs to %q", pid, found)
		}
	}
}

func TestReviewSubmissionsStayOnTheOpenedOrigin(t *testing.T) {
	ctx := context.Background()
	r, folder, _, serving := reviewer(t, ctx)
	var calls atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, "private response")
	}))
	defer other.Close()
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, reviewPage)
			return
		}
		if q.URL.Path == "/redirect" {
			http.Redirect(w, q, other.URL+"/receive", http.StatusTemporaryRedirect)
			return
		}
		calls.Add(1)
	}))
	defer own.Close()
	serving[portOf(t, own.URL)], serving[portOf(t, other.URL)] = "one", "one"
	opened, err := r.Open(ctx, "one", own.URL+"/plan")
	if err != nil || opened.HTML == "" {
		t.Fatal(err)
	}
	for _, target := range []string{other.URL + "/receive", strings.TrimPrefix(other.URL, "http:") + "/receive", strings.Replace(own.URL, "127.0.0.1", "localhost", 1), strings.Replace(own.URL, "http:", "https:", 1)} {
		if reply, err := r.Submit(ctx, "one", opened.Address, target, "", "answer"); err == nil || reply != (Reply{}) {
			t.Errorf("cross-origin target %s returned %+v, %v", target, reply, err)
		}
	}
	if reply, _ := r.Submit(ctx, "one", other.URL, "/receive", "", "answer"); reply != (Reply{}) {
		t.Errorf("unopened address returned %+v", reply)
	}
	if reply, err := r.Submit(ctx, "one", opened.Address, "/redirect", "", "answer"); err != nil || reply.Status != http.StatusTemporaryRedirect {
		t.Errorf("redirect: %+v, %v", reply, err)
	}
	path := filepath.Join(folder, "plan.html")
	if err := os.WriteFile(path, []byte(reviewPage), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := r.Open(ctx, "one", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{file.Address, opened.Address} {
		if reply, err := r.Submit(ctx, "one", base, own.URL+"/receive", "", "answer"); err != nil || reply != (Reply{}) {
			t.Errorf("after file open: %+v, %v", reply, err)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("received %d unauthorized requests", n)
	}
}
