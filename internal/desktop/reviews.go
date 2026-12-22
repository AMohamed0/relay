package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/AMohamed0/relay/internal/storage"
)

// Reviews reads the pages a session makes for the person, so that the window
// can show one beside the conversation. A page is whatever an agent wrote, so
// it is not trusted: only one that this session made or serves on this Mac is
// read, and the window draws it sealed off (frontend/src/Review.tsx).
type Reviews struct {
	Backend *Backend

	// Each session has one review pane. Only the last served page opened
	// there may submit to a server. Opening a file revokes that binding.
	opened sync.Map // session ID -> page address

	// owner overrides finding the session whose program serves a port, in tests.
	owner func(ctx context.Context, port int) (string, error)
	// temporary overrides where temporary files are, in tests.
	temporary []string
}

// Page is a page a session made, as the window shows it.
type Page struct {
	// Address is where the page is: a web address on this Mac, or the full
	// path of a file. It is empty for a page that is not this session's, or
	// that needs more than itself, which belongs in the person's browser.
	Address string `json:"address"`
	Title   string `json:"title"`
	HTML    string `json:"html"`
}

// Reply is what a page's own server said to what the page sent it.
type Reply struct {
	// Delivered is false when no server of the session's is there to take it.
	Delivered bool   `json:"delivered"`
	Status    int    `json:"status"`
	Type      string `json:"type"`
	Body      string `json:"body"`
}

const (
	maxPage   = 16 << 20
	maxAnswer = 1 << 20
	pageWait  = 15 * time.Second
)

var (
	errNotAPage = errors.New("That is not a page Relay can open: it opens .html files and pages served on this Mac.")
	errNotMade  = errors.New("Relay opens only pages this session made, in its own folder or a temporary one.")
	errTooBig   = errors.New("That page is too large to open in Relay.")
)

// Open reads a page a session named. A page served by something other than
// the session comes back empty, for the browser.
func (r *Reviews) Open(ctx context.Context, session, address string) (Page, error) {
	stored, err := r.Backend.Store.Session(ctx, session)
	if err != nil {
		return Page{}, errors.New("That session is no longer in Relay.")
	}
	at, err := url.Parse(address)
	if err != nil || at.Scheme != "http" {
		path, body, err := r.file(ctx, stored, address)
		if err != nil {
			return Page{}, err
		}
		r.opened.Delete(session)
		return Page{Address: path, Title: titleOf(body, filepath.Base(path)), HTML: body}, nil
	}
	if !r.serves(ctx, session, at) {
		return Page{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, pageWait)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, at.String(), nil)
	if err != nil {
		return Page{}, errNotAPage
	}
	request.Header.Set("Accept", "text/html")
	answer, err := local(at).Do(request)
	if err != nil {
		return Page{}, errors.New("The page's server did not answer.")
	}
	defer answer.Body.Close()
	kind, _, _ := mime.ParseMediaType(answer.Header.Get("Content-Type"))
	if answer.StatusCode != http.StatusOK || kind != "text/html" {
		return Page{}, nil
	}
	body, err := limited(answer.Body, maxPage)
	if err != nil {
		return Page{}, err
	}
	if !selfContained(body) {
		return Page{}, nil
	}
	r.opened.Store(session, at.String())
	return Page{Address: at.String(), Title: titleOf(body, at.Host), HTML: body}, nil
}

