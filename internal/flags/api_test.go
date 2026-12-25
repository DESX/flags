package flags

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

type client struct {
	t   *testing.T
	url string
}

func newClient(t *testing.T) client {
	t.Helper()
	s, _, err := Open(filepath.Join(t.TempDir(), "flags.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewAPI(s, "a notice"))
	t.Cleanup(server.Close)
	return client{t, server.URL}
}

// do sends body as is, checks the status and decodes the reply.
func (c client) do(method, path, body string, want int) map[string]any {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.url+path, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		c.t.Fatalf("%s %s: reply is not a JSON object: %v", method, path, err)
	}
	if resp.StatusCode != want {
		c.t.Fatalf("%s %s %s: status %d, want %d: %v", method, path, body, resp.StatusCode, want, out)
	}
	if want >= 400 && out["error"] == "" {
		c.t.Errorf("%s %s: error without a message", method, path)
	}
	return out
}

func (c client) counts() string {
	c.t.Helper()
	s := c.do("GET", "/api/state", "", 200)
	n := func(k string) int { return len(s[k].([]any)) }
	return fmt.Sprintf("%d %d %d", n("folders"), n("sets"), n("flags"))
}

func TestAPIEmptyState(t *testing.T) {
	c := newClient(t)
	s := c.do("GET", "/api/state", "", 200)
	if s["version"] != 1.0 || s["notice"] != "a notice" {
		t.Errorf("unexpected state %v", s)
	}
	if got := c.counts(); got != "0 0 0" { // also proves the lists are [] and not null
		t.Errorf("counts %s", got)
	}
}

func TestAPILifecycle(t *testing.T) {
	c := newClient(t)
	folder := c.do("POST", "/api/folders", `{"name":"Trips"}`, 201)
	inner := c.do("POST", "/api/folders", fmt.Sprintf(`{"name":"Europe","parentId":%q}`, folder["id"]), 201)
	set := c.do("POST", "/api/sets", fmt.Sprintf(`{"name":"Cities","folderId":%q}`, inner["id"]), 201)
	other := c.do("POST", "/api/sets", `{"name":"Other"}`, 201)
	flag := c.do("POST", "/api/flags", fmt.Sprintf(`{"name":"Null Island","setId":%q,"lat":0,"lon":0}`, set["id"]), 201)

	path := func(kind string, item map[string]any) string { return fmt.Sprintf("/api/%s/%s", kind, item["id"]) }

	// Partial updates leave the other fields alone.
	got := c.do("PATCH", path("flags", flag), `{"lon":-12.5}`, 200)
	if got["lat"] != 0.0 || got["lon"] != -12.5 || got["name"] != "Null Island" || got["setId"] != set["id"] {
		t.Errorf("flag %v", got)
	}
	if got = c.do("PATCH", path("flags", flag), fmt.Sprintf(`{"setId":%q}`, other["id"]), 200); got["setId"] != other["id"] {
		t.Errorf("flag %v", got)
	}
	if got = c.do("PATCH", path("sets", set), `{"visible":false}`, 200); got["visible"] != false || got["name"] != "Cities" {
		t.Errorf("set %v", got)
	}
	if got = c.do("PATCH", path("sets", set), `{"folderId":""}`, 200); got["folderId"] != "" || got["visible"] != false {
		t.Errorf("set %v", got)
	}
	if got = c.do("PATCH", path("folders", inner), `{"name":"EU","parentId":""}`, 200); got["name"] != "EU" || got["parentId"] != "" {
		t.Errorf("folder %v", got)
	}

	// Delete and undo.
	removed := c.do("DELETE", path("items", other), "", 200)
	if got := c.counts(); got != "2 1 0" {
		t.Errorf("counts after delete: %s", got)
	}
	raw, _ := json.Marshal(removed)
	c.do("POST", "/api/restore", string(raw), 200)
	if got := c.counts(); got != "2 2 1" {
		t.Errorf("counts after restore: %s", got)
	}
}

func TestAPIErrors(t *testing.T) {
	c := newClient(t)
	set := c.do("POST", "/api/sets", `{"name":"S"}`, 201)["id"]
	for _, r := range []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/api/folders", `{"name":""}`, 400},
		{"POST", "/api/folders", `{"name":`, 400},
		{"POST", "/api/folders", `{"name":5}`, 400},
		{"POST", "/api/folders", `{"name":"x","parentId":"nope"}`, 400},
		{"POST", "/api/flags", fmt.Sprintf(`{"name":"x","setId":%q}`, set), 400},
		{"POST", "/api/flags", fmt.Sprintf(`{"name":"x","setId":%q,"lat":91,"lon":0}`, set), 400},
		{"POST", "/api/flags", `{"name":"x","setId":"nope","lat":1,"lon":1}`, 400},
		{"PATCH", "/api/flags/nope", `{"name":"x"}`, 404},
		{"DELETE", "/api/items/nope", ``, 404},
		{"GET", "/api/nope", ``, 404},
		{"POST", "/api/import", `{"version":1}`, 400},
		{"POST", "/api/import?mode=replace", `{"folders":[]}`, 400},
		{"POST", "/api/import?mode=merge", `{"version":2}`, 400},
		{"POST", "/api/folders", `{"name":"` + strings.Repeat("x", maxBody) + `"}`, 413},
	} {
		c.do(r.method, r.path, r.body, r.want)
	}
	if got := c.counts(); got != "0 1 0" {
		t.Errorf("rejected requests changed something: %s", got)
	}
}

