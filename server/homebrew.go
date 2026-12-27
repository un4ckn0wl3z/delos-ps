package main

// What a homebrew library holds besides .pkg files:
//
//   - payloads: .elf / .bin files, sent to the console's ELF loader;
//   - app folders: a folder with eboot.elf or homebrew.js in it, as the homebrew
//     launcher (websrv) looks for under /data/homebrew. It is copied there whole.
//
// Both run on the console with high rights, so they are only looked for in libraries
// an admin marked as homebrew, and only admins may add torrents to those.

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	maxAppFiles    = 20000
	maxPayloadSize = 64 << 20
)

type appFile struct {
	path     string // with slashes, inside the folder
	size, at int64  // at: where it starts when all files are laid end to end
	mtime    int64
}

func isAppFolder(dir string) bool {
	for _, n := range []string{"homebrew.js", "eboot.elf"} {
		if st, err := os.Lstat(filepath.Join(dir, n)); err == nil && st.Mode().IsRegular() {
			return true
		}
	}
	return false
}

var folderRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._+()-]{0,63}$`)

// readApp lists a folder's files. Links are left out: they could point anywhere.
func readApp(dir string) (*Item, error) {
	name := filepath.Base(dir)
	if !folderRe.MatchString(name) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return nil, errors.New("the folder's name must be plain letters, digits, spaces and . _ - + ( )")
	}
	it := &Item{path: dir}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if len(rel) > 400 || strings.ContainsFunc(rel, func(r rune) bool { return r < 32 || r == 127 || r == '\\' || r == 0xfffd }) {
			return fmt.Errorf("a file name in it can't be used: %q", rel)
		}
		if len(it.files) >= maxAppFiles {
			return errors.New("too many files in it")
		}
		it.files = append(it.files, appFile{rel, st.Size(), it.Size, st.ModTime().Unix()})
		it.Size += st.Size()
		it.Modified = max(it.Modified, st.ModTime().Unix())
		if rel == "sce_sys/icon0.png" && st.Size() <= maxIconSize {
			it.iconFile, it.iconSize, it.HasIcon = p, st.Size(), true
		}
		if sparse(st) {
			it.Warning = "sparse"
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	it.Platform, it.Kind, it.Title, it.TitleID = "PS5", "app", name, name
	return it, nil
}

// readPayload checks that a file is something the ELF loader takes.
func readPayload(p string, st os.FileInfo) (*Item, error) {
	if st.Size() < 64 || st.Size() > maxPayloadSize {
		return nil, errors.New("not a payload: too small or over 64 MB")
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h, err := readAt(f, 0, 64)
	if err != nil {
		return nil, err
	}
	switch string(h[:4]) {
	case "\x7fELF":
		if h[4] != 2 || h[18] != 62 {
			return nil, errors.New("an ELF file, but not for the console's processor")
		}
	case "\x4f\x15\x3d\x1d", "\x54\x14\xf5\xee": // signed ELF, PS4 and PS5
	default:
		return nil, errors.New("not an ELF payload")
	}
	it := &Item{Size: st.Size(), Modified: st.ModTime().Unix(), path: p}
	it.Kind, it.Title = "payload", strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	return it, nil
}

// routeOK: how an item may go to a console.
func (it *Item) routeOK(route string) bool {
	switch it.Kind {
	case "payload":
		return route == "send"
	case "app", "rom":
		return route == "copy"
	}
	return route == "http" || route == "https" || route == "proxy" || route == "pc" // pc: to the Windows app, which passes it on
}

// serveApp answers for an app folder: /files lists it ("size mtime path" lines),
// /file?p=… sends one file, /files?done=1 says the console has everything.
func (s *Server) serveApp(w http.ResponseWriter, r *http.Request, tok string, l Link, it *Item) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.PathValue("name") {
	case "files":
		x := s.xfers.begin(tok, it, l, r.UserAgent(), "list")
		defer s.xfers.end(x)
		if r.URL.Query().Get("done") == "1" {
			s.xfers.finish(x)
			s.history.Finish(linkKey(tok))
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		for _, f := range it.files {
			fmt.Fprintf(w, "%d %d %s\n", f.size, f.mtime, f.path)
		}
	case "file":
		p := r.URL.Query().Get("p")
		for _, a := range it.files {
			if a.path != p {
				continue
			}
			f, err := os.OpenInRoot(it.path, filepath.FromSlash(path.Clean(p)))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer f.Close()
			x := s.xfers.begin(tok, it, l, r.UserAgent(), "file "+clip(p, 120))
			defer s.xfers.end(x)
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeContent(w, r, "", time.Unix(a.mtime, 0), &counted{f: f, on: func(off, n int64) {
				s.xfers.add(x, a.at+off, min(n, max(0, a.size-off)))
			}, off: func() bool { return s.xfers.stopped(x) }})
			return
		}
		http.NotFound(w, r)
	default:
		http.NotFound(w, r)
	}
}
