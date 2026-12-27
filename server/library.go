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
	// Type: "" games; "homebrew" also payloads and app folders; "roms" games for emulators.
	Type     string `json:"type"`
	Homebrew bool   `json:"homebrew,omitempty"` // 0.2's way of saying "homebrew"
}

// Item is one .pkg on disk.
type Item struct {
	ID       string `json:"id"`
	Library  string `json:"library"`
	File     string `json:"file"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	HasIcon  bool   `json:"has_icon"`
	Year     int    `json:"year,omitempty"`
	HasPic   bool   `json:"has_pic"`            // a large background picture
	Warning  string `json:"warning,omitempty"`  // "incomplete" | "sparse" | "downloading" | "broken"
	Homebrew bool   `json:"homebrew,omitempty"` // filled in when listing
	PkgInfo

	path     string
	files    []appFile // an app folder's
	system   *System   // a ROM's
	iconFile string    // where the icon is when it's not in path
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
	for i := range l.libs {
		if l.libs[i].Homebrew {
			l.libs[i].Type, l.libs[i].Homebrew = "homebrew", false
		}
	}
	if len(l.libs) == 0 && root != "" {
		if _, err := l.Add("Games", root, ""); err != nil {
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

func validType(t string) bool { return t == "" || t == "homebrew" || t == "roms" }

func (l *Libraries) Add(name, path, typ string) (Library, error) {
	if !validType(typ) {
		return Library{}, errors.New("unknown kind of library")
	}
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
	x := Library{ID: randHex(4), Name: name, Path: abs, Type: typ}
	l.libs = append(l.libs, x)
	return x, writeJSONFile(l.file, l.libs)
}

func (l *Libraries) SetType(id, typ string) error {
	if !validType(typ) {
		return errors.New("unknown kind of library")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.libs {
		if l.libs[i].ID == id {
			l.libs[i].Type = typ
			return writeJSONFile(l.file, l.libs)
		}
	}
	return errors.New("no such library")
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

func itemID(lib, path string) string {
	sum := sha256.Sum256([]byte(lib + "\x00" + path))
	return hex.EncodeToString(sum[:8])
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
		if lib.Type == "roms" {
			for _, it := range scanROMs(lib, func(rel string, err error) { skipped = append(skipped, Skipped{lib.ID, rel, err.Error()}) }) {
				items, byID[it.ID] = append(items, it), it
			}
			continue
		}
		_ = filepath.WalkDir(lib.Path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				log.Printf("scan: %v", err)
				return nil // keep going with the rest
			}
			if d.IsDir() && strings.HasPrefix(d.Name(), ".delos-") { // the bin, an archive being unpacked
				return filepath.SkipDir
			}
			ext := strings.ToLower(filepath.Ext(p))
			app := lib.Type == "homebrew" && d.IsDir() && p != lib.Path && isAppFolder(p)
			payload := lib.Type == "homebrew" && !d.IsDir() && (ext == ".elf" || ext == ".bin")
			if !app && !payload && (d.IsDir() || ext != ".pkg") {
				return nil
			}
			st, err := os.Stat(p) // follows links to files
			if err != nil || !app && !st.Mode().IsRegular() {
				return nil
			}
			id := itemID(lib.ID, p)
			rel, _ := filepath.Rel(lib.Path, p)
			skip := func(err error) error {
				skipped = append(skipped, Skipped{lib.ID, rel, err.Error()})
				return nil
			}
			if app || payload {
				var it *Item
				if app {
					it, err = readApp(p)
				} else {
					it, err = readPayload(p, st)
				}
				if err != nil {
					skip(err)
				} else {
					it.ID, it.Library, it.File = id, lib.ID, rel
					items, byID[id] = append(items, it), it
				}
				if app {
					return filepath.SkipDir // its own .elf files belong to it
				}
				return nil
			}
			if o := old[id]; o != nil && o.Size == st.Size() && o.Modified == st.ModTime().Unix() && o.Warning == "" {
				items, byID[id] = append(items, o), o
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
	order := map[string]int{"game": 0, "patch": 1, "dlc": 2, "other": 3, "app": 4, "payload": 5}
	// Games by name; a game's updates and add-ons follow it, whatever they call themselves.
	key := func(it *Item) string {
		if it.TitleID == "" || it.Kind == "rom" {
			return it.ID
		}
		return it.TitleID
	}
	name := map[string]string{}
	for _, it := range items {
		if _, ok := name[key(it)]; !ok || it.Kind == "game" {
			name[key(it)] = strings.ToLower(it.Title)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if x, y := name[key(a)], name[key(b)]; x != y {
			return x < y
		}
		if x, y := key(a), key(b); x != y {
			return x < y
		}
		if order[a.Kind] != order[b.Kind] {
			return order[a.Kind] < order[b.Kind]
		}
		return a.Version < b.Version
	})

	l.mu.Lock()
	l.items, l.byID, l.skipped, l.scanned = items, byID, skipped, time.Now()
	l.mu.Unlock()
	log.Printf("scan: %d items, %d skipped, %s", len(items), len(skipped), time.Since(start).Round(time.Millisecond))
}
