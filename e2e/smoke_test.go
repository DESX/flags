// Package e2e tests the real, built program from the outside.
package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// binary is the program under test and version what it should report. Set
// FLAGS_TEST_BINARY to test a finished release binary instead of building one,
// and FLAGS_TEST_VERSION to the version it was built with.
var (
	binary  = os.Getenv("FLAGS_TEST_BINARY")
	version = "v0.0.0-test"
)

func TestMain(m *testing.M) {
	if binary != "" {
		path, err := filepath.Abs(binary) // tests start it from other folders
		if err != nil {
			panic(err)
		}
		binary, version = path, os.Getenv("FLAGS_TEST_VERSION")
		os.Exit(m.Run())
	}
	os.Exit(func() int {
		dir, err := os.MkdirTemp("", "flags-e2e-")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(dir)
		binary = filepath.Join(dir, "flags")
		if runtime.GOOS == "windows" {
			binary += ".exe"
		}
		build := exec.Command("go", "build", "-ldflags", "-X main.version="+version, "-o", binary, "..")
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := build.CombinedOutput(); err != nil {
			fmt.Printf("build failed: %v\n%s", err, out)
			return 1
		}
		return m.Run()
	}())
}

type server struct {
	url     string
	output  []string // startup lines up to and including "Open ..."
	process *os.Process
	stop    func()
}

// Go caches test results by the files a test looks at while it runs. The build
// happens in another process, so look at its inputs here too; otherwise a
// changed program could report an old pass.
var noteInputs = sync.OnceFunc(func() {
	for _, input := range []string{"../main.go", "../go.mod", "../THIRD_PARTY.md", "../internal", "../web"} {
		filepath.WalkDir(input, func(path string, _ fs.DirEntry, _ error) error {
			os.Stat(path)
			return nil
		})
	}
})

// start runs the binary in dir and waits until it announces its address.
func start(t *testing.T, dir string, args ...string) *server {
	t.Helper()
	noteInputs()
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	// Keep default locations inside the test's folder on every system.
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+dir, "HOME="+dir, "AppData="+dir, "PWD="+dir)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := &server{process: cmd.Process}
	stopped := false
	s.stop = func() {
		if stopped {
			return
		}
		stopped = true
		if runtime.GOOS == "windows" || cmd.Process.Signal(os.Interrupt) != nil {
			cmd.Process.Kill()
		}
		cmd.Wait()
	}
	t.Cleanup(s.stop)
	timer := time.AfterFunc(20*time.Second, func() { cmd.Process.Kill() })
	defer timer.Stop()
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		s.output = append(s.output, lines.Text())
		if url, ok := strings.CutPrefix(lines.Text(), "Open "); ok {
			s.url = url
			go io.Copy(io.Discard, stdout)
			return s
		}
	}
	t.Fatalf("the program never announced an address; output: %q", s.output)
	return nil
}

func (s *server) printed(line string) bool {
	for _, l := range s.output {
		if l == line {
			return true
		}
	}
	return false
}

// call does an API request, checks the status and decodes the reply into out.
func (s *server) call(t *testing.T, method, path string, body, out any, want int) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, s.url+path, reader)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
	}
}

func (s *server) get(t *testing.T, path string) (string, http.Header) {
	t.Helper()
	resp, err := http.Get(s.url + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status %d", path, resp.StatusCode)
	}
	return string(raw), resp.Header
}

