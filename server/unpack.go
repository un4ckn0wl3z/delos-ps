package main

// Unpacks .zip, .rar and .7z, in one file or in parts. Everything goes to a hidden folder
// first and gets its place when the whole archive was read and its checksums were right.
// One archive at a time.

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bodgit/sevenzip"
	"github.com/nwaples/rardecode/v2"
)

const (
	maxUnpackFiles = 100000
	keepFree       = 256 << 20 // room left on the disk whatever an archive holds
)

var (
	partRarRe = regexp.MustCompile(`(?i)^(.+)\.part0*([0-9]+)\.rar$`)
	oldRarRe  = regexp.MustCompile(`(?i)^(.+)\.r([0-9]{2,3})$`)
	part7zRe  = regexp.MustCompile(`(?i)^(.+\.7z)\.0*([0-9]+)$`)
)

// archiveOf: the name an archive's parts share, and whether this one is where it starts.
func archiveOf(name string) (base string, first, ok bool) {
	if m := partRarRe.FindStringSubmatch(name); m != nil {
		return strings.ToLower(m[1]) + ".rar", m[2] == "1", true
	}
	if m := oldRarRe.FindStringSubmatch(name); m != nil {
		return strings.ToLower(m[1]) + ".rar", false, true
	}
	if m := part7zRe.FindStringSubmatch(name); m != nil {
		return strings.ToLower(m[1]), m[2] == "1", true
	}
	switch extOf(name) {
	case "zip", "rar", "7z":
		return strings.ToLower(name), true, true
	}
	return "", false, false
}

type packed struct {
	name string
	size int64 // -1 when it isn't known
	dir  bool
	odd  bool // a link or a device
	mod  time.Time
	open func() (io.ReadCloser, error)
}

// eachPacked goes through an archive in order. parts are the files it is made of.
func eachPacked(file, password string, on func(packed) error) (parts []string, err error) {
	switch {
	case extOf(file) == "zip":
		z, err := zip.OpenReader(file)
		if err != nil {
			return nil, err
		}
		defer z.Close()
		for _, f := range z.File {
			if f.Flags&1 != 0 {
				return nil, errors.New("a .zip with a password can't be opened here")
			}
			m := f.Mode()
			if err := on(packed{f.Name, int64(f.UncompressedSize64), m.IsDir(), !m.IsDir() && !m.IsRegular(), f.Modified, f.Open}); err != nil {
				return nil, err
			}
		}
		return []string{file}, nil
	case extOf(file) == "rar":
		var opts []rardecode.Option
		if password != "" {
			opts = append(opts, rardecode.Password(password))
		}
		z, err := rardecode.OpenReader(file, opts...)
		if err != nil {
			return nil, err
		}
		defer z.Close()
		for {
			h, err := z.Next()
			if err == io.EOF {
				return z.Volumes(), nil
			}
			if err != nil {
				return nil, err
			}
			size := h.UnPackedSize
			if h.UnKnownSize {
				size = -1
			}
			m := h.Mode()
			if err := on(packed{h.Name, size, h.IsDir, !h.IsDir && !m.IsRegular(), h.ModificationTime,
				func() (io.ReadCloser, error) { return io.NopCloser(z), nil }}); err != nil {
				return nil, err
			}
		}
	default:
		z, err := sevenzip.OpenReaderWithPassword(file, password)
		if err != nil {
			return nil, err
		}
		defer z.Close()
		for _, f := range z.File {
			m := f.Mode()
			if err := on(packed{f.Name, int64(f.UncompressedSize), m.IsDir(), !m.IsDir() && !m.IsRegular(), f.Modified, f.Open}); err != nil {
				return nil, err
			}
		}
		return z.Volumes(), nil
	}
}

func unpackErr(err error) error {
	switch {
	case errors.Is(err, rardecode.ErrArchiveEncrypted), errors.Is(err, rardecode.ErrArchivedFileEncrypted):
		return errors.New("it has a password")
	case errors.Is(err, rardecode.ErrBadPassword):
		return errors.New("that is not its password")
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("one of its parts is missing")
	case errors.Is(err, zip.ErrChecksum), errors.Is(err, rardecode.ErrBadFileChecksum), strings.Contains(err.Error(), "checksum error"):
		return errors.New("the archive is damaged: a checksum is wrong")
	}
	var re *sevenzip.ReadError
	if errors.As(err, &re) && re.Encrypted {
		return errors.New("it has a password, or that is not its password")
	}
	return err
}

type unpackJob struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	State   string `json:"state"` // waiting running done failed
	Done    int64  `json:"done"`
	Total   int64  `json:"total"` // 0 = not known
	Note    string `json:"note"`
	file    string
	lib     Library
	user    string
	pass    string
	byHand  bool
	stopped bool
}

type Unpacker struct {
	s    *Server
	mu   sync.Mutex
	jobs []*unpackJob // oldest first
	wake chan struct{}
}

func NewUnpacker(s *Server) *Unpacker { return &Unpacker{s: s, wake: make(chan struct{}, 1)} }

