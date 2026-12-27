package main

// What a game is about, as TMDB is for films: story, year, genres, maker, score and
// pictures from IGDB (needs a free Twitch key), and box art from libretro-thumbnails
// (no key). Everything found is kept in <data>/meta, so the library goes on working
// when those sites don't. Packages keep their own name, icon and background.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

type Meta struct {
	IGDB    int      `json:"igdb,omitempty"`
	Name    string   `json:"name,omitempty"`
	Summary string   `json:"summary,omitempty"`
	Year    int      `json:"year,omitempty"`
	Genres  []string `json:"genres,omitempty"`
	Maker   string   `json:"maker,omitempty"`
	Score   int      `json:"score,omitempty"` // 0-100
	URL     string   `json:"url,omitempty"`
	Cover   string   `json:"cover,omitempty"` // file names in meta/img
	Art     string   `json:"art,omitempty"`
	Tried   int64    `json:"tried"`
	Asked   string   `json:"asked,omitempty"` // which sources were asked: "i", "l"
	Fixed   bool     `json:"fixed,omitempty"` // an admin chose it (or chose "none")
}

const (
	retryMeta  = 30 * 24 * time.Hour
	maxPicture = 8 << 20
)

type MetaStore struct {
	s    *Server
	dir  string
	file string
	http *http.Client

	igdbURL, tokenURL, imgURL, artURL string

	mu    sync.Mutex
	m     map[string]*Meta
	dirty bool
	left  int    // still to look up, for the admin page
	err   string // what went wrong last
	wake  chan struct{}

	reqMu   sync.Mutex // one IGDB request at a time, spaced out
	last    time.Time
	token   string
	tokenID string
	until   time.Time
}

func NewMetaStore(s *Server, dir string) *MetaStore {
	m := &MetaStore{s: s, dir: filepath.Join(dir, "meta"), http: &http.Client{Timeout: 30 * time.Second}, m: map[string]*Meta{}, wake: make(chan struct{}, 1),
		igdbURL:  envOr("DELOSPS_IGDB_URL", "https://api.igdb.com/v4"), // env: tests only
		tokenURL: envOr("DELOSPS_TWITCH_URL", "https://id.twitch.tv/oauth2/token"),
		imgURL:   envOr("DELOSPS_IGDB_IMG_URL", "https://images.igdb.com/igdb/image/upload"),
		artURL:   envOr("DELOSPS_ART_URL", "https://raw.githubusercontent.com/libretro-thumbnails")}
	m.file = filepath.Join(m.dir, "meta.json")
	_ = os.MkdirAll(filepath.Join(m.dir, "img"), 0o700)
	readJSONFile(m.file, &m.m)
	return m
}

// metaKey: what an item is looked up as. "" = not at all.
func metaKey(it *Item, homebrew bool) string {
	switch {
	case it.Kind == "rom":
		return "rom/" + it.system.ID + "/" + strings.ToLower(it.Title)
	case it.Kind == "game" && !homebrew && it.TitleID != "":
		return "ps/" + it.Platform + "/" + it.TitleID
	}
	return ""
}

func (m *MetaStore) Get(key string) (Meta, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	x := m.m[key]
	if key == "" || x == nil {
		return Meta{}, false
	}
	return *x, true
}

func (m *MetaStore) set(key string, x Meta) {
	m.mu.Lock()
	m.m[key], m.dirty = &x, true
	m.mu.Unlock()
}

func (m *MetaStore) flush() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dirty && writeJSONFile(m.file, m.m) == nil {
		m.dirty = false
	}
}

func (m *MetaStore) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *MetaStore) Status() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	found := 0
	for _, x := range m.m {
		if x.IGDB != 0 || x.Cover != "" {
			found++
		}
	}
	return map[string]any{"found": found, "left": m.left, "error": m.err}
}

func (m *MetaStore) setErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.err = ""
	if err != nil {
		m.err = err.Error()
	}
}

// sources: what is switched on, in the letters kept in Meta.Asked.
func (m *MetaStore) sources(it *Item) string {
	st, out := m.s.settings.Get(), ""
	if st.IGDBID != "" && st.IGDBSecret != "" {
		out += "i"
	}
	if st.RomArt && it.Kind == "rom" {
		out += "l"
	}
	return out
}

