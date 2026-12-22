package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Starting the program twice on the same data file would let two processes
// overwrite each other's changes. A small file beside the data records the
// running instance; a second start finds it, checks that it really answers,
// and just opens the browser there. A leftover file after a crash is harmless.

const instancePath = "/api/instance"

type instance struct {
	URL string `json:"url"`
	ID  string `json:"id"`
}

func instanceFile(dataPath string) string { return dataPath + ".running" }

func newInstanceID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// findRunning returns the URL of a live instance using dataPath, or "".
func findRunning(dataPath string) string {
	raw, err := os.ReadFile(instanceFile(dataPath))
	if err != nil {
		return ""
	}
	var recorded, live instance
	if json.Unmarshal(raw, &recorded) != nil || recorded.ID == "" {
		return ""
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get(recorded.URL + instancePath)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if json.NewDecoder(resp.Body).Decode(&live) != nil || live.ID != recorded.ID {
		return ""
	}
	return recorded.URL
}

func recordInstance(dataPath string, inst instance) error {
	if err := os.MkdirAll(filepath.Dir(dataPath), 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(inst)
	if err != nil {
		return err
	}
	return os.WriteFile(instanceFile(dataPath), raw, 0o600)
}
