// Package flags holds the data model, its storage and its HTTP API.
package flags

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

// FormatVersion is written to the data file and checked when reading one.
const FormatVersion = 1

const maxNameLength = 200

// Folder groups sets and other folders. An empty ParentID means the top level.
type Folder struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ParentID string `json:"parentId"`
}

// Set is a named collection of flags. An empty FolderID means the top level.
type Set struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	FolderID string `json:"folderId"`
	Visible  bool   `json:"visible"`
	Color    string `json:"color"`
}

// Flag is a named point, in degrees.
type Flag struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	SetID string  `json:"setId"`
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
}

// Items is any selection of folders, sets and flags.
type Items struct {
	Folders []Folder `json:"folders"`
	Sets    []Set    `json:"sets"`
	Flags   []Flag   `json:"flags"`
}

// Document is the content of the data file, also used for import and export.
type Document struct {
	Version int `json:"version"`
	Items
}

func emptyDocument() Document {
	return Document{Version: FormatVersion, Items: Items{Folders: []Folder{}, Sets: []Set{}, Flags: []Flag{}}}
}

func (d Document) clone() Document {
	c := emptyDocument()
	c.Folders = append(c.Folders, d.Folders...)
	c.Sets = append(c.Sets, d.Sets...)
	c.Flags = append(c.Flags, d.Flags...)
	return c
}

// InvalidError describes input the user can correct.
type InvalidError struct{ msg string }

func (e *InvalidError) Error() string { return e.msg }

func invalid(format string, a ...any) error { return &InvalidError{fmt.Sprintf(format, a...)} }

// ErrNewerFormat means the file was written by a later release.
var ErrNewerFormat = errors.New("this file was made by a newer version of flags")

// ParseDocument decodes and validates a data file or an import.
func ParseDocument(raw []byte) (Document, error) {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")) // added by some Windows editors
	var in struct {
		Version int `json:"version"`
		Folders []Folder
		// Visible and Color are optional in hand-written files.
		Sets []struct {
			Set
			Visible *bool `json:"visible"`
		}
		Flags []struct {
			Flag
			Lat *float64 `json:"lat"`
			Lon *float64 `json:"lon"`
		}
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return Document{}, invalid("not a valid flags file: %v", err)
	}
	if in.Version > FormatVersion {
		return Document{}, ErrNewerFormat
	}
	if in.Version < 1 {
		return Document{}, invalid("not a flags file: the version number is missing")
	}
	d := emptyDocument()
	d.Folders = append(d.Folders, in.Folders...)
	for _, s := range in.Sets {
		s.Set.Visible = s.Visible == nil || *s.Visible
		if s.Color == "" {
			s.Color = nextColor(d.Sets)
		}
		d.Sets = append(d.Sets, s.Set)
	}
	for _, f := range in.Flags {
		if f.Lat == nil || f.Lon == nil {
			return Document{}, invalid("flag %q has no coordinates", f.Name)
		}
		f.Flag.Lat, f.Flag.Lon = *f.Lat, *f.Lon
		d.Flags = append(d.Flags, f.Flag)
	}
	// Checked before replacing ids, so that an error names what is in the file.
	if err := d.check(true); err != nil {
		return Document{}, err
	}
	d.replaceUnreachableIDs()
	return d, nil
}

// replaceUnreachableIDs gives new ids to items called ".", ".." or "/", which
// only hand-written files have. The API cannot reach such items: no URL can
// contain the first two, and Go's router does not match a lone "/" to {id},
// even when it is escaped.
func (d *Document) replaceUnreachableIDs() {
	fresh := map[string]string{".": newID(), "..": newID(), "/": newID()}
	replace := func(ids ...*string) {
		for _, id := range ids {
			if to, ok := fresh[*id]; ok {
				*id = to
			}
		}
	}
	for i := range d.Folders {
		replace(&d.Folders[i].ID, &d.Folders[i].ParentID)
	}
	for i := range d.Sets {
		replace(&d.Sets[i].ID, &d.Sets[i].FolderID)
	}
	for i := range d.Flags {
		replace(&d.Flags[i].ID, &d.Flags[i].SetID)
	}
}

// normalize trims names and checks every rule the rest of the code relies on.
func (d *Document) normalize() error { return d.check(false) }

// check is normalize, except that it can let the ids pass that
// replaceUnreachableIDs is about to replace.
func (d *Document) check(unreachableIDs bool) error {
	ids := map[string]bool{}
	claim := func(id string) error {
		if id == "" {
			return invalid("an item has no id")
		}
		if !unreachableIDs && (id == "." || id == ".." || id == "/") {
			return invalid("the id %q cannot be used", id)
		}
		if ids[id] {
			return invalid("the id %q is used twice", id)
		}
		ids[id] = true
		return nil
	}
	parents := map[string]string{}
	for i := range d.Folders {
		f := &d.Folders[i]
		if err := errors.Join(claim(f.ID), cleanName(&f.Name)); err != nil {
			return err
		}
		parents[f.ID] = f.ParentID
	}
	// Walking up from each folder must reach the top level. Folders already
	// known to do so end the walk, which keeps this linear.
	rooted := map[string]bool{"": true}
	for _, f := range d.Folders {
		walked := map[string]bool{}
		for id := f.ID; !rooted[id]; id = parents[id] {
			if _, ok := parents[id]; !ok {
				return invalid("folder %q does not exist", id)
			}
			if walked[id] {
				return invalid("a folder cannot be inside itself")
			}
			walked[id] = true
		}
		for id := range walked {
			rooted[id] = true
		}
	}
	sets := map[string]bool{}
	for i := range d.Sets {
		s := &d.Sets[i]
		if err := errors.Join(claim(s.ID), cleanName(&s.Name)); err != nil {
			return err
		}
		if _, ok := parents[s.FolderID]; !ok && s.FolderID != "" {
			return invalid("folder %q does not exist", s.FolderID)
		}
		if !validColor(s.Color) {
			return invalid("%q is not a colour like #4fc3f7", s.Color)
		}
		sets[s.ID] = true
	}
	for i := range d.Flags {
		f := &d.Flags[i]
		if err := errors.Join(claim(f.ID), cleanName(&f.Name)); err != nil {
			return err
		}
		if !sets[f.SetID] {
			return invalid("set %q does not exist", f.SetID)
		}
		if math.IsNaN(f.Lat) || f.Lat < -90 || f.Lat > 90 {
			return invalid("latitude must be between -90 and 90")
		}
		if math.IsNaN(f.Lon) || f.Lon < -180 || f.Lon > 180 {
			return invalid("longitude must be between -180 and 180")
		}
	}
	return nil
}

func cleanName(name *string) error {
	*name = strings.Join(strings.Fields(*name), " ")
	if *name == "" {
		return invalid("the name is empty")
	}
	if utf8.RuneCountInString(*name) > maxNameLength {
		return invalid("the name is longer than %d characters", maxNameLength)
	}
	return nil
}

var palette = []string{"#4fc3f7", "#ffb74d", "#81c784", "#f06292", "#ba68c8", "#fff176", "#4db6ac", "#ff8a65"}

// nextColor picks the palette colour used least so far.
func nextColor(sets []Set) string {
	used := map[string]int{}
	for _, s := range sets {
		used[s.Color]++
	}
	best := palette[0]
	for _, c := range palette {
		if used[c] < used[best] {
			best = c
		}
	}
	return best
}

func validColor(c string) bool {
	if len(c) != 7 || c[0] != '#' {
		return false
	}
	return strings.Trim(c[1:], "0123456789abcdefABCDEF") == ""
}