// Loop looks up what is new after each scan, in the background and gently.
func (m *MetaStore) Loop() {
	for range m.wake {
		type job struct {
			key string
			it  *Item
		}
		var jobs []job
		seen := map[string]bool{}
		brew := map[string]bool{}
		for _, l := range m.s.libs.List() {
			brew[l.ID] = l.Type == "homebrew"
		}
		items, _, _ := m.s.libs.Snapshot()
		for _, it := range items {
			key := metaKey(it, brew[it.Library])
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			want := m.sources(it)
			if x, ok := m.Get(key); want == "" || ok && (x.Fixed || x.IGDB != 0 || containsAll(x.Asked, want) && time.Since(time.Unix(x.Tried, 0)) < retryMeta) {
				continue
			}
			jobs = append(jobs, job{key, it})
		}
		fails := 0
		for i, j := range jobs {
			m.mu.Lock()
			m.left = len(jobs) - i
			m.mu.Unlock()
			if err := m.lookup(j.key, j.it); err != nil {
				m.setErr(err)
				log.Printf("metadata: %s: %v", j.it.Title, err)
				if fails++; fails >= 5 { // the site or the key is the problem: try after the next scan
					break
				}
				continue
			}
			fails = 0
			m.setErr(nil)
			if i%20 == 19 {
				m.flush()
			}
		}
		m.mu.Lock()
		m.left = 0
		m.mu.Unlock()
		m.flush()
		if len(jobs) > 0 {
			log.Printf("metadata: looked up %d games", len(jobs))
		}
	}
}

func containsAll(have, want string) bool {
	for _, r := range want {
		if !strings.ContainsRune(have, r) {
			return false
		}
	}
	return true
}

func (m *MetaStore) lookup(key string, it *Item) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	x, _ := m.Get(key)
	src := m.sources(it)
	if strings.Contains(src, "i") {
		// Arcade sets are named in short code ("mslug"), which finds the wrong games.
		if it.system == nil || it.system.ID != "arcade" && it.system.ID != "neogeo" {
			list, err := m.search(ctx, it.Title, platformsOf(it))
			if err != nil {
				return err
			}
			if g := bestMatch(it.Title, list); g != nil {
				if x, err = m.take(ctx, g, it); err != nil {
					return err
				}
			}
		}
	}
	if x.Cover == "" && strings.Contains(src, "l") {
		f, err := m.boxArt(ctx, it)
		if err != nil {
			return err
		}
		x.Cover = f
	}
	x.Tried, x.Asked = time.Now().Unix(), src
	m.set(key, x)
	return nil
}

func platformsOf(it *Item) []int {
	if it.system != nil {
		return it.system.IGDB
	}
	if it.Platform == "PS4" {
		return []int{48}
	}
	return []int{167, 48}
}

// ---------------------------------------------------------------- IGDB

type igdbGame struct {
	ID      int     `json:"id"`
	Name    string  `json:"name"`
	Summary string  `json:"summary"`
	URL     string  `json:"url"`
	Date    int64   `json:"first_release_date"`
	Score   float64 `json:"total_rating"`
	Cover   *struct {
		Image string `json:"image_id"`
	} `json:"cover"`
	Artworks []struct {
		Image string `json:"image_id"`
	} `json:"artworks"`
	Screenshots []struct {
		Image string `json:"image_id"`
	} `json:"screenshots"`
	Genres []struct {
		Name string `json:"name"`
	} `json:"genres"`
	Alt []struct {
		Name string `json:"name"`
	} `json:"alternative_names"`
	Companies []struct {
		Developer bool `json:"developer"`
		Company   struct {
			Name string `json:"name"`
		} `json:"company"`
	} `json:"involved_companies"`
}

const igdbFields = "fields name,summary,url,first_release_date,total_rating,cover.image_id,artworks.image_id,screenshots.image_id," +
	"genres.name,alternative_names.name,involved_companies.developer,involved_companies.company.name; "