func (u *Unpacker) add(lib Library, file, user, pass string, byHand bool) {
	u.mu.Lock()
	for _, j := range u.jobs {
		if j.file == file && (j.State == "waiting" || j.State == "running") {
			u.mu.Unlock()
			return
		}
	}
	u.jobs = append(u.jobs, &unpackJob{ID: randHex(6), Name: filepath.Base(file), State: "waiting", file: file, lib: lib, user: user, pass: pass, byHand: byHand})
	for len(u.jobs) > 50 && (u.jobs[0].State == "done" || u.jobs[0].State == "failed") {
		u.jobs = u.jobs[1:]
	}
	u.mu.Unlock()
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

func (u *Unpacker) list() []unpackJob {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := []unpackJob{}
	for i := len(u.jobs) - 1; i >= 0; i-- {
		out = append(out, *u.jobs[i])
	}
	return out
}

func (u *Unpacker) busy() bool {
	for _, j := range u.list() {
		if j.State == "running" || j.State == "waiting" {
			return true
		}
	}
	return false
}

// using: an archive in abs that is being read or is about to be.
func (u *Unpacker) using(abs string) bool {
	for _, j := range u.list() {
		if (j.State == "running" || j.State == "waiting") && (under(abs, j.file) || filepath.Dir(j.file) == abs) {
			return true
		}
	}
	return false
}

func (u *Unpacker) Loop() {
	for range u.wake {
		for {
			u.mu.Lock()
			var j *unpackJob
			for _, x := range u.jobs {
				if x.State == "waiting" {
					j = x
					break
				}
			}
			if j != nil {
				j.State = "running"
			}
			u.mu.Unlock()
			if j == nil {
				break
			}
			to, err := u.run(j)
			u.mu.Lock()
			if err != nil {
				j.State, j.Note = "failed", err.Error()
				log.Printf("unpack: %s: %v", j.file, err)
			} else {
				j.State, j.Note = "done", to
				log.Printf("unpack: %s is unpacked (%s)", j.file, j.user)
			}
			j.pass = ""
			u.mu.Unlock()
			if err != nil {
				u.s.notifier.Problem("“" + j.Name + "” could not be unpacked: " + err.Error())
			} else {
				u.s.notifier.Done("“" + j.Name + "” is unpacked.")
				u.s.scan()
			}
		}
	}
}

// packedPath makes a safe path out of one in an archive, or "" when there is none.
func packedPath(name string) string {
	var out []string
	for _, p := range strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' }) {
		if p == "." || p == "" {
			continue
		}
		if p == ".." {
			return ""
		}
		if p = cleanName(p); p == "" {
			return ""
		}
		out = append(out, p)
	}
	return filepath.Join(out...)
}

