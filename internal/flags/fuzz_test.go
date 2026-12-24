package flags

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Whatever ParseDocument accepts must survive being saved and read again;
// otherwise the program could write a file it later calls damaged.
func FuzzParseDocument(f *testing.F) {
	f.Add([]byte(`{"version":1}`))
	f.Add([]byte("\xef\xbb\xbf" + `{"version":1,"folders":[{"id":"a","name":"A"},{"id":"b","name":"B","parentId":"a"}],` +
		`"sets":[{"id":"s","name":" S  s ","folderId":"b","visible":false,"color":"#4FC3F7"},{"id":"t","name":"T"}],` +
		`"flags":[{"id":"f","name":"F","setId":"s","lat":-90,"lon":180}]}`))
	f.Add([]byte(`{"version":1,"folders":[{"id":"a","name":"A","parentId":"a"}]}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		first, err := ParseDocument(raw)
		if err != nil {
			return
		}
		saved, err := json.Marshal(first)
		if err != nil {
			t.Fatal(err)
		}
		second, err := ParseDocument(saved)
		if err != nil {
			t.Fatalf("accepted once, then refused: %v\n%s", err, saved)
		}
		if !reflect.DeepEqual(first, second) {
			t.Fatalf("changed by a round trip:\n%+v\n%+v", first, second)
		}
	})
}
