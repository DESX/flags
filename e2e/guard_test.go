package e2e

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// The running program, not only the guard by itself, must refuse other web
// sites: a page reached through DNS rebinding (foreign Host) and a cross-site
// write (foreign Origin) must not reach the API.
func TestRunningServerRefusesOtherSites(t *testing.T) {
	dir := t.TempDir()
	s := start(t, dir, "--no-open", "--port", freePort(t), "--data", filepath.Join(dir, "flags.json"))
	send := func(method, host, origin string) int {
		t.Helper()
		req, _ := http.NewRequest(method, s.url+"/api/sets", strings.NewReader(`{"name":"Planted"}`))
		if host != "" {
			req.Host = host
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if method == "GET" && resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("no nosniff header on %s %s", method, host)
		}
		return resp.StatusCode
	}
	if got := send("GET", "attacker.example", ""); got != http.StatusForbidden {
		t.Errorf("GET with Host attacker.example: status %d, want 403", got)
	}
	if got := send("POST", "attacker.example:80", ""); got != http.StatusForbidden {
		t.Errorf("POST with Host attacker.example: status %d, want 403", got)
	}
	if got := send("POST", "", "https://attacker.example"); got != http.StatusForbidden {
		t.Errorf("POST from Origin attacker.example: status %d, want 403", got)
	}
	var got state
	s.call(t, "GET", "/api/state", nil, &got, 200)
	if len(got.Sets) != 0 {
		t.Errorf("a refused request changed the data: %+v", got.Sets)
	}
}
