package main

// Torrents, through the rtorrent that is already on the seedbox: what is coming in,
// adding to a library, start / stop, taking off the list. Files are never deleted here.

import (
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Torrents struct {
	s  *Server
	mu sync.Mutex

	endpoint string
	looked   time.Time
	list     []rtItem
	err      error
	listed   time.Time
}

func (t *Torrents) forget() {
	t.mu.Lock()
	t.endpoint, t.looked, t.listed = "", time.Time{}, time.Time{}
	t.mu.Unlock()
}

func (t *Torrents) rtLocked() (*RTorrent, error) {
	set := t.s.settings.Get().RTorrent
	if set == "off" {
		return nil, errors.New("torrents are switched off in the settings")
	}
	if set != "" {
		return &RTorrent{Endpoint: set}, nil
	}
	if e := envOr("DELOSPS_RTORRENT", ""); e != "" {
		return &RTorrent{Endpoint: e}, nil
	}
	if t.s.ownRT.wanted() {
		return t.s.ownRT.rt(), nil
	}
	if t.endpoint == "" && time.Since(t.looked) > 5*time.Minute {
		t.endpoint, t.looked = DetectRTorrent(), time.Now()
	}
	if t.endpoint == "" {
		return nil, errors.New("no rtorrent was found; see Admin → rtorrent")
	}
	return &RTorrent{Endpoint: t.endpoint}, nil
}

// List asks rtorrent at most every five seconds.
func (t *Torrents) List() ([]rtItem, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if time.Since(t.listed) < 5*time.Second {
		return t.list, t.err
	}
	rt, err := t.rtLocked()
	if err == nil {
		t.list, err = rt.List()
	}
	if err != nil {
		t.list = nil
	}
	t.err, t.listed = err, time.Now()
	return t.list, err
}

func (t *Torrents) do(f func(*RTorrent) error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	rt, err := t.rtLocked()
	if err == nil {
		err = f(rt)
	}
	t.listed = time.Time{}
	return err
}

// dataPath: rtorrent clears d.base_path while a torrent is closed, so fall back
// to d.directory (+ name for single files).
func (it rtItem) dataPath() string {
	if it.BasePath != "" || it.Dir == "" {
		return it.BasePath
	}
	if it.Multi {
		return it.Dir
	}
	return filepath.Join(it.Dir, it.Name)
}

func under(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// incomplete: the folders and files rtorrent is still filling.
func (t *Torrents) incomplete() []string {
	list, _ := t.List()
	var out []string
	for _, it := range list {
		if p := it.dataPath(); !it.Complete && p != "" {
			out = append(out, filepath.Clean(p))
		}
	}
	return out
}

var hashRe = regexp.MustCompile(`^[0-9A-Fa-f]{40}$`)

func (s *Server) downloaderOnly(h http.HandlerFunc) http.HandlerFunc {
	return s.sessionOnly(func(w http.ResponseWriter, r *http.Request) {
		if !s.users.IsDownloader(userOf(r)) {
			httpErr(w, 403, "you may not add downloads here, ask an admin")
			return
		}
		h(w, r)
	})
}

func (s *Server) torrentRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/torrents", s.downloaderOnly(func(w http.ResponseWriter, r *http.Request) {
		type row struct {
			Hash    string  `json:"hash"`
			Name    string  `json:"name"`
			Status  string  `json:"status"`
			Message string  `json:"message"`
			Library string  `json:"library"`
			Size    int64   `json:"size"`
			Done    int64   `json:"done"`
			Down    int64   `json:"down"`
			Up      int64   `json:"up"`
			Ratio   float64 `json:"ratio"`
		}
		out := []row{}
		list, err := s.torrents.List()
		for _, it := range list {
			lib := ""
			for _, l := range s.libs.List() {
				if p := it.dataPath(); p != "" && under(l.Path, p) {
					lib = l.ID
				}
			}
			if lib == "" || !s.users.Sees(userOf(r), lib) { // the seedbox's other torrents stay out of this
				continue
			}
			out = append(out, row{it.Hash, it.Name, it.Status(), it.Message, lib, it.Size, it.Done, it.DownRate, it.UpRate, it.Ratio})
		}
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		writeJSON(w, 200, map[string]any{"torrents": out, "error": msg})
	}))
	// {library, magnet} or {library, file: base64 of a .torrent}
	mux.HandleFunc("POST /api/torrents", s.downloaderOnly(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Library, Magnet, File string }
		if !decodeJSONMax(w, r, &b, 16<<20) {
			return
		}
		lib, ok := s.libs.Lib(b.Library)
		if !ok || !s.users.Sees(userOf(r), lib.ID) {
			httpErr(w, 400, "pick a library")
			return
		}
		if lib.Type == "homebrew" && !isAdmin(r) {
			httpErr(w, 403, "only an admin may add to a homebrew library")
			return
		}
		var src any
		switch b.Magnet = strings.TrimSpace(b.Magnet); {
		case strings.HasPrefix(b.Magnet, "magnet:?"):
			src = b.Magnet
		case b.File != "":
			raw, err := base64.StdEncoding.DecodeString(b.File)
			if err != nil || len(raw) == 0 || raw[0] != 'd' {
				httpErr(w, 400, "that is not a .torrent file")
				return
			}
			src = raw
		default:
			httpErr(w, 400, "paste a magnet link or choose a .torrent file")
			return
		}
		if err := s.torrents.do(func(rt *RTorrent) error { return rt.Add(src, lib.Path, "delos-ps") }); err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		log.Printf("audit: %s added a torrent to %s (from %s)", userOf(r), lib.Name, clientAddr(r))
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/admin/torrents/{hash}", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Action string }
		hash := r.PathValue("hash")
		if !decodeJSON(w, r, &b) {
			return
		}
		if !hashRe.MatchString(hash) {
			httpErr(w, 400, "bad torrent")
			return
		}
		err := s.torrents.do(func(rt *RTorrent) error {
			switch b.Action {
			case "start", "stop", "recheck":
				return rt.Do(hash, b.Action)
			case "remove": // off rtorrent's list; the files stay
				return rt.Erase(hash)
			}
			return errors.New("unknown action")
		})
		if err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
}
