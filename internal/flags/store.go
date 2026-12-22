package flags

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"flags/internal/app"
)

// ErrNotFound is returned when an id does not exist.
var ErrNotFound = errors.New("not found")

// Store keeps the document in memory and writes it to disk on every change.
type Store struct {
	path string
	mu   sync.Mutex
	doc  Document
}

// Open reads the data file; a missing file is an empty document. If the file
// is damaged and mayReplace is set, it is renamed (never deleted), an empty
// document is used, and notice says so. Otherwise that is an error.
func Open(path string, mayReplace bool) (s *Store, notice string, err error) {
	s = &Store{path: path, doc: emptyDocument()}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("cannot read the data file: %w", err)
	}
	doc, err := ParseDocument(raw)
	if err == nil {
		s.doc = doc
		return s, "", nil
	}
	var bad *InvalidError
	if !mayReplace || !errors.As(err, &bad) {
		return nil, "", fmt.Errorf("data file %s: %w", path, err)
	}
	aside := path + ".damaged-" + time.Now().Format("20060102-150405")
	if err := os.Rename(path, aside); err != nil {
		return nil, "", fmt.Errorf("data file %s is damaged and could not be set aside: %w", path, err)
	}
	return s, fmt.Sprintf("the data file was damaged; it was kept as %s and an empty one was started", aside), nil
}

// Snapshot returns a copy of the current document.
func (s *Store) Snapshot() Document {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.doc.clone()
}

