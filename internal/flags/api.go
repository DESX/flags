package flags

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"flags/internal/app"
)

const (
	maxBody   = 1 << 20
	maxImport = 64 << 20
)

// NewAPI returns the handler for everything under /api/. notice, if any, is
// passed to the page so the user sees it without looking at the console.
//
//	GET    /api/state           the whole document plus a notice
//	POST   /api/folders         {name, parentId}
//	PATCH  /api/folders/{id}    any of {name, parentId}
//	POST   /api/sets            {name, folderId}
//	PATCH  /api/sets/{id}       any of {name, folderId, visible}
//	POST   /api/flags           {name, setId, lat, lon}
//	PATCH  /api/flags/{id}      any of {name, setId, lat, lon}
//	DELETE /api/items/{id}      a folder, set or flag; returns what was removed
//	POST   /api/restore         takes what DELETE returned
//	GET    /api/export          the document as a download
//	POST   /api/import?mode=    merge or replace; returns the previous document
func NewAPI(s *Store, notice string) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) {
		app.WriteJSON(w, http.StatusOK, struct {
			Document
			Notice string `json:"notice,omitempty"`
		}{s.Snapshot(), notice})
	})

	mux.HandleFunc("POST /api/folders", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name     string `json:"name"`
			ParentID string `json:"parentId"`
		}
		if readJSON(w, r, &in) {
			f, err := s.AddFolder(Folder{Name: in.Name, ParentID: in.ParentID})
			respond(w, http.StatusCreated, f, err)
		}
	})
	mux.HandleFunc("PATCH /api/folders/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name     *string `json:"name"`
			ParentID *string `json:"parentId"`
		}
		if readJSON(w, r, &in) {
			f, err := s.UpdateFolder(r.PathValue("id"), func(f *Folder) {
				set(&f.Name, in.Name)
				set(&f.ParentID, in.ParentID)
			})
			respond(w, http.StatusOK, f, err)
		}
	})

	mux.HandleFunc("POST /api/sets", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name     string `json:"name"`
			FolderID string `json:"folderId"`
		}
		if readJSON(w, r, &in) {
			created, err := s.AddSet(Set{Name: in.Name, FolderID: in.FolderID})
			respond(w, http.StatusCreated, created, err)
		}
	})
	mux.HandleFunc("PATCH /api/sets/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name     *string `json:"name"`
			FolderID *string `json:"folderId"`
			Visible  *bool   `json:"visible"`
		}
		if readJSON(w, r, &in) {
			updated, err := s.UpdateSet(r.PathValue("id"), func(item *Set) {
				set(&item.Name, in.Name)
				set(&item.FolderID, in.FolderID)
				set(&item.Visible, in.Visible)
			})
			respond(w, http.StatusOK, updated, err)
		}
	})

	mux.HandleFunc("POST /api/flags", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name  string   `json:"name"`
			SetID string   `json:"setId"`
			Lat   *float64 `json:"lat"`
			Lon   *float64 `json:"lon"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		if in.Lat == nil || in.Lon == nil {
			app.WriteError(w, http.StatusBadRequest, "lat and lon are required")
			return
		}
		f, err := s.AddFlag(Flag{Name: in.Name, SetID: in.SetID, Lat: *in.Lat, Lon: *in.Lon})
		respond(w, http.StatusCreated, f, err)
	})
	mux.HandleFunc("PATCH /api/flags/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name  *string  `json:"name"`
			SetID *string  `json:"setId"`
			Lat   *float64 `json:"lat"`
			Lon   *float64 `json:"lon"`
		}
		if readJSON(w, r, &in) {
			f, err := s.UpdateFlag(r.PathValue("id"), func(f *Flag) {
				set(&f.Name, in.Name)
				set(&f.SetID, in.SetID)
				set(&f.Lat, in.Lat)
				set(&f.Lon, in.Lon)
			})
			respond(w, http.StatusOK, f, err)
		}
	})

	mux.HandleFunc("DELETE /api/items/{id}", func(w http.ResponseWriter, r *http.Request) {
		removed, err := s.Delete(r.PathValue("id"))
		respond(w, http.StatusOK, removed, err)
	})
	mux.HandleFunc("POST /api/restore", func(w http.ResponseWriter, r *http.Request) {
		var items Items
		if readJSON(w, r, &items) {
			respond(w, http.StatusOK, struct{}{}, s.Restore(items))
		}
	})

	mux.HandleFunc("GET /api/export", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Disposition", `attachment; filename="flags-export.json"`)
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.Encode(s.Snapshot())
	})
	mux.HandleFunc("POST /api/import", func(w http.ResponseWriter, r *http.Request) {
		apply := s.Merge
		switch r.URL.Query().Get("mode") {
		case "merge":
		case "replace":
			apply = s.Replace
		default:
			app.WriteError(w, http.StatusBadRequest, "mode must be merge or replace")
			return
		}
		raw, ok := readBody(w, r, maxImport)
		if !ok {
			return
		}
		doc, err := ParseDocument(raw)
		if err != nil {
			app.WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		previous, err := apply(doc)
		respond(w, http.StatusOK, previous, err)
	})

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		app.WriteError(w, http.StatusNotFound, "no such API endpoint")
	})
	return mux
}

func set[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}

func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		app.WriteError(w, http.StatusRequestEntityTooLarge, "the request is too large")
	case err != nil:
		app.WriteError(w, http.StatusBadRequest, "the request could not be read")
	}
	return raw, err == nil
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	// Restoring a large deleted folder can need as much room as an import.
	limit := int64(maxBody)
	if _, ok := v.(*Items); ok {
		limit = maxImport
	}
	raw, ok := readBody(w, r, limit)
	if !ok {
		return false
	}
	if err := json.Unmarshal(raw, v); err != nil {
		app.WriteError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func respond(w http.ResponseWriter, status int, v any, err error) {
	var bad *InvalidError
	switch {
	case err == nil:
		app.WriteJSON(w, status, v)
	case errors.Is(err, ErrNotFound):
		app.WriteError(w, http.StatusNotFound, "that item no longer exists")
	case errors.As(err, &bad):
		app.WriteError(w, http.StatusBadRequest, err.Error())
	default:
		log.Print(err)
		app.WriteError(w, http.StatusInternalServerError, err.Error())
	}
}