func (m *MetaStore) auth(ctx context.Context) (id, token string, err error) {
	st := m.s.settings.Get()
	if st.IGDBID == "" || st.IGDBSecret == "" {
		return "", "", errors.New("add an IGDB key in the settings first")
	}
	if m.token != "" && m.tokenID == st.IGDBID+"\x00"+st.IGDBSecret && time.Now().Before(m.until) {
		return st.IGDBID, m.token, nil
	}
	form := url.Values{"client_id": {st.IGDBID}, "client_secret": {st.IGDBSecret}, "grant_type": {"client_credentials"}}
	req, _ := http.NewRequestWithContext(ctx, "POST", m.tokenURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := m.http.Do(req)
	if err != nil {
		return "", "", errors.New("Twitch can't be reached")
	}
	defer res.Body.Close()
	var t struct {
		Token   string `json:"access_token"`
		Expires int64  `json:"expires_in"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&t)
	if res.StatusCode != 200 || t.Token == "" {
		return "", "", fmt.Errorf("Twitch refused the IGDB key (HTTP %d): check the Client ID and secret", res.StatusCode)
	}
	m.token, m.tokenID, m.until = t.Token, st.IGDBID+"\x00"+st.IGDBSecret, time.Now().Add(time.Duration(t.Expires)*time.Second-time.Hour)
	return st.IGDBID, m.token, nil
}

func (m *MetaStore) query(ctx context.Context, q string) ([]igdbGame, error) {
	m.reqMu.Lock()
	defer m.reqMu.Unlock()
	for try := 0; ; try++ {
		id, tok, err := m.auth(ctx)
		if err != nil {
			return nil, err
		}
		if d := 300*time.Millisecond - time.Since(m.last); d > 0 { // IGDB allows four a second
			time.Sleep(d)
		}
		m.last = time.Now()
		req, _ := http.NewRequestWithContext(ctx, "POST", m.igdbURL+"/games", strings.NewReader(q))
		req.Header.Set("Client-ID", id)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Accept", "application/json")
		res, err := m.http.Do(req)
		if err != nil {
			return nil, errors.New("IGDB can't be reached")
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
		res.Body.Close()
		if res.StatusCode == 401 && try == 0 {
			m.token = ""
			continue
		}
		if res.StatusCode == 429 && try < 3 {
			time.Sleep(time.Duration(try+1) * time.Second)
			continue
		}
		if err != nil || res.StatusCode != 200 {
			return nil, fmt.Errorf("IGDB: HTTP %d", res.StatusCode)
		}
		var out []igdbGame
		if err := json.Unmarshal(b, &out); err != nil {
			return nil, errors.New("IGDB: an answer that makes no sense")
		}
		return out, nil
	}
}

func (m *MetaStore) search(ctx context.Context, title string, platforms []int) ([]igdbGame, error) {
	title = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune("\"\\;™®©", r) {
			return -1
		}
		return r
	}, clip(title, 120)))
	if title == "" {
		return nil, nil
	}
	q := `search "` + title + `"; ` + igdbFields
	if len(platforms) > 0 {
		var p []string
		for _, n := range platforms {
			p = append(p, strconv.Itoa(n))
		}
		q += "where platforms = (" + strings.Join(p, ",") + "); "
	}
	return m.query(ctx, q+"limit 20;")
}

// nameWords makes names comparable: letters and digits only, roman numerals as numbers.
func nameWords(s string) []string {
	f := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' && r != '’' })
	roman := map[string]string{"ii": "2", "iii": "3", "iv": "4", "v": "5", "vi": "6", "vii": "7", "viii": "8", "ix": "9"}
	var out []string
	for _, w := range f {
		w = strings.NewReplacer("'", "", "’", "").Replace(w)
		if n, ok := roman[w]; ok {
			w = n
		}
		if w != "" && w != "the" && w != "and" && w != "a" {
			out = append(out, w)
		}
	}
	return out
}

func nameScore(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	if strings.Join(a, "") == strings.Join(b, "") {
		return 1
	}
	number := func(w string) bool { _, err := strconv.Atoi(w); return err == nil }
	same := 0
	for _, w := range a {
		if slices.Contains(b, w) {
			same++
		} else if number(w) {
			return 0 // "Game 2" is not "Game 3", nor "Game"
		}
	}
	for _, w := range b {
		if number(w) && !slices.Contains(a, w) {
			return 0
		}
	}
	return 2 * float64(same) / float64(len(a)+len(b))
}

// bestMatch would rather find nothing than the wrong game.
func bestMatch(title string, list []igdbGame) *igdbGame {
	want := nameWords(title)
	var best *igdbGame
	top := 0.79
	for i := range list {
		names := []string{list[i].Name}
		for _, a := range list[i].Alt {
			names = append(names, a.Name)
		}
		for _, n := range names {
			if sc := nameScore(want, nameWords(n)); sc > top {
				best, top = &list[i], sc
			}
		}
	}
	return best
}

// take turns an IGDB game into what is kept, with its pictures.
func (m *MetaStore) take(ctx context.Context, g *igdbGame, it *Item) (Meta, error) {
	x := Meta{IGDB: g.ID, Name: clip(g.Name, 200), Summary: clip(g.Summary, 3000), Score: int(g.Score + .5)}
	if strings.HasPrefix(g.URL, "https://www.igdb.com/") {
		x.URL = clip(g.URL, 300)
	}
	if g.Date != 0 {
		x.Year = time.Unix(g.Date, 0).UTC().Year()
	}
	for _, v := range g.Genres {
		x.Genres = append(x.Genres, clip(v.Name, 60))
	}
	for _, c := range g.Companies {
		if c.Developer && x.Maker == "" {
			x.Maker = clip(c.Company.Name, 100)
		}
	}
	var err error
	if g.Cover != nil && !(it.Kind != "rom" && it.HasIcon) {
		if x.Cover, err = m.igdbPicture(ctx, "t_cover_big_2x", g.Cover.Image); err != nil {
			return x, err
		}
	}
	if !it.HasPic {
		art := ""
		if len(g.Artworks) > 0 {
			art = g.Artworks[0].Image
		} else if len(g.Screenshots) > 0 {
			art = g.Screenshots[0].Image
		}
		if art != "" {
			if x.Art, err = m.igdbPicture(ctx, "t_720p", art); err != nil {
				return x, err
			}
		}
	}
	return x, nil
}

var imageIDRe = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

func (m *MetaStore) igdbPicture(ctx context.Context, size, id string) (string, error) {
	if !imageIDRe.MatchString(id) {
		return "", nil
	}
	return m.picture(ctx, m.imgURL+"/"+size+"/"+id+".jpg")
}

// ---------------------------------------------------------------- pictures

func (m *MetaStore) download(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "delos-ps/"+version)
	res, err := m.http.Do(req)
	if err != nil {
		return nil, errors.New("the picture's site can't be reached")
	}
	defer res.Body.Close()
	if res.StatusCode == 404 {
		return nil, nil
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("picture: HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxPicture+1))
	if err != nil {
		return nil, errors.New("a picture was cut short")
	}
	if len(b) > maxPicture {
		return nil, nil
	}
	return b, nil
}

func pictureExt(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		return ".jpg"
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return ".png"
	}
	return ""
}

func (m *MetaStore) keep(u string, b []byte) (string, error) {
	ext := pictureExt(b)
	if ext == "" {
		return "", nil
	}
	name := hashKey(u)[:32] + ext
	p := filepath.Join(m.dir, "img", name)
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return "", err
	}
	return name, os.Rename(p+".tmp", p)
}

// picture fetches one and gives its file name, "" when there is none.
func (m *MetaStore) picture(ctx context.Context, u string) (string, error) {
	b, err := m.download(ctx, u)
	if err != nil || b == nil {
		return "", err
	}
	return m.keep(u, b)
}

// boxArt finds libretro's box by the file's own name, as RetroArch does.
func (m *MetaStore) boxArt(ctx context.Context, it *Item) (string, error) {
	name := strings.TrimSuffix(filepath.Base(it.File), filepath.Ext(it.File))
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune("&*/:`<>?\\|\"", r) {
			return '_'
		}
		return r
	}, name) + ".png"
	for range 3 { // entries that point to another one hold just its name
		u := m.artURL + "/" + it.system.Art + "/master/Named_Boxarts/" + url.PathEscape(name)
		b, err := m.download(ctx, u)
		if err != nil || b == nil {
			return "", err
		}
		if len(b) < 300 && bytes.HasSuffix(b, []byte(".png")) && pictureExt(b) == "" {
			name = filepath.Base(string(b))
			continue
		}
		return m.keep(u, b)
	}
	return "", nil
}

