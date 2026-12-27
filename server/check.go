package main

// Checks files for damage, as far as they carry something to check against:
//   - in a torrent: rtorrent compares every piece;
//   - PS4 packages: sha256 of the game's image and of the entries, from the header;
//   - PS5 packages: sha3-256 of the container and its header. The game's data itself has
//     no plain checksum, so for these a good result is only "the headers are right";
//   - archives: the checksum of every file in them.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha3"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Checked struct {
	State string `json:"state"` // ok | bad | unsure
	Note  string `json:"note"`
	T     int64  `json:"t"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

type Checker struct {
	s     *Server
	file  string
	mu    sync.Mutex
	m     map[string]Checked // by path
	queue []checkJob
	now   *checkJob
	stop  context.CancelFunc
	wake  chan struct{}
}

type checkJob struct {
	path, name  string
	done, total int64
}

func NewChecker(s *Server, dir string) *Checker {
	c := &Checker{s: s, file: filepath.Join(dir, "checks.json"), m: map[string]Checked{}, wake: make(chan struct{}, 1)}
	readJSONFile(c.file, &c.m)
	return c
}

// result: what the last check found, if the file is still the same.
func (c *Checker) result(p string) (Checked, bool) {
	c.mu.Lock()
	x, ok := c.m[p]
	c.mu.Unlock()
	if !ok {
		return x, false
	}
	st, err := os.Stat(p)
	return x, err == nil && x.Size == st.Size() && x.MTime == st.ModTime().Unix()
}

func (c *Checker) add(p, name string) {
	c.mu.Lock()
	for _, j := range c.queue {
		if j.path == p {
			c.mu.Unlock()
			return
		}
	}
	if c.now == nil || c.now.path != p {
		c.queue = append(c.queue, checkJob{path: p, name: name})
	}
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Checker) using(abs string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now != nil && under(abs, c.now.path)
}

func (c *Checker) step(n int64) {
	c.mu.Lock()
	if c.now != nil {
		c.now.done += n
	}
	c.mu.Unlock()
}

func (c *Checker) Loop() {
	for range c.wake {
		for {
			c.mu.Lock()
			if len(c.queue) == 0 {
				c.mu.Unlock()
				break
			}
			j := c.queue[0]
			c.queue = c.queue[1:]
			ctx, stop := context.WithCancel(context.Background())
			c.now, c.stop = &j, stop
			c.mu.Unlock()
			var res Checked
			st, err := os.Stat(j.path)
			if err == nil {
				res, err = c.check(ctx, j.path, st)
			}
			cancelled := ctx.Err() != nil
			stop()
			c.mu.Lock()
			c.now, c.stop = nil, nil
			if err == nil && !cancelled {
				res.T, res.Size, res.MTime = time.Now().Unix(), st.Size(), st.ModTime().Unix()
				c.m[j.path] = res
				for p := range c.m {
					if _, err := os.Lstat(p); err != nil {
						delete(c.m, p)
					}
				}
				if err := writeJSONFile(c.file, c.m); err != nil {
					log.Printf("check: %v", err)
				}
			}
			c.mu.Unlock()
			if cancelled {
				continue
			}
			if err != nil {
				log.Printf("check: %s: %v", j.path, err)
				continue
			}
			log.Printf("check: %s: %s, %s", j.path, res.State, res.Note)
			if res.State == "bad" {
				c.s.notifier.Problem("“" + j.name + "” is damaged: " + res.Note)
			}
		}
	}
}

func (c *Checker) total(n int64) {
	c.mu.Lock()
	if c.now != nil {
		c.now.total, c.now.done = n, 0
	}
	c.mu.Unlock()
}

func (c *Checker) check(ctx context.Context, p string, st os.FileInfo) (Checked, error) {
	if whole, part, err := c.s.torrentsOf(p); err == nil && len(whole)+len(part) > 0 {
		for _, t := range whole {
			return c.checkTorrent(ctx, t.hash)
		}
		return c.checkTorrent(ctx, part[0].Hash)
	}
	if _, first, ok := archiveOf(filepath.Base(p)); ok && first {
		c.total(0)
		if err := testArchive(p, c.step); err != nil {
			return Checked{State: "bad", Note: err.Error()}, nil
		}
		return Checked{State: "ok", Note: "the checksum of every file in it is right"}, nil
	}
	if extOf(p) != "pkg" {
		return Checked{State: "unsure", Note: "this kind of file has no checksum to compare with"}, nil
	}
	f, err := os.Open(p)
	if err != nil {
		return Checked{}, err
	}
	defer f.Close()
	return checkPkg(ctx, f, st.Size(), c.total, c.step)
}

func isZero(b []byte) bool { return len(bytes.Trim(b, "\x00")) == 0 }

func checkPkg(ctx context.Context, f io.ReaderAt, size int64, total, step func(int64)) (Checked, error) {
	info, err := parsePkg(f, size)
	if err != nil {
		return Checked{State: "bad", Note: err.Error()}, nil
	}
	if info.wantSize > size {
		return Checked{State: "bad", Note: "it is cut short"}, nil
	}
	var base int64
	mk := func() hash.Hash { return sha256.New() }
	if info.Platform == "PS5" {
		h, err := readAt(f, 0x58, 8)
		if err != nil {
			return Checked{}, err
		}
		base = int64(binary.LittleEndian.Uint64(h))
		mk = func() hash.Hash { return sha3.New256() }
	}
	h, err := readAt(f, base, 0x1000)
	if err != nil {
		return Checked{State: "bad", Note: "its header is cut short"}, nil
	}
	be64 := func(o int) int64 { return int64(binary.BigEndian.Uint64(h[o:])) }
	sum := func(off, n int64) ([]byte, error) {
		x := mk()
		buf := make([]byte, 1<<20)
		r := io.NewSectionReader(f, off, n)
		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			k, err := r.Read(buf)
			x.Write(buf[:k])
			step(int64(k))
			if err == io.EOF {
				return x.Sum(nil), nil
			}
			if err != nil {
				return nil, err
			}
		}
	}
	bodyOff, bodyN := be64(0x20), be64(0x28)
	imgOff, imgN := be64(0x410), be64(0x418)
	inside := func(off, n int64) bool { return off >= 0 && n > 0 && off < size && n <= size-off }
	image := info.Platform == "PS4" && imgN > 0 && !isZero(h[0x440:0x460])
	if image && !inside(imgOff, imgN) {
		return Checked{State: "bad", Note: "it is cut short"}, nil
	}
	all := int64(0)
	body := !isZero(h[0x160:0x180]) && inside(base+bodyOff, bodyN)
	if body {
		all += bodyN
	}
	if image {
		all += imgN
	}
	total(all)
	headWrong := false
	if body {
		got, err := sum(base+bodyOff, bodyN)
		if err != nil {
			return Checked{}, err
		}
		headWrong = !bytes.Equal(got, h[0x160:0x180])
	}
	if info.Platform == "PS5" {
		seal := !isZero(h[0xFE0:0x1000])
		if seal {
			x := mk()
			x.Write(h[:0xFE0])
			headWrong = headWrong || !bytes.Equal(x.Sum(nil), h[0xFE0:0x1000])
		}
		switch {
		case !seal && !body:
			return Checked{State: "unsure", Note: "it carries no checksum"}, nil
		case headWrong: // some tools change packages without sealing them again
			return Checked{State: "unsure", Note: "its header doesn't match its checksum: damaged, or changed after it was made"}, nil
		}
		return Checked{State: "unsure", Note: "its headers are right; a PS5 package has no checksum of the game itself that can be read here"}, nil
	}
	if !image {
		if headWrong {
			return Checked{State: "bad", Note: "its header doesn't match its checksum"}, nil
		}
		return Checked{State: "unsure", Note: "it carries no checksum of its contents"}, nil
	}
	got, err := sum(imgOff, imgN)
	if err != nil {
		return Checked{}, err
	}
	if !bytes.Equal(got, h[0x440:0x460]) {
		return Checked{State: "bad", Note: "the game's data doesn't match its checksum"}, nil
	}
	if headWrong {
		return Checked{State: "unsure", Note: "the game's data is right, its header was changed after it was made"}, nil
	}
	return Checked{State: "ok", Note: "the game's data matches its checksum"}, nil
}

// checkTorrent has rtorrent read the files again and waits for its verdict.
func (c *Checker) checkTorrent(ctx context.Context, hash string) (Checked, error) {
	find := func() (rtItem, error) {
		list, err := c.s.torrents.List()
		if err != nil {
			return rtItem{}, err
		}
		for _, t := range list {
			if t.Hash == hash {
				return t, nil
			}
		}
		return rtItem{}, errors.New("its torrent is gone")
	}
	t, err := find()
	if err != nil {
		return Checked{}, err
	}
	if !t.Complete {
		return Checked{State: "unsure", Note: "its torrent is still downloading"}, nil
	}
	started := t.Started
	if err := c.s.torrents.do(func(rt *RTorrent) error { return rt.Do(hash, "recheck") }); err != nil {
		return Checked{}, err
	}
	for i := 0; ; i++ {
		select {
		case <-ctx.Done():
			return Checked{}, ctx.Err()
		case <-time.After(5 * time.Second):
		}
		if t, err = find(); err != nil {
			return Checked{}, err
		}
		if !t.Hashing && i > 0 {
			break
		}
	}
	if started {
		_ = c.s.torrents.do(func(rt *RTorrent) error { return rt.Do(hash, "start") })
	}
	if !t.Complete {
		return Checked{State: "bad", Note: "some pieces don't match its torrent; rtorrent downloads them again when the torrent is started"}, nil
	}
	return Checked{State: "ok", Note: "every piece matches its torrent"}, nil
}

func (s *Server) checkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/check", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		c := s.checker
		c.mu.Lock()
		out := map[string]any{"waiting": len(c.queue)}
		if c.now != nil {
			out["now"] = map[string]any{"name": c.now.name, "done": c.now.done, "total": c.now.total}
		}
		c.mu.Unlock()
		if id := r.URL.Query().Get("id"); id != "" {
			if it := s.libs.Get(id); it != nil {
				if x, ok := c.result(it.onDisk()[0]); ok {
					out["result"] = x
				}
			}
		}
		writeJSON(w, 200, out)
	}))
	// {ids: […]} checks library items, {cancel: true} stops and empties the queue.
	mux.HandleFunc("POST /api/admin/check", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			IDs    []string
			Cancel bool
		}
		if !decodeJSONMax(w, r, &b, 1<<20) {
			return
		}
		if b.Cancel {
			s.checker.mu.Lock()
			s.checker.queue = nil
			if s.checker.stop != nil {
				s.checker.stop()
			}
			s.checker.mu.Unlock()
		}
		n := 0
		for _, id := range b.IDs {
			it := s.libs.Get(id)
			if it == nil || it.Kind == "app" {
				continue
			}
			for _, p := range it.onDisk() {
				s.checker.add(p, it.Title)
				n++
				break
			}
		}
		if n == 0 && !b.Cancel {
			httpErr(w, 400, "nothing there to check")
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "n": n})
	}))
}