func TestAPIExportImport(t *testing.T) {
	c := newClient(t)
	set := c.do("POST", "/api/sets", `{"name":"S"}`, 201)["id"]
	c.do("POST", "/api/flags", fmt.Sprintf(`{"name":"F","setId":%q,"lat":1.5,"lon":-2.5}`, set), 201)

	resp, err := http.Get(c.url + "/api/export")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Content-Disposition"), "flags-export.json") {
		t.Error("the export is not a download")
	}
	var exported json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&exported); err != nil {
		t.Fatal(err)
	}

	c.do("POST", "/api/import?mode=merge", string(exported), 200)
	if got := c.counts(); got != "0 2 2" {
		t.Errorf("after merging: %s", got)
	}
	previous := c.do("POST", "/api/import?mode=replace", string(exported), 200)
	if got := c.counts(); got != "0 1 1" {
		t.Errorf("after replacing: %s", got)
	}
	raw, _ := json.Marshal(previous)
	c.do("POST", "/api/import?mode=replace", string(raw), 200)
	if got := c.counts(); got != "0 2 2" {
		t.Errorf("after undoing the import: %s", got)
	}
}

// Files may use any ids; the API must reach every item whatever its id.
func TestAPIReachesItemsWithOddIDs(t *testing.T) {
	for _, odd := range []string{"/", ".", "..", "//", "/a", "a/", "a/b", "%2F", "?", "#"} {
		for kind, link := range map[string]string{"folders": "parentId", "sets": "folderId", "flags": "setId"} {
			t.Run(kind+" "+odd, func(t *testing.T) {
				c := newClient(t)
				ids := map[string]string{"folders": "p", "sets": "s", "flags": "f"}
				ids[kind] = odd
				c.do("POST", "/api/import?mode=replace", fmt.Sprintf(`{"version":1,
					"folders":[{"id":%q,"name":"Parent"},{"id":"c","name":"Child","parentId":%[1]q},{"id":"o","name":"Other"}],
					"sets":[{"id":%q,"name":"Set","folderId":%[1]q},{"id":"t","name":"Target"}],
					"flags":[{"id":%[3]q,"name":"Flag","setId":%[2]q,"lat":1,"lon":2}]}`,
					ids["folders"], ids["sets"], ids["flags"]), 200)

				state := c.do("GET", "/api/state", "", 200)
				item := func(kind string, i int) map[string]any { return state[kind].([]any)[i].(map[string]any) }
				if parent := item("folders", 0)["id"]; item("folders", 1)["parentId"] != parent ||
					item("sets", 0)["folderId"] != parent || item("flags", 0)["setId"] != item("sets", 0)["id"] {
					t.Fatalf("the items are no longer connected: %v", state)
				}

				id := url.PathEscape(item(kind, 0)["id"].(string))
				to := map[string]string{"folders": "o", "sets": "o", "flags": "t"}[kind]
				got := c.do("PATCH", "/api/"+kind+"/"+id, fmt.Sprintf(`{"name":"New",%q:%q}`, link, to), 200)
				if got["name"] != "New" || got[link] != to {
					t.Errorf("after renaming and moving: %v", got)
				}
				c.do("DELETE", "/api/items/"+id, "", 200)
				want := map[string]string{"folders": "1 1 0", "sets": "3 1 0", "flags": "3 2 0"}[kind]
				if counts := c.counts(); counts != want {
					t.Errorf("counts after deleting: %s, want %s", counts, want)
				}
			})
		}
	}
}

// A request that is partly wrong is refused as a whole and changes nothing.
func TestAPIRefusesPartlyWrongRequests(t *testing.T) {
	c := newClient(t)
	set := c.do("POST", "/api/sets", `{"name":"S"}`, 201)["id"]
	flag := c.do("POST", "/api/flags", fmt.Sprintf(`{"name":"F","setId":%q,"lat":1,"lon":2}`, set), 201)["id"]
	for _, body := range []string{
		fmt.Sprintf(`{"name":"x","setId":%q,"lat":1}`, set),
		fmt.Sprintf(`{"name":"x","setId":%q,"lon":1}`, set),
	} {
		c.do("POST", "/api/flags", body, 400)
	}
	c.do("PATCH", fmt.Sprintf("/api/flags/%s", flag), `{"name":"Renamed","lat":"north"}`, 400)
	c.do("PATCH", fmt.Sprintf("/api/sets/%s", set), `{"name":"Renamed","visible":"no"}`, 400)
	s := c.do("GET", "/api/state", "", 200)
	if f := s["flags"].([]any); len(f) != 1 || f[0].(map[string]any)["name"] != "F" {
		t.Errorf("flags %v", f)
	}
	if sets := s["sets"].([]any); sets[0].(map[string]any)["name"] != "S" {
		t.Errorf("sets %v", sets)
	}
}
