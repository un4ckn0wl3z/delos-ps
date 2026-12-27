package main

// Files: what is in the libraries' folders, for admins to move, rename and delete.
// Torrents follow the files they seed when they are moved whole; when only a part of one
// moves or goes, it is taken off rtorrent's list. Nothing is touched while a console or a
// download is using it. Within a disk a move is instant, between disks it is a copy that
// is checked before the original goes.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type fileJob struct {
	Total   int64    `json:"total"` // bytes to copy, 0 while everything stays on its disk
	Done    int64    `json:"done"`
	Current string   `json:"current"`
	Moved   int      `json:"moved"`
	Notes   []string `json:"notes"`
	Running bool     `json:"running"`
}

type FileJobs struct {
	mu  sync.Mutex // the job's numbers
	cur fileJob
	op  sync.Mutex // one change to the files at a time
}

func (f *FileJobs) set(fn func(*fileJob)) {
	f.mu.Lock()
	fn(&f.cur)
	f.mu.Unlock()
}

func (f *FileJobs) get() fileJob {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.cur
	c.Notes = append([]string{}, c.Notes...)
	return c
}

// place turns "<library>/<path in it>" into a real path that stays inside the library,
// links to folders included.
func (s *Server) place(p string) (lib Library, abs, rel string, err error) {
	id, rel, _ := strings.Cut(strings.Trim(p, "/"), "/")
	lib, ok := s.libs.Lib(id)
	if !ok {
		return lib, "", "", errors.New("no such library")
	}
	rel = strings.Trim(path.Clean("/"+rel), "/")
	abs = filepath.Join(lib.Path, filepath.FromSlash(rel))
	if rel == "" {
		return lib, abs, "", nil
	}
	root, err1 := filepath.EvalSymlinks(lib.Path)
	parent, err2 := filepath.EvalSymlinks(filepath.Dir(abs))
	if !under(lib.Path, abs) || err1 != nil || err2 != nil || !under(root, parent) {
		return lib, "", "", errors.New("no such file or folder")
	}
	return lib, abs, rel, nil
}

// folderAt is place for a folder to look or put things in: a link that leads out is no such folder.
func (s *Server) folderAt(p string) (Library, string, string, error) {
	lib, abs, rel, err := s.place(p)
	if err != nil {
		return lib, "", "", err
	}
	root, err1 := filepath.EvalSymlinks(lib.Path)
	real, err2 := filepath.EvalSymlinks(abs)
	if err1 != nil || err2 != nil || !under(root, real) {
		return lib, "", "", errors.New("no such folder")
	}
	if st, err := os.Stat(real); err != nil || !st.IsDir() {
		return lib, "", "", errors.New("no such folder")
	}
	return lib, abs, rel, nil
}

// onDisk: the paths an item is made of. A ROM's path is only the folder its files are in.
func (it *Item) onDisk() []string {
	if it.Kind != "rom" {
		return []string{it.path}
	}
	out := make([]string, len(it.files))
	for i, f := range it.files {
		out[i] = filepath.Join(it.path, filepath.FromSlash(f.path))
	}
	return out
}

// inUse says why a file or folder must stay where it is for now.
func (s *Server) inUse(abs string) error {
	d := s.downloads
	d.mu.Lock()
	for _, x := range d.m {
		if p, err := d.part(x); err == nil && x.State != "done" && under(abs, p) {
			if _, err := os.Lstat(p); err == nil || x.busy {
				d.mu.Unlock()
				return errors.New(filepath.Base(abs) + ": a download isn't finished there; let it finish or remove it first")
			}
		}
	}
	d.mu.Unlock()
	if s.unpacker.using(abs) {
		return errors.New(filepath.Base(abs) + ": an archive is being unpacked there")
	}
	if s.checker.using(abs) {
		return errors.New(filepath.Base(abs) + ": it is being checked; wait, or stop the check")
	}
	for _, id := range s.xfers.active() {
		it := s.libs.Get(id)
		if it == nil {
			continue
		}
		for _, p := range it.onDisk() {
			if under(abs, p) || under(p, abs) {
				return errors.New(filepath.Base(abs) + ": a console is downloading it right now")
			}
		}
	}
	return nil
}

