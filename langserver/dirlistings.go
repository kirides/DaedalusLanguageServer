package langserver

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// dirListings remembers the content of directories, to resolve the many files of
// a .src with one listing per directory instead of several calls per file.
type dirListings map[string]map[string]fs.DirEntry

func listingKey(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(name)
	}
	return name
}

// file returns the absolute path of the regular file at path. It reports false for
// everything that is not certainly one, which then needs to be looked up with
// findPath, e.g. symlinks or names with a different case on other platforms.
func (d dirListings) file(path string) (string, bool) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	dir := filepath.Dir(abs)
	entries, ok := d[dir]
	if !ok {
		list, _ := os.ReadDir(dir) // a directory that can't be listed has no entries
		entries = make(map[string]fs.DirEntry, len(list))
		for _, e := range list {
			entries[listingKey(e.Name())] = e
		}
		d[dir] = entries
	}
	e, ok := entries[listingKey(filepath.Base(abs))]
	if !ok || !e.Type().IsRegular() {
		return "", false
	}
	return abs, true
}