type item struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	ParentID string  `json:"parentId"`
	FolderID string  `json:"folderId"`
	SetID    string  `json:"setId"`
	Visible  bool    `json:"visible"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
}

type state struct {
	Folders, Sets, Flags []item
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
}

func TestSmoke(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "my flags.json")
	port := freePort(t)
	s := start(t, dir, "--no-open", "--port", port, "--data", data)

	for _, want := range []string{
		"Version:  flags " + version,
		"Config:   none found, using defaults (looked for " + filepath.Join(dir, "flags.conf") + ")",
		"Data:     " + data,
		"Open http://localhost:" + port,
	} {
		if !s.printed(want) {
			t.Errorf("startup output lacks %q; got:\n%s", want, strings.Join(s.output, "\n"))
		}
	}

	page, header := s.get(t, "/")
	if !strings.Contains(page, "<title>flags</title>") || !strings.HasPrefix(header.Get("Content-Type"), "text/html") {
		t.Error("the index page is not what was expected")
	}
	for path, contentType := range map[string]string{
		"/js/app.js":                      "text/javascript",
		"/app.css":                        "text/css",
		"/vendor/cesium/Cesium.js":        "text/javascript",
		"/data/ne_110m_coastline.geojson": "application/geo+json",
		"/licenses":                       "text/plain",
	} {
		if _, header := s.get(t, path); !strings.HasPrefix(header.Get("Content-Type"), contentType) {
			t.Errorf("%s has type %q, want %q", path, header.Get("Content-Type"), contentType)
		}
	}

	var folder, set, flag item
	s.call(t, "POST", "/api/folders", map[string]any{"name": "Trips"}, &folder, 201)
	s.call(t, "POST", "/api/sets", map[string]any{"name": "Cities", "folderId": folder.ID}, &set, 201)
	s.call(t, "POST", "/api/flags", map[string]any{"name": "Paris", "setId": set.ID, "lat": 48.8, "lon": 2.3}, &flag, 201)
	s.call(t, "PATCH", "/api/flags/"+flag.ID, map[string]any{"lat": 48.8584}, &flag, 200)
	if flag.Lat != 48.8584 || flag.Lon != 2.3 || flag.Name != "Paris" {
		t.Errorf("unexpected flag after update: %+v", flag)
	}

	// A second start on the same data must point at the first one and exit.
	out, err := exec.Command(binary, "--no-open", "--data", data).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Already running") || !strings.Contains(string(out), "Open "+s.url) {
		t.Errorf("second start: %v\n%s", err, out)
	}

	// Everything survives a restart.
	s.stop()
	if runtime.GOOS != "windows" {
		if _, err := os.Stat(data + ".running"); !os.IsNotExist(err) {
			t.Error("the lock file was left behind")
		}
	}
	s = start(t, dir, "--no-open", "--port", port, "--data", data)
	var got state
	s.call(t, "GET", "/api/state", nil, &got, 200)
	if len(got.Folders) != 1 || len(got.Sets) != 1 || len(got.Flags) != 1 || got.Flags[0] != flag {
		t.Errorf("state after restart: %+v", got)
	}
}

func TestNoArguments(t *testing.T) {
	dir := t.TempDir()
	// Only a PATH without a browser opener, so that nothing pops up.
	t.Setenv("PATH", dir)
	if runtime.GOOS == "windows" {
		t.Skip("would open a real browser window")
	}
	s := start(t, dir)
	s.get(t, "/")
	// Starting it again, still without a browser, is not a failure either.
	again := exec.Command(binary)
	again.Dir = dir
	again.Env = []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "PATH=" + dir}
	if out, err := again.CombinedOutput(); err != nil || !strings.Contains(string(out), "Open "+s.url) {
		t.Errorf("second start: %v\n%s", err, out)
	}
	if !strings.HasPrefix(s.url, "http://localhost:") {
		t.Errorf("unexpected address %s", s.url)
	}
	var data string
	for _, l := range s.output {
		if v, ok := strings.CutPrefix(l, "Data:"); ok {
			data = strings.TrimSpace(v)
		}
	}
	if !strings.HasPrefix(data, dir) || filepath.Base(data) != "flags.json" {
		t.Errorf("unexpected default data file %q", data)
	}
	s.call(t, "POST", "/api/sets", map[string]any{"name": "A"}, nil, 201)
	if _, err := os.Stat(data); err != nil {
		t.Error(err)
	}
}

func TestConfigFileAndBusyPort(t *testing.T) {
	dir := t.TempDir()
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	busyPort := busy.Addr().(*net.TCPAddr).Port
	conf := fmt.Sprintf("# test\nbind = 127.0.0.1\nport = %d\ndata = sub/mine.json\nopen_browser = false\n", busyPort)
	if err := os.WriteFile(filepath.Join(dir, "flags.conf"), []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	s := start(t, dir)
	if !s.printed("Config:   " + filepath.Join(dir, "flags.conf")) {
		t.Errorf("config file not reported: %q", s.output)
	}
	if !s.printed("Data:     " + filepath.Join(dir, "sub", "mine.json")) {
		t.Errorf("data path not reported: %q", s.output)
	}
	if !strings.HasPrefix(s.url, "http://127.0.0.1:") || strings.HasSuffix(s.url, fmt.Sprintf(":%d", busyPort)) {
		t.Errorf("unexpected address %s with port %d busy", s.url, busyPort)
	}
	s.get(t, "/")
}