// change applies edit to a copy, validates it and saves it. If anything fails,
// neither memory nor disk is altered.
func (s *Store) change(edit func(*Document) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.doc.clone()
	if err := edit(&next); err != nil {
		return err
	}
	if err := next.normalize(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := app.WriteFileAtomic(s.path, append(raw, '\n')); err != nil {
		return fmt.Errorf("could not save: %w", err)
	}
	s.doc = next
	return nil
}

func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// AddFolder creates a folder; f.ID is assigned.
func (s *Store) AddFolder(f Folder) (Folder, error) {
	f.ID = newID()
	err := s.change(func(d *Document) error {
		d.Folders = append(d.Folders, f)
		return nil
	})
	return find(s, f.ID, folders, err)
}

// AddSet creates a visible set; ID and Color are assigned.
func (s *Store) AddSet(set Set) (Set, error) {
	set.ID, set.Visible = newID(), true
	err := s.change(func(d *Document) error {
		set.Color = nextColor(d.Sets)
		d.Sets = append(d.Sets, set)
		return nil
	})
	return find(s, set.ID, sets, err)
}

// AddFlag creates a flag; f.ID is assigned.
func (s *Store) AddFlag(f Flag) (Flag, error) {
	f.ID = newID()
	err := s.change(func(d *Document) error {
		d.Flags = append(d.Flags, f)
		return nil
	})
	return find(s, f.ID, flagList, err)
}

// UpdateFolder edits the folder with the given id.
func (s *Store) UpdateFolder(id string, edit func(*Folder)) (Folder, error) {
	return update(s, id, folders, edit)
}

// UpdateSet edits the set with the given id.
func (s *Store) UpdateSet(id string, edit func(*Set)) (Set, error) {
	return update(s, id, sets, edit)
}

// UpdateFlag edits the flag with the given id.
func (s *Store) UpdateFlag(id string, edit func(*Flag)) (Flag, error) {
	return update(s, id, flagList, edit)
}

// Delete removes a folder, set or flag with everything inside it and returns
// what was removed, ready to be passed to Restore.
func (s *Store) Delete(id string) (Items, error) {
	var removed Items
	err := s.change(func(d *Document) error {
		doomed := map[string]bool{id: true}
		for grown := true; grown; { // collect nested folders
			grown = false
			for _, f := range d.Folders {
				if doomed[f.ParentID] && !doomed[f.ID] {
					doomed[f.ID], grown = true, true
				}
			}
		}
		for _, set := range d.Sets {
			if doomed[set.FolderID] {
				doomed[set.ID] = true
			}
		}
		for _, f := range d.Flags {
			if doomed[f.SetID] {
				doomed[f.ID] = true
			}
		}
		d.Folders, removed.Folders = split(d.Folders, func(f Folder) bool { return doomed[f.ID] })
		d.Sets, removed.Sets = split(d.Sets, func(s Set) bool { return doomed[s.ID] })
		d.Flags, removed.Flags = split(d.Flags, func(f Flag) bool { return doomed[f.ID] })
		if len(removed.Folders)+len(removed.Sets)+len(removed.Flags) == 0 {
			return ErrNotFound
		}
		return nil
	})
	return removed, err
}

// Restore puts back items returned by Delete, keeping their ids.
func (s *Store) Restore(items Items) error {
	return s.change(func(d *Document) error {
		d.Folders = append(d.Folders, items.Folders...)
		d.Sets = append(d.Sets, items.Sets...)
		d.Flags = append(d.Flags, items.Flags...)
		return nil
	})
}

// Replace swaps the whole document and returns the previous one.
func (s *Store) Replace(doc Document) (previous Document, err error) {
	err = s.change(func(d *Document) error {
		previous = d.clone()
		*d = doc.clone()
		return nil
	})
	return previous, err
}

// Merge adds everything in doc under fresh ids, so importing the same file
// twice gives two copies rather than a conflict. It returns the previous
// document.
func (s *Store) Merge(doc Document) (previous Document, err error) {
	err = s.change(func(d *Document) error {
		previous = d.clone()
		ids := map[string]string{"": ""}
		for _, f := range doc.Folders {
			ids[f.ID] = newID()
		}
		for _, f := range doc.Folders {
			f.ID, f.ParentID = ids[f.ID], ids[f.ParentID]
			d.Folders = append(d.Folders, f)
		}
		for _, set := range doc.Sets {
			ids[set.ID] = newID()
			set.ID, set.FolderID = ids[set.ID], ids[set.FolderID]
			d.Sets = append(d.Sets, set)
		}
		for _, f := range doc.Flags {
			f.ID, f.SetID = newID(), ids[f.SetID]
			d.Flags = append(d.Flags, f)
		}
		return nil
	})
	return previous, err
}

// list selects one of a document's slices along with how to read an item's id.
type list[T any] struct {
	items func(*Document) []T
	id    func(T) string
}

var (
	folders  = list[Folder]{func(d *Document) []Folder { return d.Folders }, func(f Folder) string { return f.ID }}
	sets     = list[Set]{func(d *Document) []Set { return d.Sets }, func(s Set) string { return s.ID }}
	flagList = list[Flag]{func(d *Document) []Flag { return d.Flags }, func(f Flag) string { return f.ID }}
)

func (l list[T]) index(d *Document, id string) int {
	return slices.IndexFunc(l.items(d), func(item T) bool { return l.id(item) == id })
}

func update[T any](s *Store, id string, l list[T], edit func(*T)) (T, error) {
	err := s.change(func(d *Document) error {
		i := l.index(d, id)
		if i < 0 {
			return ErrNotFound
		}
		edit(&l.items(d)[i])
		return nil
	})
	return find(s, id, l, err)
}

// find returns the stored item after a change, unless the change failed.
func find[T any](s *Store, id string, l list[T], err error) (item T, _ error) {
	if err != nil {
		return item, err
	}
	doc := s.Snapshot()
	i := l.index(&doc, id)
	if i < 0 {
		return item, ErrNotFound
	}
	return l.items(&doc)[i], nil
}

// split returns the items to keep and those that match, both non-nil.
func split[T any](items []T, match func(T) bool) (keep, matched []T) {
	keep, matched = []T{}, []T{}
	for _, item := range items {
		if match(item) {
			matched = append(matched, item)
		} else {
			keep = append(keep, item)
		}
	}
	return keep, matched
}
