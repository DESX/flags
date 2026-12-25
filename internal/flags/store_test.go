package flags

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sub", "flags.json")
	s, notice, err := Open(path, false)
	if err != nil || notice != "" {
		t.Fatalf("Open: %v, notice %q", err, notice)
	}
	return s, path
}

// sample builds Trips/Europe/{Cities: Paris, Rome} and a top-level set Loose.
func sample(t *testing.T, s *Store) (trips, europe Folder, cities, loose Set, paris, rome Flag) {
	t.Helper()
	trips = must[Folder](t)(s.AddFolder(Folder{Name: "Trips"}))
	europe = must[Folder](t)(s.AddFolder(Folder{Name: "Europe", ParentID: trips.ID}))
	cities = must[Set](t)(s.AddSet(Set{Name: "Cities", FolderID: europe.ID}))
	loose = must[Set](t)(s.AddSet(Set{Name: "Loose"}))
	paris = must[Flag](t)(s.AddFlag(Flag{Name: "Paris", SetID: cities.ID, Lat: 48.85, Lon: 2.35}))
	rome = must[Flag](t)(s.AddFlag(Flag{Name: "Rome", SetID: cities.ID, Lat: 41.9, Lon: 12.5}))
	return
}

func wantInvalid(t *testing.T, err error, text string) {
	t.Helper()
	var bad *InvalidError
	if !errors.As(err, &bad) || !strings.Contains(err.Error(), text) {
		t.Errorf("got error %v, want an InvalidError mentioning %q", err, text)
	}
}

func TestPersistence(t *testing.T) {
	s, path := openTemp(t)
	sample(t, s)
	again, _, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.Snapshot(), again.Snapshot()) {
		t.Errorf("reloaded document differs:\n%+v\n%+v", s.Snapshot(), again.Snapshot())
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temporary files were left behind: %v", entries)
	}
}

func TestNewSetsAreVisibleWithDistinctColors(t *testing.T) {
	s, _ := openTemp(t)
	_, _, cities, loose, _, _ := sample(t, s)
	if !cities.Visible || !loose.Visible || cities.Color == loose.Color {
		t.Errorf("unexpected sets: %+v %+v", cities, loose)
	}
}

func TestValidation(t *testing.T) {
	s, path := openTemp(t)
	trips, europe, cities, _, paris, _ := sample(t, s)
	before, _ := os.ReadFile(path)

	_, err := s.AddFolder(Folder{Name: " \t"})
	wantInvalid(t, err, "name is empty")
	_, err = s.AddFolder(Folder{Name: strings.Repeat("é", 201)})
	wantInvalid(t, err, "longer than 200")
	_, err = s.AddFolder(Folder{Name: "x", ParentID: cities.ID})
	wantInvalid(t, err, "does not exist")
	_, err = s.AddSet(Set{Name: "x", FolderID: "nope"})
	wantInvalid(t, err, "does not exist")
	_, err = s.AddFlag(Flag{Name: "x", SetID: trips.ID})
	wantInvalid(t, err, "does not exist")
	_, err = s.UpdateFlag(paris.ID, func(f *Flag) { f.Lat = 90.1 })
	wantInvalid(t, err, "latitude")
	_, err = s.UpdateFlag(paris.ID, func(f *Flag) { f.Lon = -180.1 })
	wantInvalid(t, err, "longitude")
	_, err = s.UpdateFolder(trips.ID, func(f *Folder) { f.ParentID = europe.ID })
	wantInvalid(t, err, "inside itself")
	_, err = s.UpdateFolder(trips.ID, func(f *Folder) { f.ParentID = trips.ID })
	wantInvalid(t, err, "inside itself")
	if _, err := s.UpdateSet("nope", func(*Set) {}); !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v, want ErrNotFound", err)
	}

	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Error("a rejected change altered the file")
	}
	if got := s.Snapshot(); len(got.Folders) != 2 || got.Flags[0].Lat != 48.85 {
		t.Errorf("a rejected change altered the document: %+v", got)
	}
}

func TestNamesAreTidied(t *testing.T) {
	s, _ := openTemp(t)
	f := must[Folder](t)(s.AddFolder(Folder{Name: "  Two\n words  "}))
	if f.Name != "Two words" {
		t.Errorf("got %q", f.Name)
	}
}

