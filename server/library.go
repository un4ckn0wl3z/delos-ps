package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Library is a folder of .pkg files with a name; users see all or some of them.
type Library struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// Item is one .pkg on disk.
type Item struct {
	ID       string `json:"id"`
	Library  string `json:"library"`
	File     string `json:"file"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	HasIcon  bool   `json:"has_icon"`
	HasPic   bool   `json:"has_pic"`           // a large background picture
	Warning  string `json:"warning,omitempty"` // "incomplete" | "sparse" | "downloading"
	PkgInfo

	path string
}

// Skipped is a .pkg that could not be read, with the reason.
type Skipped struct {
	Library string `json:"library"`
	File    string `json:"file"`
	Reason  string `json:"reason"`
}

type Libraries struct {
	file   string
	scanMu sync.Mutex // one scan at a time

	mu      sync.RWMutex
	libs    []Library
	items   []*Item
	byID    map[string]*Item
	skipped []Skipped
	scanned time.Time
}

func NewLibraries(dir, root string) *Libraries {
	l := &Libraries{file: filepath.Join(dir, "libraries.json"), byID: map[string]*Item{}}
	readJSONFile(l.file, &l.libs)
	if len(l.libs) == 0 && root != "" {
		if _, err := l.Add("Games", root); err != nil {
			log.Printf("library %s: %v", root, err)
		}
	}
	return l
}

func (l *Libraries) List() []Library {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return append([]Library{}, l.libs...)
}

func (l *Libraries) Lib(id string) (Library, bool) {
	for _, x := range l.List() {
		if x.ID == id {
			return x, true
		}
	}
	return Library{}, false
}

func (l *Libraries) Add(name, path string) (Library, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 {
		return Library{}, errors.New("give the library a name (up to 64 characters)")
	}
	abs, err := filepath.Abs(expandHome(strings.TrimSpace(path)))
	if err != nil {
		return Library{}, err
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return Library{}, errors.New("no such folder: " + abs)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, x := range l.libs {
		if x.Path == abs {
			return Library{}, errors.New("that folder is already the library " + x.Name)
		}
	}
	x := Library{ID: randHex(4), Name: name, Path: abs}
	l.libs = append(l.libs, x)
	return x, writeJSONFile(l.file, l.libs)
}

// Remove takes a library off the list. Its files are not touched.
func (l *Libraries) Remove(id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, x := range l.libs {
		if x.ID == id {
			l.libs = append(append([]Library{}, l.libs[:i]...), l.libs[i+1:]...)
			return writeJSONFile(l.file, l.libs)
		}
	}
	return errors.New("no such library")
}

func (l *Libraries) Get(id string) *Item {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.byID[id]
}

func (l *Libraries) Snapshot() ([]*Item, []Skipped, time.Time) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.items, l.skipped, l.scanned
}

func (l *Libraries) Scan() {
	l.scanMu.Lock()
	defer l.scanMu.Unlock()
	start := time.Now()

	l.mu.RLock()
	old := l.byID
	l.mu.RUnlock()

	items, skipped, byID := []*Item{}, []Skipped{}, map[string]*Item{}
	for _, lib := range l.List() {
		_ = filepath.WalkDir(lib.Path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				log.Printf("scan: %v", err)
				return nil // keep going with the rest
			}
			if d.IsDir() || !strings.EqualFold(filepath.Ext(p), ".pkg") {
				return nil
			}
			st, err := os.Stat(p) // follows links to files
			if err != nil || !st.Mode().IsRegular() {
				return nil
			}
			sum := sha256.Sum256([]byte(lib.ID + "\x00" + p))
			id := hex.EncodeToString(sum[:8])
			if o := old[id]; o != nil && o.Size == st.Size() && o.Modified == st.ModTime().Unix() && o.Warning == "" {
				items, byID[id] = append(items, o), o
				return nil
			}
			rel, _ := filepath.Rel(lib.Path, p)
			skip := func(err error) error {
				skipped = append(skipped, Skipped{lib.ID, rel, err.Error()})
				return nil
			}
			f, err := os.Open(p)
			if err != nil {
				return skip(err)
			}
			defer f.Close()
			info, err := parsePkg(f, st.Size())
			if err != nil {
				return skip(err)
			}
			it := &Item{ID: id, Library: lib.ID, File: rel, Size: st.Size(), Modified: st.ModTime().Unix(),
				HasIcon: info.iconSize > 0, HasPic: info.picSize > 0, PkgInfo: *info, path: p}
			if it.Title == "" {
				it.Title = strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
			}
			switch {
			case info.wantSize > st.Size():
				it.Warning = "incomplete"
			case sparse(st):
				it.Warning = "sparse" // rtorrent makes the file full size before it has the data
			}
			items, byID[id] = append(items, it), it
			return nil
		})
	}
	order := map[string]int{"game": 0, "patch": 1, "dlc": 2, "other": 3}
	// Games by name; a game's updates and add-ons follow it, whatever they call themselves.
	name := map[string]string{}
	for _, it := range items {
		if n, ok := name[it.TitleID]; !ok || it.Kind == "game" && n != strings.ToLower(it.Title) {
			name[it.TitleID] = strings.ToLower(it.Title)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if x, y := name[a.TitleID], name[b.TitleID]; x != y {
			return x < y
		}
		if a.TitleID != b.TitleID {
			return a.TitleID < b.TitleID
		}
		if order[a.Kind] != order[b.Kind] {
			return order[a.Kind] < order[b.Kind]
		}
		return a.Version < b.Version
	})

	l.mu.Lock()
	l.items, l.byID, l.skipped, l.scanned = items, byID, skipped, time.Now()
	l.mu.Unlock()
	log.Printf("scan: %d pkg, %d skipped, %s", len(items), len(skipped), time.Since(start).Round(time.Millisecond))
}