// Submit gives what the person sent from a page to the page's own server.
// Nothing is delivered when that server has gone, or for a page that is a
// file: the window then offers to send it as a message. It never retries, so
// one answer is never taken twice.
func (r *Reviews) Submit(ctx context.Context, session, page, target, kind, body string) (Reply, error) {
	if len(body) > maxAnswer {
		return Reply{}, errors.New("The page's answers are too large to send.")
	}
	opened, ok := r.opened.Load(session)
	if !ok || opened != page {
		return Reply{}, nil
	}
	base, err := url.Parse(page)
	if err != nil || base.Scheme != "http" || !loopback(base) {
		return Reply{}, errNotAPage
	}
	at, err := base.Parse(target)
	if err != nil {
		return Reply{}, errors.New("The page sent its answers to an address that cannot be read.")
	}
	if !sameOrigin(base, at) {
		return Reply{}, errors.New("The page tried to send answers to a different server. Nothing was sent.")
	}
	if !r.serves(ctx, session, at) {
		return Reply{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, pageWait)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, at.String(), strings.NewReader(body))
	if err != nil {
		return Reply{}, err
	}
	if kind != "" {
		request.Header.Set("Content-Type", kind)
	}
	request.Header.Set("Origin", base.Scheme+"://"+base.Host)
	answer, err := local(at).Do(request)
	var dial *net.OpError
	switch {
	case errors.As(err, &dial) && dial.Op == "dial":
		return Reply{}, nil
	case err != nil:
		return Reply{}, errors.New("The page's server took the answers but did not reply. Check the conversation before sending them again.")
	}
	defer answer.Body.Close()
	said, err := limited(answer.Body, maxAnswer)
	if err != nil {
		said = ""
	}
	return Reply{Delivered: true, Status: answer.StatusCode, Type: answer.Header.Get("Content-Type"), Body: said}, nil
}

// Browser opens a page of the session's in the person's browser, for what a
// sealed page cannot do.
func (r *Reviews) Browser(ctx context.Context, session, address string) error {
	stored, err := r.Backend.Store.Session(ctx, session)
	if err != nil {
		return errors.New("That session is no longer in Relay.")
	}
	app := application.Get()
	if app == nil {
		return errors.New("Relay is not running.")
	}
	if at, err := url.Parse(address); err == nil && at.Scheme == "http" {
		if !loopback(at) {
			return errNotAPage
		}
		return app.Browser.OpenURL(at.String())
	}
	path, _, err := r.file(ctx, stored, address)
	if err != nil {
		return err
	}
	return app.Browser.OpenFile(path)
}

// file reads a page the session wrote: an .html file in the session's folder
// or a temporary one, changed since the session began. Links are followed
// first, so a page cannot stand for a file elsewhere.
func (r *Reviews) file(ctx context.Context, session storage.Session, address string) (string, string, error) {
	path := address
	if at, err := url.Parse(address); err == nil && at.Scheme != "" {
		if at.Scheme != "file" || (at.Host != "" && at.Host != "localhost") {
			return "", "", errNotAPage
		}
		path = at.Path
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		path = filepath.Join(r.Backend.Home, rest)
	}
	if !page(path) {
		return "", "", errNotAPage
	}
	folder, err := (&Workspaces{Backend: r.Backend}).sessionFolder(ctx, session.Workspace, session.ID)
	if err != nil {
		return "", "", err
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(folder, path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", "", errors.New("That page is no longer there.")
	}
	if !page(real) {
		return "", "", errNotAPage
	}
	roots := r.temporary
	if roots == nil {
		roots = []string{os.TempDir(), "/tmp"}
	}
	for _, root := range append([]string{folder}, roots...) {
		root, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(root, real)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		body, err := readPage(root, rel, session.Created)
		return real, body, err
	}
	return "", "", errNotMade
}

func readPage(root, rel string, since time.Time) (string, error) {
	// Opened from its root, the file cannot be swapped for a link out of it.
	// A named pipe is turned away before it is opened, since opening waits.
	inside, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer inside.Close()
	if info, err := inside.Stat(rel); err != nil || !info.Mode().IsRegular() {
		return "", errNotAPage
	}
	f, err := inside.Open(rel)
	if err != nil {
		return "", errors.New("That page could not be read.")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errNotAPage
	}
	// File systems keep whole seconds at worst.
	if info.ModTime().Before(since.Truncate(time.Second)) {
		return "", errNotMade
	}
	return limited(f, maxPage)
}

// serves reports whether an address is on this Mac and the program listening
// there belongs to the session.
func (r *Reviews) serves(ctx context.Context, session string, at *url.URL) bool {
	port, err := strconv.Atoi(at.Port())
	if err != nil || !loopback(at) || at.User != nil {
		return false
	}
	owner := r.owner
	if owner == nil {
		owner = sessionServing
	}
	found, err := owner(ctx, port)
	return err == nil && found != "" && found == session
}

func loopback(at *url.URL) bool {
	switch at.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func page(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm":
		return true
	}
	return false
}

// Host includes the port. Loopback aliases are distinct browser origins.
func sameOrigin(base, target *url.URL) bool {
	return target.Scheme == base.Scheme && target.Host == base.Host && target.User == nil && target.Opaque == ""
}

// local is a client that reaches only the port of one address, on this Mac:
// no proxy, no name looked up, and no redirect to anywhere else.
func local(at *url.URL) *http.Client {
	hosts := []string{"127.0.0.1", "::1"}
	if name := at.Hostname(); name != "localhost" {
		hosts = []string{name}
	}
	return &http.Client{
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var conn net.Conn
				var err error
				for _, host := range hosts {
					if conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, at.Port())); err == nil {
						break
					}
				}
				return conn, err
			},
		},
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if !sameOrigin(at, next.URL) || next.Method != via[0].Method || len(via) > 3 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

