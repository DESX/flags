// Command flags lets you place named flags around the globe.
package main

import (
	"embed"
	"io/fs"
	"net/http"
	"os"

	"flags/internal/app"
	"flags/internal/flags"
)

// version is set by release builds with -ldflags "-X main.version=v1.2.3".
var version = "dev"

//go:embed web
var webFiles embed.FS

//go:embed THIRD_PARTY.md
var notices []byte

func main() {
	web, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(err)
	}
	os.Exit(app.Run(app.Tool{
		Name:        "flags",
		Version:     version,
		DefaultPort: 8080,
		Web:         web,
		Notices:     notices,
		Open: func(dataPath string, mayReplace bool) (http.Handler, string, error) {
			store, notice, err := flags.Open(dataPath, mayReplace)
			if err != nil {
				return nil, "", err
			}
			return flags.NewAPI(store, notice), notice, nil
		},
	}, os.Args[1:]))
}
