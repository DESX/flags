package app

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

var testTool = Tool{Name: "demo", DefaultPort: 8080}

func load(t *testing.T, dir string, args ...string) (Config, error) {
	t.Helper()
	return LoadConfig(testTool, args, dir, io.Discard)
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestConfigDefaults(t *testing.T) {
	dir := t.TempDir()
	c, err := load(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Bind != "localhost" || c.Port != 8080 || !c.OpenBrowser || !c.DataIsDefault || c.File != "" {
		t.Errorf("unexpected defaults %+v", c)
	}
	if filepath.Base(c.Data) != "demo.json" || c.SearchedFile != filepath.Join(dir, "demo.conf") {
		t.Errorf("unexpected paths %+v", c)
	}
}

func TestConfigPrecedence(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "demo.conf"),
		"\xef\xbb\xbf# comment\r\n\r\nbind = 0.0.0.0\r\nport=9000\r\ndata = \"my data/d.json\"\r\nopen_browser = no\r\n")
	c, err := load(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Bind: "0.0.0.0", Port: 9000, Data: filepath.Join(dir, "my data", "d.json"), File: filepath.Join(dir, "demo.conf")}
	if c != want {
		t.Errorf("from file: %+v, want %+v", c, want)
	}

	c, err = load(t, dir, "--port", "9001", "--bind", "127.0.0.1", "--data", "x.json", "--no-open=false")
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 9001 || c.Bind != "127.0.0.1" || c.Data != filepath.Join(dir, "x.json") || !c.OpenBrowser {
		t.Errorf("flags did not override the file: %+v", c)
	}
}

func TestExplicitConfigFile(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	write(t, filepath.Join(dir, "demo.conf"), "port = 1111\n")
	write(t, filepath.Join(other, "special.conf"), "data = d.json\n")
	c, err := load(t, dir, "--config", filepath.Join(other, "special.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 8080 || c.Data != filepath.Join(other, "d.json") {
		t.Errorf("unexpected %+v", c)
	}
	if _, err := load(t, dir, "--config", "missing.conf"); err == nil {
		t.Error("a missing --config file must be an error")
	}
}

func TestConfigErrors(t *testing.T) {
	for content, want := range map[string]string{
		"port = abc":         "line 1: port must be a number",
		"\nport = 70000":     "not between",
		"prot = 1":           `unknown setting "prot"`,
		"just text":          "key = value",
		"data =":             "no value",
		"open_browser = hmm": "true or false",
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "demo.conf"), content)
		if _, err := load(t, dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", content, err, want)
		}
	}
	for _, args := range [][]string{{"extra"}, {"--port", "0"}, {"--data", ""}, {"--bind", ""}, {"--nope"}} {
		if _, err := load(t, t.TempDir(), args...); err == nil {
			t.Errorf("%q: no error", args)
		}
	}
}

func TestSampleConfigIsValid(t *testing.T) {
	raw, err := os.ReadFile("../../flags.conf.example")
	if err != nil {
		t.Fatal(err)
	}
	c := Config{}
	if err := applyConfigFile(&c, raw); err != nil {
		t.Fatal(err)
	}
	if c != (Config{Bind: "localhost", Port: 8080, OpenBrowser: true}) {
		t.Errorf("the sample should show the defaults, got %+v", c)
	}
}

func TestListenSkipsBusyPort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	listeners, got, err := Listen("localhost", port)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range listeners {
		defer l.Close()
		if l.Addr().(*net.TCPAddr).Port != got {
			t.Errorf("listeners disagree on the port: %v, want %d", l.Addr(), got)
		}
	}
	if got == port {
		t.Errorf("reused busy port %d", port)
	}
	if _, _, err := Listen("203.0.113.1", port); err == nil {
		t.Error("listening on a foreign address succeeded")
	}
}

func TestListenOnExactlyWhatWasAsked(t *testing.T) {
	listeners, port, err := Listen("0.0.0.0", 20000)
	if err != nil {
		t.Fatal(err)
	}
	defer listeners[0].Close()
	if got, want := listeners[0].Addr().String(), fmt.Sprintf("0.0.0.0:%d", port); got != want || len(listeners) != 1 {
		t.Errorf("listening on %s, want %s", got, want)
	}
}