func (s *Server) handleFilesList(w http.ResponseWriter, r *http.Request) {
	lib, abs, rel, err := s.folderAt(r.URL.Query().Get("dir"))
	if err != nil {
		httpErr(w, 404, err.Error())
		return
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		httpErr(w, 404, "no such folder")
		return
	}
	type row struct {
		Name     string `json:"name"`
		Dir      bool   `json:"dir"`
		Size     int64  `json:"size"` // a folder's: what the library found in it
		Modified int64  `json:"modified"`
		Title    string `json:"title,omitempty"` // what the library calls it
		Items    int    `json:"items,omitempty"`
		Torrent  bool   `json:"torrent,omitempty"`
		Archive  bool   `json:"archive,omitempty"` // can be unpacked
	}
	items, _, _ := s.libs.Snapshot()
	tors, _ := s.torrents.List()
	out := []row{}
	for _, e := range entries {
		st, err := e.Info()
		if err != nil || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(abs, e.Name())
		x := row{Name: e.Name(), Dir: e.IsDir(), Modified: st.ModTime().Unix()}
		if !x.Dir {
			x.Size = st.Size()
			_, x.Archive, _ = archiveOf(x.Name)
		}
		for _, it := range items {
			if it.Library != lib.ID {
				continue
			}
			for i, q := range it.onDisk() {
				switch {
				case q == p:
					x.Title = it.Title
					if x.Dir {
						x.Size = it.Size
					}
				case x.Dir && i == 0 && under(p, q):
					x.Items++
					x.Size += it.Size
				}
			}
		}
		for _, t := range tors {
			if b := t.dataPath(); b != "" && (under(p, b) || under(b, p)) {
				x.Torrent = true
			}
		}
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	_, free, _ := diskUsage(abs)
	writeJSON(w, 200, map[string]any{"library": lib.ID, "dir": rel, "entries": out, "free": free, "job": s.files.get(), "unpack": s.unpacker.list(), "trashDays": s.settings.Get().TrashDays})
}

type torrentMove struct {
	hash, base string
	multi, on  bool
}

// torrentsOf splits the torrents touching a path into those wholly inside it and the rest.
func (s *Server) torrentsOf(abs string) (whole []torrentMove, part []rtItem, err error) {
	s.torrents.mu.Lock()
	s.torrents.listed = time.Time{} // as things are now, not five seconds ago
	_, off := s.torrents.rtLocked()
	s.torrents.mu.Unlock()
	if off != nil {
		return nil, nil, nil // no rtorrent here
	}
	list, err := s.torrents.List()
	if err != nil {
		return nil, nil, fmt.Errorf("rtorrent doesn't answer, so its torrents could break: %w", err)
	}
	for _, t := range list {
		if b := t.dataPath(); b == "" {
			continue
		} else if b = filepath.Clean(b); under(abs, b) {
			whole = append(whole, torrentMove{t.Hash, b, t.Multi, t.Started})
		} else if under(b, abs) {
			part = append(part, t)
		}
	}
	return whole, part, nil
}

func (s *Server) dropTorrent(hash string) { // off the list; the files stay
	if err := s.torrents.do(func(rt *RTorrent) error { return rt.Erase(hash) }); err != nil {
		log.Printf("files: torrent %s: %v", hash, err)
	}
}

func freeName(dir, name string, isDir bool) string {
	stem, ext := name, ""
	if !isDir {
		ext = filepath.Ext(name)
		stem = strings.TrimSuffix(name, ext)
	}
	p := filepath.Join(dir, name)
	for i := 2; ; i++ {
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			return p
		}
		p = filepath.Join(dir, stem+" ("+strconv.Itoa(i)+")"+ext)
	}
}