func limited(from io.Reader, most int64) (string, error) {
	body, err := io.ReadAll(io.LimitReader(from, most+1))
	if err != nil {
		return "", errors.New("That page could not be read.")
	}
	if int64(len(body)) > most {
		return "", errTooBig
	}
	return strings.ToValidUTF8(string(bytes.TrimPrefix(body, []byte("\ufeff"))), "\ufffd"), nil
}

var (
	pageTitle   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	pageScripts = regexp.MustCompile(`(?is)(<script\b[^>]*>).*?</script>`)
	pageRemarks = regexp.MustCompile(`(?s)<!--.*?-->`)
	pageParts   = regexp.MustCompile(`(?is)<(?:script|img|iframe|video|audio|source|embed)\b[^>]*?\ssrc\s*=\s*["']?([^"'\s>]+)`)
	pageLinks   = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	pageSheet   = regexp.MustCompile(`(?is)\srel\s*=\s*["']?(?:stylesheet|modulepreload)\b`)
	pageFonts   = regexp.MustCompile(`(?is)\shref\s*=\s*["']?(?:https:)?//fonts\.(?:googleapis|bunny)\.(?:com|net)/`)
)

// selfContained reports whether a served page holds everything it shows. One that
// loads its scripts, styles or pictures, such as the app a session is
// building, would come out broken in a sealed frame. Fonts can be missed.
func selfContained(body string) bool {
	markup := pageScripts.ReplaceAllString(pageRemarks.ReplaceAllString(body, ""), "$1")
	for _, part := range pageParts.FindAllStringSubmatch(markup, -1) {
		if from := strings.ToLower(part[1]); !strings.HasPrefix(from, "data:") && !strings.HasPrefix(from, "blob:") {
			return false
		}
	}
	for _, link := range pageLinks.FindAllString(markup, -1) {
		if pageSheet.MatchString(link) && !pageFonts.MatchString(link) {
			return false
		}
	}
	return true
}

func titleOf(body, otherwise string) string {
	if found := pageTitle.FindStringSubmatch(body); found != nil {
		if words := strings.Join(strings.Fields(html.UnescapeString(found[1])), " "); words != "" {
			if letters := []rune(words); len(letters) > 80 {
				words = strings.TrimSpace(string(letters[:79])) + "…"
			}
			return words
		}
	}
	return otherwise
}

// sessionAmong names the session a program belongs to, from what the program
// and those that started it were given to run with. Relay tells each
// session's provider its ID that way, and what the provider starts inherits
// it. The nearest one that says anything decides.
func sessionAmong(pid int, look func(pid int) (session string, parent int, err error)) (string, error) {
	for range 32 {
		if pid <= 1 {
			break
		}
		session, parent, err := look(pid)
		if err != nil {
			return "", err
		}
		if session != "" {
			return session, nil
		}
		pid = parent
	}
	return "", fmt.Errorf("no session's program")
}