func TestBrowseURL(t *testing.T) {
	for bind, want := range map[string]string{
		"localhost": "http://localhost:80", "0.0.0.0": "http://localhost:80", "::": "http://localhost:80",
		"127.0.0.1": "http://127.0.0.1:80", "::1": "http://[::1]:80", "192.168.1.5": "http://192.168.1.5:80",
	} {
		if got := browseURL(bind, 80); got != want {
			t.Errorf("browseURL(%q) = %q, want %q", bind, got, want)
		}
	}
}

func TestBrowserCommand(t *testing.T) {
	for goos, want := range map[string]string{
		"windows": "rundll32 url.dll,FileProtocolHandler U", "darwin": "open U", "linux": "xdg-open U",
	} {
		name, args := browserCommand(goos, "U")
		if got := strings.Join(append([]string{name}, args...), " "); got != want {
			t.Errorf("%s: %q, want %q", goos, got, want)
		}
	}
}

func TestGuard(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	for _, c := range []struct {
		name                              string
		loopback                          bool
		method, host, origin, contentType string
		want                              int
	}{
		{"plain get", true, "GET", "localhost:8080", "", "", 200},
		{"ipv6 get", true, "GET", "[::1]:8080", "", "", 200},
		{"rebinding", true, "GET", "evil.example:8080", "", "", 403},
		{"other name on a public address", false, "GET", "box.lan:8080", "", "", 200},
		{"own post", true, "POST", "localhost:8080", "http://localhost:8080", "application/json", 200},
		{"post with charset", true, "POST", "localhost", "", "application/json; charset=utf-8", 200},
		{"cross-site post", true, "POST", "localhost:8080", "https://evil.example", "application/json", 403},
		{"other local port", true, "DELETE", "localhost:8080", "http://localhost:9999", "", 403},
		{"opaque origin", true, "DELETE", "localhost:8080", "null", "", 403},
		{"form post", true, "POST", "localhost:8080", "", "text/plain", 415},
		{"delete", true, "DELETE", "localhost:8080", "", "", 200},
		{"cross-site patch", true, "PATCH", "localhost:8080", "https://evil.example", "application/json", 403},
		{"cross-site put", true, "PUT", "localhost:8080", "https://evil.example", "application/json", 403},
		{"upper-case host", true, "GET", "LOCALHOST:8080", "", "", 200},
		{"upper-case origin", true, "POST", "localhost:8080", "http://LOCALHOST:8080", "application/json", 200},
		{"rebinding on 127.0.0.1", true, "GET", "evil.example", "", "", 403},
	} {
		r := httptest.NewRequest(c.method, "/api/x", nil)
		r.Host = c.host
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		r.Header.Set("Content-Type", c.contentType)
		w := httptest.NewRecorder()
		guard(c.loopback, ok).ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s: status %d, want %d", c.name, w.Code, c.want)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s: security headers missing: %v", c.name, w.Header())
		}
	}
}

func TestStaticHandler(t *testing.T) {
	h, err := staticHandler(fstest.MapFS{
		"index.html": {Data: []byte("home")}, "js/a.js": {Data: []byte("1")}, "x.odd": {Data: []byte("?")},
	})
	if err != nil {
		t.Fatal(err)
	}
	get := func(path, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := get("/", ""); w.Code != 200 || w.Body.String() != "home" || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("index: %d %q %v", w.Code, w.Body, w.Header())
	}
	js := get("/js/a.js", "")
	if got := js.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control %q: an upgrade would not show until the cache expires", got)
	}
	if js.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Errorf("script type %q", js.Header().Get("Content-Type"))
	}
	if w := get("/js/a.js", js.Header().Get("ETag")); w.Code != http.StatusNotModified {
		t.Errorf("unchanged file: status %d", w.Code)
	}
	if w := get("/x.odd", ""); w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Errorf("unknown type %q", w.Header().Get("Content-Type"))
	}
	for _, path := range []string{"/js/", "/js", "/nope"} {
		if w := get(path, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s: status %d", path, w.Code)
		}
	}
}

