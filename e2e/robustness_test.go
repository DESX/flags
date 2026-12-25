package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// kill ends the program the hard way, like a crash or the task manager.
func (s *server) kill(t *testing.T) {
	t.Helper()
	if err := s.process.Kill(); err != nil {
		t.Fatal(err)
	}
	s.stop()
}

func TestCrashLosesNothing(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "flags.json")
	port := freePort(t)
	s := start(t, dir, "--no-open", "--port", port, "--data", data)
	var set item
	s.call(t, "POST", "/api/sets", map[string]any{"name": "Kept"}, &set, 201)
	s.kill(t)
	if _, err := os.Stat(data + ".running"); err != nil {
		t.Fatalf("expected a leftover lock file, or this test proves nothing: %v", err)
	}

	// The leftover lock file must not keep the program from starting.
	s = start(t, dir, "--no-open", "--port", port, "--data", data)
	if s.printed("Already running with this data file.") {
		t.Fatal("a leftover lock file was taken for a running program")
	}
	var got state
	s.call(t, "GET", "/api/state", nil, &got, 200)
	if len(got.Sets) != 1 || got.Sets[0] != set {
		t.Errorf("after a crash: %+v, want %+v", got.Sets, set)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".flags.json.tmp-*")); len(left) > 0 {
		t.Errorf("temporary files left behind: %q", left)
	}
}

// Windows user names, and so the default data folder, are often not ASCII.
func TestUnusualPaths(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Zoë & 東京 100% (1)")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(dir, "my flågs.json")
	s := start(t, dir, "--no-open", "--port", freePort(t), "--data", data)
	if !s.printed("Data:     " + data) {
		t.Errorf("data path not reported: %q", s.output)
	}
	s.call(t, "POST", "/api/sets", map[string]any{"name": "Übersicht 🏔"}, nil, 201)
	s.call(t, "POST", "/api/sets", map[string]any{"name": "Second, replacing the file"}, nil, 201)
	raw, err := os.ReadFile(data)
	if err != nil || !strings.Contains(string(raw), "Übersicht 🏔") {
		t.Errorf("data file: %v\n%s", err, raw)
	}
}

// A file the user chose is never touched if it cannot be read.
func TestDamagedChosenFile(t *testing.T) {
	data := filepath.Join(t.TempDir(), "notes.json")
	const content = `{"this is": "something else"}`
	if err := os.WriteFile(data, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(binary, "--no-open", "--port", freePort(t), "--data", data).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "not a flags file") {
		t.Errorf("want a failure that explains itself, got %v\n%s", err, out)
	}
	if raw, _ := os.ReadFile(data); string(raw) != content {
		t.Errorf("the file was changed to %q", raw)
	}
}

func TestVersion(t *testing.T) {
	out, err := exec.Command(binary, "--version").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "flags "+version {
		t.Errorf("--version: %v, %q", err, out)
	}
}

// A damaged default file is set aside, and the user is told where it went, in
// the console and in the page.
func TestDamagedDefaultFileIsSetAsideAndReported(t *testing.T) {
	dir := t.TempDir()
	s := start(t, dir, "--no-open", "--port", freePort(t))
	var data string
	for _, line := range s.output {
		if path, ok := strings.CutPrefix(line, "Data:     "); ok {
			data = path
		}
	}
	s.stop()
	if !strings.HasPrefix(data, dir) {
		t.Fatalf("the default data file %q is outside the test folder", data)
	}
	if err := os.MkdirAll(filepath.Dir(data), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(data, []byte(`{"version":1,"fol`), 0o644); err != nil {
		t.Fatal(err)
	}

	s = start(t, dir, "--no-open", "--port", freePort(t))
	kept, _ := filepath.Glob(data + ".damaged-*")
	if len(kept) != 1 {
		t.Fatalf("damaged file not kept: %v", kept)
	}
	if !s.printed("Warning:  the data file was damaged; it was kept as " + kept[0] + " and an empty one was started") {
		t.Errorf("no warning in the console: %q", s.output)
	}
	var got struct{ Notice string }
	s.call(t, "GET", "/api/state", nil, &got, 200)
	if !strings.Contains(got.Notice, kept[0]) {
		t.Errorf("the page is not told: notice %q", got.Notice)
	}
}