// relocate moves abs to dest and takes the torrents along.
func (s *Server) relocate(abs, dest string) error {
	whole, part, err := s.torrentsOf(abs)
	if err != nil {
		return err
	}
	each := func(action string) {
		for _, t := range whole {
			if t.on {
				_ = s.torrents.do(func(rt *RTorrent) error { return rt.Do(t.hash, action) })
			}
		}
	}
	each("stop")
	if err := os.Rename(abs, dest); err != nil {
		if errors.Is(err, syscall.EXDEV) || strings.Contains(err.Error(), "not same device") || strings.Contains(err.Error(), "different disk") {
			err = s.copyOver(abs, dest)
		}
		if err != nil {
			each("start")
			return err
		}
	}
	for _, t := range part {
		s.dropTorrent(t.Hash)
		s.files.set(func(j *fileJob) {
			j.Notes = append(j.Notes, "Only a part of the torrent “"+t.Name+"” was moved, so it no longer seeds.")
		})
	}
	for _, t := range whole {
		now := dest + strings.TrimPrefix(t.base, abs)
		err := s.torrents.do(func(rt *RTorrent) error {
			var err error
			if t.multi {
				_, err = rt.Call("d.directory_base.set", t.hash, now)
			} else if filepath.Base(now) == filepath.Base(t.base) {
				_, err = rt.Call("d.directory.set", t.hash, filepath.Dir(now))
			} else {
				err = errors.New("its file has another name now")
			}
			if err == nil && t.on {
				err = rt.Do(t.hash, "start")
			}
			return err
		})
		if err != nil {
			s.dropTorrent(t.hash)
			s.files.set(func(j *fileJob) {
				j.Notes = append(j.Notes, "A torrent could not follow "+filepath.Base(dest)+" ("+err.Error()+"), so it no longer seeds.")
			})
		}
	}
	return nil
}

// copyOver is a move between disks: copy, compare, then delete the original.
func (s *Server) copyOver(src, dst string) error {
	var total int64
	if err := filepath.WalkDir(src, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if st, err := d.Info(); err == nil {
				total += st.Size()
			}
		}
		return err
	}); err != nil {
		return err
	}
	if _, free, ok := diskUsage(filepath.Dir(dst)); ok && uint64(total) > free {
		return errors.New("the other disk is too full for it")
	}
	s.files.set(func(j *fileJob) { j.Total += total })
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		to := dst + strings.TrimPrefix(p, src)
		switch {
		case d.IsDir():
			return os.MkdirAll(to, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(l, to)
		case !d.Type().IsRegular():
			return errors.New(d.Name() + " is not a plain file")
		}
		return s.copyFile(p, to)
	})
	if err != nil {
		os.RemoveAll(dst)
		return err
	}
	return os.RemoveAll(src)
}

func (s *Server) copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, st.Mode().Perm())
	if err != nil {
		return err
	}
	n, err := io.CopyBuffer(struct{ io.Writer }{out}, io.TeeReader(in, writerFunc(func(p []byte) (int, error) {
		s.files.set(func(j *fileJob) { j.Done += int64(len(p)) })
		return len(p), nil
	})), make([]byte, 1<<20))
	if err == nil {
		err = out.Sync()
	}
	if e := out.Close(); err == nil {
		err = e
	}
	if err == nil && n != st.Size() {
		err = errors.New(filepath.Base(from) + " changed while it was copied")
	}
	if err == nil {
		err = os.Chtimes(to, st.ModTime(), st.ModTime())
	}
	return err
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// picked resolves the paths of a request; none may be a library itself, or be in use.
func (s *Server) picked(paths []string) (abs []string, err error) {
	if len(paths) == 0 || len(paths) > 1000 {
		return nil, errors.New("pick some files")
	}
	for _, p := range paths {
		_, a, rel, err := s.place(p)
		if err != nil {
			return nil, err
		}
		if rel == "" {
			return nil, errors.New("that is a whole library")
		}
		if _, err := os.Lstat(a); err != nil {
			return nil, errors.New(path.Base(rel) + " isn't there any more")
		}
		for _, l := range s.libs.List() {
			if under(a, l.Path) {
				return nil, errors.New("the library " + l.Name + " is in there")
			}
		}
		if err := s.inUse(a); err != nil {
			return nil, err
		}
		abs = append(abs, a)
	}
	return abs, nil
}

