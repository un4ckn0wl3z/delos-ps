package main

// The bin: what an admin deletes is moved to .delos-trash inside its library, so that
// deleting is instant and can be undone, and goes for good after some days.

import (
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const trashDir = ".delos-trash" // folders named .delos-… are never scanned

type Trashed struct {
	ID      string `json:"id"`
	Library string `json:"library"`
	Name    string `json:"name"`
	From    string `json:"from"` // the folder it was in
	Path    string `json:"path"` // where it is now
	Size    int64  `json:"size"`
	User    string `json:"user"`
	T       int64  `json:"t"`
}

type Trash struct {
	mu   sync.Mutex
	file string
	m    map[string]*Trashed
}

func NewTrash(dir string) *Trash {
	t := &Trash{file: filepath.Join(dir, "trash.json"), m: map[string]*Trashed{}}
	readJSONFile(t.file, &t.m)
	return t
}

func treeSize(p string) int64 {
	var n int64
	_ = filepath.WalkDir(p, func(_ string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if st, err := d.Info(); err == nil {
				n += st.Size()
			}
		}
		return nil
	})
	return n
}

// discard deletes a file or folder, by way of the bin when there is one.
func (s *Server) discard(lib Library, abs, user string, forever bool) error {
	if forever || s.settings.Get().TrashDays == 0 {
		return os.RemoveAll(abs)
	}
	x := &Trashed{ID: randHex(6), Library: lib.ID, Name: filepath.Base(abs), From: filepath.Dir(abs), Size: treeSize(abs), User: user, T: time.Now().Unix()}
	dir := filepath.Join(lib.Path, trashDir, x.ID)
	x.Path = filepath.Join(dir, x.Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.Rename(abs, x.Path); err != nil {
		os.Remove(dir)
		return errors.New("it can't be moved to the bin (" + err.Error() + "); delete it for good instead")
	}
	t := s.trash
	t.mu.Lock()
	defer t.mu.Unlock()
	t.m[x.ID] = x
	return writeJSONFile(t.file, t.m)
}

// drop deletes one for good. Locked by the caller.
func (t *Trash) dropLocked(x *Trashed) error {
	if err := os.RemoveAll(filepath.Dir(x.Path)); err != nil {
		return err
	}
	os.Remove(filepath.Dir(filepath.Dir(x.Path))) // only goes when empty
	delete(t.m, x.ID)
	return writeJSONFile(t.file, t.m)
}

func (t *Trash) purge(days int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, x := range t.m {
		if time.Now().Unix()-x.T >= int64(days)*86400 {
			if err := t.dropLocked(x); err != nil {
				log.Printf("bin: %v", err)
			} else {
				log.Printf("bin: %s is gone for good", x.Name)
			}
		}
	}
}

func (t *Trash) restoreLocked(x *Trashed) (string, error) {
	st, err := os.Lstat(x.Path)
	if err != nil {
		return "", errors.New(x.Name + " isn't in the bin any more")
	}
	if err := os.MkdirAll(x.From, 0o755); err != nil {
		return "", err
	}
	to := freeName(x.From, x.Name, st.IsDir())
	if err := os.Rename(x.Path, to); err != nil {
		return "", err
	}
	return to, t.dropLocked(x)
}

func (s *Server) trashRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/trash", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		type row struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			From string `json:"from"`
			Size int64  `json:"size"`
			User string `json:"user"`
			T    int64  `json:"t"`
			Ends int64  `json:"ends"`
		}
		days := s.settings.Get().TrashDays
		out := []row{}
		var total int64
		s.trash.mu.Lock()
		for _, x := range s.trash.m {
			from := x.From
			if l, ok := s.libs.Lib(x.Library); ok {
				if rel, err := filepath.Rel(l.Path, x.From); err == nil {
					from = filepath.ToSlash(filepath.Join(l.Name, rel))
				}
			}
			out = append(out, row{x.ID, x.Name, from, x.Size, x.User, x.T, x.T + int64(days)*86400})
			total += x.Size
		}
		s.trash.mu.Unlock()
		sort.Slice(out, func(i, j int) bool { return out[i].T > out[j].T || out[i].T == out[j].T && out[i].ID < out[j].ID })
		writeJSON(w, 200, map[string]any{"items": out, "size": total, "days": days})
	}))
	// {action: restore | delete, ids: […]}; ids left out = all of them
	mux.HandleFunc("POST /api/admin/trash", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Action string
			IDs    []string
		}
		if !decodeJSONMax(w, r, &b, 1<<20) {
			return
		}
		if b.Action != "restore" && b.Action != "delete" {
			httpErr(w, 400, "unknown action")
			return
		}
		if !s.files.op.TryLock() {
			httpErr(w, 409, "another change to the files is still going")
			return
		}
		defer s.files.op.Unlock()
		t := s.trash
		t.mu.Lock()
		defer t.mu.Unlock()
		if b.IDs == nil {
			for id := range t.m {
				b.IDs = append(b.IDs, id)
			}
		}
		n := 0
		var err error
		for _, id := range b.IDs {
			x := t.m[id]
			if x == nil {
				continue
			}
			if b.Action == "restore" {
				var to string
				if to, err = t.restoreLocked(x); err == nil {
					log.Printf("bin: %s put %s back", userOf(r), to)
				}
			} else if err = t.dropLocked(x); err == nil {
				log.Printf("bin: %s deleted %s for good", userOf(r), x.Name)
			}
			if err != nil {
				break
			}
			n++
		}
		if b.Action == "restore" && n > 0 {
			go s.scan()
		}
		if err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "n": n})
	}))
}
