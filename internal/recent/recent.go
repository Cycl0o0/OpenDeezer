// Package recent keeps what each listener last searched for, in a private file
// of their own on this device. A listener is a session.Owner's Key; the empty one
// is nobody, for whom nothing is kept.
package recent

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
)

// maxSearches bounds the list, and maxLength one search in it.
const (
	maxSearches = 20
	maxLength   = 200
)

var mu sync.Mutex // held from reading a list to writing it back

// file is where a listener's searches are.
func file(owner string) string { return "searches-" + owner + ".json" }

// Searches returns the listener's searches, the last one first. A damaged file is an empty
// list.
func Searches(owner string) []string {
	mu.Lock()
	defer mu.Unlock()
	return read(owner)
}

func read(owner string) []string {
	list := []string{}
	dir, err := config.Dir()
	if err != nil || owner == "" {
		return list
	}
	b, err := os.ReadFile(filepath.Join(dir, file(owner)))
	if err != nil || json.Unmarshal(b, &list) != nil || list == nil {
		return []string{}
	}
	return list
}

// Add puts query at the top of the listener's list. The same search in other capitals is
// not kept twice.
func Add(owner string, query string) error {
	query = strings.Join(strings.Fields(query), " ") // one line, also when pasted
	if owner == "" || query == "" || len(query) > maxLength {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	old := read(owner)
	if len(old) > 0 && old[0] == query {
		return nil
	}
	list := append([]string{query}, slices.DeleteFunc(old, func(s string) bool { return strings.EqualFold(s, query) })...)
	b, err := json.Marshal(list[:min(len(list), maxSearches)])
	if err != nil {
		return err
	}
	return config.WriteFile(file(owner), string(b))
}

// Clear deletes the listener's list.
func Clear(owner string) error {
	mu.Lock()
	defer mu.Unlock()
	dir, err := config.Dir()
	if err != nil || owner == "" {
		return err
	}
	if err := os.Remove(filepath.Join(dir, file(owner))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