func (u *Unpacker) run(j *unpackJob) (string, error) {
	dir := filepath.Dir(j.file)
	var total int64
	files := 0
	known := true
	if _, err := eachPackedList(j.file, j.pass, func(p packed) {
		files++
		if p.size < 0 {
			known = false
		} else {
			total += p.size
		}
	}); err != nil {
		return "", unpackErr(err)
	}
	if files == 0 {
		return "", errors.New("it is empty, or not an archive")
	}
	if files > maxUnpackFiles {
		return "", errors.New("it holds too many files")
	}
	room := func(need int64) error {
		if _, free, ok := diskUsage(dir); ok && uint64(need)+keepFree > free {
			return errors.New("the disk is too full for it")
		}
		return nil
	}
	if err := room(total); err != nil {
		return "", err
	}
	if known {
		u.mu.Lock()
		j.Total = total
		u.mu.Unlock()
	}
	tmp := filepath.Join(dir, ".delos-unpack-"+j.ID)
	if err := os.Mkdir(tmp, 0o755); err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	var sinceCheck int64
	buf := make([]byte, 1<<20)
	links := 0
	parts, err := eachPacked(j.file, j.pass, func(p packed) error {
		if p.odd {
			links++ // a link could lead out of the library
			return nil
		}
		rel := packedPath(p.name)
		if rel == "" {
			if p.dir {
				return nil
			}
			return fmt.Errorf("it holds a path that can't be used: %q", clip(p.name, 100))
		}
		to := filepath.Join(tmp, rel)
		if p.dir {
			return os.MkdirAll(to, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		in, err := p.open()
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		_, err = io.CopyBuffer(struct{ io.Writer }{out}, struct{ io.Reader }{io.TeeReader(in, writerFunc(func(b []byte) (int, error) {
			u.mu.Lock()
			j.Done += int64(len(b))
			u.mu.Unlock()
			if sinceCheck += int64(len(b)); sinceCheck > 64<<20 {
				sinceCheck = 0
				if err := room(0); err != nil {
					return 0, err
				}
			}
			return len(b), nil
		}))}, buf)
		if e := out.Close(); err == nil {
			err = e
		}
		if err == nil && !p.mod.IsZero() {
			_ = os.Chtimes(to, p.mod, p.mod)
		}
		return err
	})
	if err != nil {
		return "", unpackErr(err)
	}
	tops, err := os.ReadDir(tmp)
	if err != nil || len(tops) == 0 {
		return "", errors.New("there was nothing in it to unpack")
	}
	var dest string
	if len(tops) == 1 {
		dest = freeName(dir, tops[0].Name(), tops[0].IsDir())
		err = os.Rename(filepath.Join(tmp, tops[0].Name()), dest)
	} else {
		base, _, _ := archiveOf(filepath.Base(j.file))
		name := filepath.Base(j.file)[:len(strings.TrimSuffix(base, filepath.Ext(base)))]
		dest = freeName(dir, name, true)
		err = os.Rename(tmp, dest)
	}
	if err != nil {
		return "", err
	}
	note := "to " + filepath.Base(dest)
	if links > 0 {
		note += "; " + strconv.Itoa(links) + " links were left out"
	}
	if u.s.settings.Get().UnpackDelete {
		for _, p := range parts {
			p = filepath.Join(dir, filepath.Base(p)) // some come without their folder
			if _, err := os.Lstat(p); err != nil {
				continue
			}
			whole, part, err := u.s.torrentsOf(p)
			if err == nil && len(whole)+len(part) > 0 { // it is still seeding
				note += "; the archive stays, a torrent uses it"
				break
			}
			if err == nil {
				err = u.s.discard(j.lib, p, j.user, false)
			}
			if err != nil {
				log.Printf("unpack: the archive stays: %v", err)
				note += "; the archive stays: " + err.Error()
				break
			}
		}
	}
	return note, nil
}

// eachPackedList only reads what an archive says it holds.
func eachPackedList(file, password string, on func(packed)) ([]string, error) {
	if extOf(file) != "rar" {
		return eachPacked(file, password, func(p packed) error { on(p); return nil })
	}
	var opts []rardecode.Option // going through a .rar would unpack it
	if password != "" {
		opts = append(opts, rardecode.Password(password))
	}
	list, err := rardecode.List(file, opts...)
	for _, h := range list {
		size := h.UnPackedSize
		if h.UnKnownSize {
			size = -1
		}
		on(packed{name: h.Name, size: size, dir: h.IsDir})
	}
	return nil, err
}

// testArchive reads everything in an archive and throws it away.
func testArchive(file string, on func(int64)) error {
	buf := make([]byte, 1<<20)
	_, err := eachPacked(file, "", func(p packed) error {
		if p.dir || p.odd {
			return nil
		}
		in, err := p.open()
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.CopyBuffer(io.Discard, struct{ io.Reader }{io.TeeReader(in, writerFunc(func(b []byte) (int, error) { on(int64(len(b))); return len(b), nil }))}, buf)
		return err
	})
	if err != nil {
		return unpackErr(err)
	}
	return nil
}

// arrived is called when a download has its place: unpack it or check it, as the settings say.
func (s *Server) arrived(x Download) {
	lib, ok := s.libs.Lib(x.Library)
	if !ok {
		return
	}
	set, dir := s.settings.Get(), filepath.Join(lib.Path, filepath.FromSlash(x.Folder))
	base, _, isArchive := archiveOf(x.Name)
	if isArchive && set.Unpack && lib.Type != "roms" { // emulators take ROMs zipped
		s.downloads.mu.Lock()
		for _, o := range s.downloads.m { // the other parts are still coming
			if b, _, ok := archiveOf(o.Name); ok && b == base && o.State != "done" && o.Library == x.Library && o.Folder == x.Folder {
				s.downloads.mu.Unlock()
				return
			}
		}
		s.downloads.mu.Unlock()
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			if b, first, ok := archiveOf(e.Name()); ok && first && b == base && e.Type().IsRegular() {
				s.unpacker.add(lib, filepath.Join(dir, e.Name()), x.User, "", false)
			}
		}
		return
	}
	if set.CheckNew && extOf(x.Name) == "pkg" {
		s.checker.add(filepath.Join(dir, x.Name), x.Name)
	}
}

func (s *Server) unpackRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/unpack", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"jobs": s.unpacker.list()})
	}))
	mux.HandleFunc("POST /api/admin/unpack", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Paths    []string
			Password string
		}
		if !decodeJSONMax(w, r, &b, 1<<20) {
			return
		}
		n := 0
		for _, p := range b.Paths {
			lib, abs, rel, err := s.place(p)
			if err != nil || rel == "" {
				httpErr(w, 400, "no such file")
				return
			}
			_, first, ok := archiveOf(filepath.Base(abs))
			if !ok {
				httpErr(w, 400, filepath.Base(abs)+" is not a .zip, .rar or .7z")
				return
			}
			if !first {
				continue // the first part brings the others along
			}
			if st, err := os.Lstat(abs); err != nil || !st.Mode().IsRegular() {
				httpErr(w, 400, "no such file")
				return
			}
			s.unpacker.add(lib, abs, userOf(r), b.Password, true)
			n++
		}
		if n == 0 {
			httpErr(w, 400, "tick the first part of the archive")
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "n": n})
	}))
}