func TestDeleteIsRecursiveAndRestorable(t *testing.T) {
	s, _ := openTemp(t)
	trips, _, _, loose, _, _ := sample(t, s)
	before := s.Snapshot()

	removed := must[Items](t)(s.Delete(trips.ID))
	if len(removed.Folders) != 2 || len(removed.Sets) != 1 || len(removed.Flags) != 2 {
		t.Errorf("removed %+v", removed)
	}
	left := s.Snapshot()
	if len(left.Folders) != 0 || len(left.Flags) != 0 || len(left.Sets) != 1 || left.Sets[0].ID != loose.ID {
		t.Errorf("left %+v", left)
	}
	if err := s.Restore(removed); err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot(); len(got.Folders) != len(before.Folders) || len(got.Sets) != len(before.Sets) || len(got.Flags) != len(before.Flags) {
		t.Errorf("restored %+v", got)
	}
	wantInvalid(t, s.Restore(removed), "used twice")
	if _, err := s.Delete("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}

func TestDeleteOneFlag(t *testing.T) {
	s, _ := openTemp(t)
	_, _, _, _, paris, rome := sample(t, s)
	must[Items](t)(s.Delete(paris.ID))
	if got := s.Snapshot().Flags; len(got) != 1 || got[0] != rome {
		t.Errorf("left %+v", got)
	}
}

func TestMergeAndReplace(t *testing.T) {
	s, _ := openTemp(t)
	sample(t, s)
	doc := s.Snapshot()

	previous := must[Document](t)(s.Merge(doc))
	if !reflect.DeepEqual(previous, doc) {
		t.Error("Merge did not return the previous document")
	}
	got := s.Snapshot()
	if len(got.Folders) != 4 || len(got.Sets) != 4 || len(got.Flags) != 4 {
		t.Fatalf("after merging: %+v", got)
	}
	// The copy must hang together on its own.
	if got.Folders[3].ParentID != got.Folders[2].ID || got.Sets[2].FolderID != got.Folders[3].ID || got.Flags[2].SetID != got.Sets[2].ID {
		t.Errorf("merged items refer to the wrong parents: %+v", got)
	}

	must[Document](t)(s.Replace(previous))
	if !reflect.DeepEqual(s.Snapshot(), doc) {
		t.Error("Replace did not bring the document back")
	}
}

func TestParseDocument(t *testing.T) {
	doc, err := ParseDocument([]byte("\xef\xbb\xbf" + `{"version":1,
		"sets":[{"id":"s","name":"S"},{"id":"h","name":"H","visible":false,"color":"#ABCDEF"}],
		"flags":[{"id":"f","name":"F","setId":"s","lat":0,"lon":0}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Sets[0].Visible || doc.Sets[0].Color == "" || doc.Sets[1].Visible || doc.Sets[1].Color != "#ABCDEF" {
		t.Errorf("unexpected defaults: %+v", doc.Sets)
	}

	for name, c := range map[string]struct{ in, want string }{
		"not JSON":        {`hello`, "not a valid flags file"},
		"other JSON":      {`{"a":1}`, "version number is missing"},
		"no coordinates":  {`{"version":1,"sets":[{"id":"s","name":"S"}],"flags":[{"id":"f","name":"F","setId":"s","lat":1}]}`, "no coordinates"},
		"duplicate id":    {`{"version":1,"folders":[{"id":"x","name":"A"},{"id":"x","name":"B"}]}`, "used twice"},
		"missing id":      {`{"version":1,"folders":[{"name":"A"}]}`, "no id"},
		"dot id twice":    {`{"version":1,"folders":[{"id":".","name":"A"},{"id":".","name":"B"}]}`, `the id "." is used twice`},
		"slash id twice":  {`{"version":1,"sets":[{"id":"/","name":"A"},{"id":"/","name":"B"}]}`, `the id "/" is used twice`},
		"slash as parent": {`{"version":1,"sets":[{"id":"/","name":"A","folderId":"/"}]}`, `folder "/" does not exist`},
		"cycle":           {`{"version":1,"folders":[{"id":"a","name":"A","parentId":"b"},{"id":"b","name":"B","parentId":"a"}]}`, "inside itself"},
		"bad colour":      {`{"version":1,"sets":[{"id":"s","name":"S","color":"red;x"}]}`, "not a colour"},
	} {
		_, err := ParseDocument([]byte(c.in))
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		wantInvalid(t, err, c.want)
	}
	if _, err := ParseDocument([]byte(`{"version":2}`)); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("got %v, want ErrNewerFormat", err)
	}
}

func TestUnreachableIDsAreReplaced(t *testing.T) {
	doc, err := ParseDocument([]byte(`{"version":1,
		"folders":[{"id":".","name":"A"},{"id":"b","name":"B","parentId":"."}],
		"sets":[{"id":"..","name":"S","folderId":"."}],
		"flags":[{"id":"f","name":"F","setId":"..","lat":0,"lon":0}]}`))
	if err != nil {
		t.Fatal(err)
	}
	folder, set := doc.Folders[0].ID, doc.Sets[0].ID
	if folder == "." || set == ".." || folder == set {
		t.Errorf("ids %q and %q", folder, set)
	}
	if doc.Folders[1].ParentID != folder || doc.Sets[0].FolderID != folder || doc.Flags[0].SetID != set {
		t.Errorf("the items are no longer connected: %+v", doc)
	}
	s, _, err := Open(filepath.Join(t.TempDir(), "flags.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{".", "..", "/"} {
		wantInvalid(t, s.Restore(Items{Folders: []Folder{{ID: id, Name: "A"}}}), "cannot be used")
	}
}

func TestDamagedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flags.json")
	os.WriteFile(path, []byte(`{"version":1,"fol`), 0o644)

	if _, _, err := Open(path, false); err == nil {
		t.Error("a damaged file chosen by the user must be an error")
	}
	if _, err := os.Stat(path); err != nil {
		t.Error("the damaged file was touched")
	}

	s, notice, err := Open(path, true)
	if err != nil || notice == "" || len(s.Snapshot().Folders) != 0 {
		t.Fatalf("Open: %v, notice %q", err, notice)
	}
	kept, _ := filepath.Glob(path + ".damaged-*")
	if len(kept) != 1 {
		t.Fatalf("damaged file not kept: %v", kept)
	}
	if raw, _ := os.ReadFile(kept[0]); string(raw) != `{"version":1,"fol` {
		t.Error("the kept file has different content")
	}

	os.WriteFile(path, []byte(`{"version":99}`), 0o644)
	if _, _, err := Open(path, true); !errors.Is(err, ErrNewerFormat) {
		t.Errorf("a newer file must never be set aside; got %v", err)
	}
}

func TestFailedSaveChangesNothing(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs folder permissions that apply to this user")
	}
	s, path := openTemp(t)
	sample(t, s)
	before := s.Snapshot()
	dir := filepath.Dir(path)
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	if _, err := s.AddFolder(Folder{Name: "x"}); err == nil {
		t.Fatal("saving into a read-only folder succeeded")
	}
	if !reflect.DeepEqual(s.Snapshot(), before) {
		t.Error("memory changed although saving failed")
	}
}

func TestConcurrentChanges(t *testing.T) {
	s, path := openTemp(t)
	set := must[Set](t)(s.AddSet(Set{Name: "S"}))
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.AddFlag(Flag{Name: "F", SetID: set.ID}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	again, _, err := Open(path, false)
	if err != nil || len(again.Snapshot().Flags) != 20 {
		t.Errorf("reloaded %d flags, error %v", len(again.Snapshot().Flags), err)
	}
}

// A data file that exists but cannot be read must never count as empty: the
// next save would replace the user's flags with nothing.
func TestUnreadableDataFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flags.json")
	if err := os.Mkdir(path, 0o755); err != nil { // reading a folder fails, and not with ErrNotExist
		t.Fatal(err)
	}
	for _, mayReplace := range []bool{false, true} {
		if s, _, err := Open(path, mayReplace); err == nil || s != nil {
			t.Errorf("mayReplace=%v: Open gave a store for a file it could not read", mayReplace)
		}
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Errorf("the unreadable path was moved or changed: %v", err)
	}
}

// The same with a file this user may not read, where permissions apply.
func TestDataFileWithoutReadPermissionIsAnError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs file permissions that apply to this user")
	}
	path := filepath.Join(t.TempDir(), "flags.json")
	if err := os.WriteFile(path, []byte(`{"version":1}`), 0o200); err != nil {
		t.Fatal(err)
	}
	for _, mayReplace := range []bool{false, true} {
		if _, _, err := Open(path, mayReplace); err == nil {
			t.Errorf("mayReplace=%v: Open went on without reading the file", mayReplace)
		}
	}
}

// A damaged file that cannot be set aside must stop the program; going on
// with an empty document would overwrite the file at the first save.
func TestDamagedFileThatCannotMoveIsAnError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs folder permissions that apply to this user")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "flags.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o555)
	defer os.Chmod(dir, 0o755)
	if s, _, err := Open(path, true); err == nil || s != nil {
		t.Error("Open went on with an empty document although the damaged file stayed in place")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "{not json" {
		t.Errorf("the damaged file was changed to %q", raw)
	}
}

// Names in a file are held to the same rules as names typed in the page.
func TestNamesInAFileAreCheckedAndTidied(t *testing.T) {
	doc, err := ParseDocument([]byte(`{"version":1,
		"folders":[{"id":"d","name":" A\tfolder "}],
		"sets":[{"id":"s","name":"  A\n set "}],
		"flags":[{"id":"f","name":" A  flag","setId":"s","lat":0,"lon":0}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Folders[0].Name != "A folder" || doc.Sets[0].Name != "A set" || doc.Flags[0].Name != "A flag" {
		t.Errorf("names not tidied: %q %q %q", doc.Folders[0].Name, doc.Sets[0].Name, doc.Flags[0].Name)
	}
	long := strings.Repeat("x", maxNameLength+1)
	for name, in := range map[string]string{
		"empty set name":  `{"version":1,"sets":[{"id":"s","name":" "}]}`,
		"empty flag name": `{"version":1,"sets":[{"id":"s","name":"S"}],"flags":[{"id":"f","name":"","setId":"s","lat":0,"lon":0}]}`,
		"long set name":   `{"version":1,"sets":[{"id":"s","name":"` + long + `"}]}`,
		"long flag name":  `{"version":1,"sets":[{"id":"s","name":"S"}],"flags":[{"id":"f","name":"` + long + `","setId":"s","lat":0,"lon":0}]}`,
	} {
		_, err := ParseDocument([]byte(in))
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		wantInvalid(t, err, "name")
	}
}