func (s *Server) fileRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/files", s.adminOnly(s.handleFilesList))
	// change: a handler that has the files to itself.
	change := func(h func(r *http.Request, b fileAsk) (int, error)) http.HandlerFunc {
		return s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
			var b fileAsk
			if !decodeJSONMax(w, r, &b, 1<<20) {
				return
			}
			if !s.files.op.TryLock() {
				httpErr(w, 409, "another change to the files is still going")
				return
			}
			n, err := h(r, b)
			if n >= 0 { // a move keeps going and unlocks by itself
				s.files.op.Unlock()
			}
			if err != nil {
				httpErr(w, 400, err.Error())
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "n": n})
		})
	}
	mux.HandleFunc("POST /api/admin/files/mkdir", change(func(r *http.Request, b fileAsk) (int, error) {
		_, dir, _, err := s.folderAt(b.To)
		if err != nil {
			return 0, err
		}
		name := cleanName(b.Name)
		if name == "" {
			return 0, errors.New("give it a name")
		}
		return 1, os.Mkdir(filepath.Join(dir, name), 0o755)
	}))
	mux.HandleFunc("POST /api/admin/files/rename", change(func(r *http.Request, b fileAsk) (int, error) {
		abs, err := s.picked(b.Paths)
		if err != nil {
			return 0, err
		}
		name := cleanName(b.Name)
		if name == "" || len(abs) != 1 {
			return 0, errors.New("give it a name")
		}
		dest := filepath.Join(filepath.Dir(abs[0]), name)
		if _, err := os.Lstat(dest); err == nil && !strings.EqualFold(dest, abs[0]) {
			return 0, errors.New("something there has that name already")
		}
		s.files.set(func(j *fileJob) { *j = fileJob{} })
		if err := s.relocate(abs[0], dest); err != nil {
			return 0, err
		}
		log.Printf("files: %s renamed %s to %q", userOf(r), abs[0], name)
		go s.scan()
		return 1, nil
	}))
	mux.HandleFunc("POST /api/admin/files/delete", change(func(r *http.Request, b fileAsk) (int, error) {
		abs, err := s.picked(b.Paths)
		if err != nil {
			return 0, err
		}
		defer func() { go s.scan() }()
		for i, a := range abs {
			whole, part, err := s.torrentsOf(a)
			if err != nil {
				return i, err
			}
			for _, t := range whole {
				s.dropTorrent(t.hash)
			}
			for _, t := range part {
				s.dropTorrent(t.Hash)
			}
			lib, _, _, err := s.place(b.Paths[i])
			if err != nil {
				return i, err
			}
			if err := s.discard(lib, a, userOf(r), b.Forever); err != nil {
				return i, err
			}
			log.Printf("files: %s deleted %s (for good: %v)", userOf(r), a, b.Forever || s.settings.Get().TrashDays == 0)
		}
		return len(abs), nil
	}))
	mux.HandleFunc("POST /api/admin/files/move", change(func(r *http.Request, b fileAsk) (int, error) {
		_, dir, _, err := s.folderAt(b.To)
		if err != nil {
			return 0, err
		}
		abs, err := s.picked(b.Paths)
		if err != nil {
			return 0, err
		}
		for _, a := range abs {
			if under(a, dir) {
				return 0, errors.New("a folder can't go into itself")
			}
		}
		s.files.set(func(j *fileJob) { *j = fileJob{Running: true} })
		who := userOf(r)
		go func() {
			defer s.files.op.Unlock()
			for _, a := range abs {
				if filepath.Dir(a) == dir {
					continue
				}
				st, err := os.Lstat(a)
				s.files.set(func(j *fileJob) { j.Current = filepath.Base(a) })
				if err == nil {
					dest := freeName(dir, filepath.Base(a), st.IsDir())
					if err = s.relocate(a, dest); err == nil {
						log.Printf("files: %s moved %s to %s", who, a, dest)
						s.files.set(func(j *fileJob) { j.Moved++ })
						continue
					}
				}
				log.Printf("files: %s could not be moved: %v", a, err)
				s.files.set(func(j *fileJob) { j.Notes = append(j.Notes, filepath.Base(a)+" was not moved: "+err.Error()) })
			}
			s.scan()
			s.files.set(func(j *fileJob) { j.Running, j.Current = false, "" })
		}()
		return -1, nil
	}))
}

type fileAsk struct {
	Paths []string `json:"paths"` // "<library>/<path>"
	To    string   `json:"to"`
	Name  string   `json:"name"`
	// Forever: past the bin.
	Forever bool `json:"forever"`
}