var metaFileRe = regexp.MustCompile(`^[0-9a-f]{32}\.(jpg|png)$`)

func (m *MetaStore) serve(w http.ResponseWriter, r *http.Request, name string) {
	if !metaFileRe.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(filepath.Join(m.dir, "img", name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	ctype := "image/png"
	if strings.HasSuffix(name, ".jpg") {
		ctype = "image/jpeg"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// ---------------------------------------------------------------- API

func (s *Server) metaOf(it *Item) (string, Meta) {
	lib, _ := s.libs.Lib(it.Library)
	key := metaKey(it, lib.Type == "homebrew")
	x, _ := s.meta.Get(key)
	return key, x
}

func (s *Server) metaRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/meta/{id}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		it := s.item(userOf(r), r.PathValue("id"))
		if it == nil {
			httpErr(w, 404, "no such game")
			return
		}
		key, x := s.metaOf(it)
		writeJSON(w, 200, map[string]any{"can": key != "", "name": x.Name, "summary": x.Summary, "year": x.Year, "genres": x.Genres,
			"maker": x.Maker, "score": x.Score, "url": x.URL, "igdb": x.IGDB, "fixed": x.Fixed})
	}))
	mux.HandleFunc("GET /api/admin/meta", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, s.meta.Status())
	}))
	// ?id=<item>&q=<words>: what IGDB has, to choose from by hand
	mux.HandleFunc("GET /api/admin/meta/search", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		it := s.item(userOf(r), r.URL.Query().Get("id"))
		if it == nil {
			httpErr(w, 404, "no such game")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		list, err := s.meta.search(ctx, r.URL.Query().Get("q"), nil)
		if err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		out := []map[string]any{}
		for _, g := range list {
			y := 0
			if g.Date != 0 {
				y = time.Unix(g.Date, 0).UTC().Year()
			}
			out = append(out, map[string]any{"igdb": g.ID, "name": g.Name, "year": y})
		}
		writeJSON(w, 200, map[string]any{"games": out})
	}))
	// {igdb: n} = this one, {igdb: 0} = none of them, {auto: true} = look again by itself
	mux.HandleFunc("POST /api/admin/meta/{id}", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			IGDB int  `json:"igdb"`
			Auto bool `json:"auto"`
		}
		if !decodeJSON(w, r, &b) {
			return
		}
		it := s.item(userOf(r), r.PathValue("id"))
		if it == nil {
			httpErr(w, 404, "no such game")
			return
		}
		key, _ := s.metaOf(it)
		if key == "" {
			httpErr(w, 400, "only games have this")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		x := Meta{Tried: time.Now().Unix(), Fixed: true}
		switch {
		case b.Auto:
			s.meta.set(key, Meta{})
			if err := s.meta.lookup(key, it); err != nil {
				httpErr(w, 502, err.Error())
				return
			}
			s.meta.flush()
			writeJSON(w, 200, map[string]bool{"ok": true})
			return
		case b.IGDB > 0:
			list, err := s.meta.query(ctx, igdbFields+"where id = "+strconv.Itoa(b.IGDB)+"; limit 1;")
			if err == nil && len(list) == 0 {
				err = errors.New("IGDB has no such game")
			}
			if err == nil {
				x, err = s.meta.take(ctx, &list[0], it)
			}
			if err != nil {
				httpErr(w, 502, err.Error())
				return
			}
			x.Tried, x.Fixed = time.Now().Unix(), true
		}
		s.meta.set(key, x)
		s.meta.flush()
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
}