func TestInstance(t *testing.T) {
	data := filepath.Join(t.TempDir(), "new", "d.json")
	if got := findRunning(data); got != "" {
		t.Errorf("found %q before anything ran", got)
	}
	id := newInstanceID()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, 200, instance{ID: id})
	}))
	if err := recordInstance(data, instance{URL: server.URL, ID: id}); err != nil {
		t.Fatal(err)
	}
	if got := findRunning(data); got != server.URL {
		t.Errorf("got %q, want %q", got, server.URL)
	}
	id = "a different program on the same port"
	if got := findRunning(data); got != "" {
		t.Errorf("mistook another program for this one: %q", got)
	}
	server.Close()
	if got := findRunning(data); got != "" {
		t.Errorf("found a dead instance: %q", got)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "deep", "f")
	for _, content := range []string{"one", "two"} {
		if err := WriteFileAtomic(path, []byte(content)); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != content {
			t.Errorf("got %q, want %q", got, content)
		}
	}
	link := filepath.Join(dir, "link")
	if os.Symlink(path, link) == nil {
		if err := WriteFileAtomic(link, []byte("three")); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != "three" {
			t.Error("the symlink was replaced instead of followed")
		}
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("leftover files: %v", entries)
	}
}

// failingFile is a temporary file that fails at one step, as on a full disk.
type failingFile struct {
	tempFile
	step string // "write", "sync" or "close"
}

var errDiskFull = errors.New("no space left on device")

func (f failingFile) Write(p []byte) (int, error) {
	if f.step == "write" {
		n, _ := f.tempFile.Write(p[:len(p)/2]) // a short write, then the error
		return n, errDiskFull
	}
	return f.tempFile.Write(p)
}

func (f failingFile) Sync() error {
	if f.step == "sync" {
		return errDiskFull
	}
	return f.tempFile.Sync()
}

func (f failingFile) Close() error {
	err := f.tempFile.Close()
	if f.step == "close" {
		return errDiskFull
	}
	return err
}

// A save that fails half way must leave the old file as it was, and nothing
// else behind it.
func TestFailedWriteKeepsTheOldFile(t *testing.T) {
	real := createTemp
	defer func() { createTemp = real }()
	for _, step := range []string{"write", "sync", "close"} {
		dir := t.TempDir()
		path := filepath.Join(dir, "f")
		write(t, path, "the old content")
		createTemp = func(dir, pattern string) (tempFile, error) {
			f, err := real(dir, pattern)
			if err != nil {
				return nil, err
			}
			return failingFile{f, step}, nil
		}
		if err := WriteFileAtomic(path, []byte("the new, longer content")); !errors.Is(err, errDiskFull) {
			t.Errorf("%s fails: got error %v", step, err)
		}
		if got, _ := os.ReadFile(path); string(got) != "the old content" {
			t.Errorf("%s fails: the file now holds %q", step, got)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 1 {
			t.Errorf("%s fails: leftover files %v", step, entries)
		}
	}
}

// "localhost" must hold both loopback addresses, or another program could take
// [::1] on the same port and get the browser's requests.
func TestListenOnLocalhostHoldsBothAddresses(t *testing.T) {
	probe, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skip("no IPv6 loopback here")
	}
	probe.Close()
	listeners, port, err := Listen("localhost", 20100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range listeners {
		defer l.Close()
		got = append(got, l.Addr().String())
	}
	want := []string{fmt.Sprintf("127.0.0.1:%d", port), fmt.Sprintf("[::1]:%d", port)}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("listening on %v, want %v", got, want)
	}
}

// The port asked for is kept as close as possible: the next free one, not any.
func TestListenTakesTheNextFreePort(t *testing.T) {
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	if port+portAttempts > 65535 {
		t.Skip("the busy port is too close to the end of the range")
	}
	listeners, got, err := Listen("127.0.0.1", port)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range listeners {
		l.Close()
	}
	if got <= port || got >= port+portAttempts {
		t.Errorf("got port %d, want one just after %d", got, port)
	}
}

func TestIsLoopback(t *testing.T) {
	for bind, want := range map[string]bool{
		"localhost": true, "127.0.0.1": true, "127.0.0.2": true, "::1": true,
		"0.0.0.0": false, "::": false, "192.168.1.5": false, "10.0.0.1": false, "box.lan": false, "": false,
	} {
		if got := isLoopback(bind); got != want {
			t.Errorf("isLoopback(%q) = %v, want %v", bind, got, want)
		}
	}
}
