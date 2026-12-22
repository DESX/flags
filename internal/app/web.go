package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// contentTypes is explicit because Go's lookup consults the registry on
// Windows, where .js is often mapped to text/plain and would then be refused
// by browsers as a module script.
var contentTypes = map[string]string{
	".html":    "text/html; charset=utf-8",
	".css":     "text/css; charset=utf-8",
	".js":      "text/javascript; charset=utf-8",
	".json":    "application/json",
	".geojson": "application/geo+json",
	".svg":     "image/svg+xml",
	".png":     "image/png",
	".jpg":     "image/jpeg",
	".wasm":    "application/wasm",
	".md":      "text/plain; charset=utf-8",
}

// contentSecurityPolicy keeps the page from contacting any other host.
// 'unsafe-eval' is there for a library inside the stock CesiumJS build that
// evaluates a string on load, and blob: for the workers that build carries
// inside itself. No script can come from anywhere but this server.
const contentSecurityPolicy = "default-src 'self'; script-src 'self' 'unsafe-eval' blob:; img-src 'self' data: blob:; " +
	"style-src 'self' 'unsafe-inline'; worker-src 'self' blob:; " +
	"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

type staticFile struct {
	content     []byte
	contentType string
	etag        string
}

// staticHandler serves files from memory, with index.html at "/".
func staticHandler(files fs.FS) (http.Handler, error) {
	loaded := map[string]staticFile{}
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		contentType := contentTypes[path.Ext(name)]
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		sum := sha256.Sum256(content)
		loaded["/"+name] = staticFile{content, contentType, `"` + hex.EncodeToString(sum[:12]) + `"`}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		if name == "/" {
			name = "/index.html"
		}
		file, ok := loaded[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", file.contentType)
		w.Header().Set("ETag", file.etag)
		w.Header().Set("Cache-Control", "no-cache") // revalidate, so upgrades show at once
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(file.content))
	}), nil
}

// guard protects a server that has no login from other web sites open in the
// same browser: it rejects foreign Host headers (DNS rebinding, only decidable
// on a loopback address), foreign origins, and form-style cross-site posts.
func guard(loopbackOnly bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")

		if loopbackOnly && !isLoopback(hostOnly(r.Host)) {
			WriteError(w, http.StatusForbidden, "this server only answers to localhost")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := r.Header.Get("Origin"); origin != "" {
				if u, err := url.Parse(origin); err != nil || !strings.EqualFold(u.Host, r.Host) {
					WriteError(w, http.StatusForbidden, "requests from other web sites are not allowed")
					return
				}
			}
			mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if r.Method != http.MethodDelete && mediaType != "application/json" {
				WriteError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func hostOnly(hostport string) string {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}

// WriteJSON sends v with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// WriteError sends {"error": message}.
func WriteError(w http.ResponseWriter, status int, message string) {
	WriteJSON(w, status, map[string]string{"error": message})
}
