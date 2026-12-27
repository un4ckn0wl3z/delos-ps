package main

// Downloads over http and https, straight into a library: links pasted on the web page or
// sent by the browser extension and the userscript. Files arrive as <name>.<id>.part next
// to where they belong, go on where they stopped after a break or a restart, and get their
// own name when complete. A .torrent met on the way is handed to rtorrent.

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	downloadsAtOnce = 3
	downloadsKept   = 200 // finished ones on the list
	downloadsWait   = 2000
	stallAfter      = time.Minute
	maxTorrentFile  = 16 << 20
)

type siteCookie struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Domain   string `json:"domain"`
	Path     string `json:"path"`
	Secure   bool   `json:"secure"`
	HostOnly bool   `json:"hostOnly"`
}

type Download struct {
	ID      string       `json:"id"`
	User    string       `json:"user"`
	Library string       `json:"library"`
	Folder  string       `json:"folder"` // inside the library, with slashes
	Name    string       `json:"name"`   // as asked for, or found out from the site
	URL     string       `json:"url"`
	Page    string       `json:"page,omitempty"` // Referer
	Agent   string       `json:"agent,omitempty"`
	Cookies []siteCookie `json:"cookies,omitempty"` // dropped when it ends
	Size    int64        `json:"size"`              // 0 = the site doesn't say
	State   string       `json:"state"`             // queued running paused done failed
	Note    string       `json:"note,omitempty"`
	Tag     string       `json:"tag,omitempty"` // ETag or Last-Modified, so a resume can't mix two files
	Added   int64        `json:"added"`
	Ended   int64        `json:"ended,omitempty"`

	done, speed int64
	busy        bool // a goroutine has it
	gone        bool // removed while busy
	stop        context.CancelFunc
}

type Downloads struct {
	s    *Server
	file string

	mu sync.Mutex
	m  map[string]*Download
}

func NewDownloads(s *Server, dir string) *Downloads {
	d := &Downloads{s: s, file: filepath.Join(dir, "downloads.json"), m: map[string]*Download{}}
	readJSONFile(d.file, &d.m)
	for _, x := range d.m {
		if x.State == "running" {
			x.State = "queued"
		}
		if x.State == "done" {
			x.done = x.Size
		} else if p, err := d.part(x); err == nil {
			if st, err := os.Stat(p); err == nil {
				x.done = st.Size()
			}
		}
	}
	return d
}

func (d *Downloads) saveLocked() {
	var ended []*Download
	for _, x := range d.m {
		if x.State == "done" {
			ended = append(ended, x)
		}
	}
	if len(ended) > downloadsKept {
		sort.Slice(ended, func(i, j int) bool { return ended[i].Ended > ended[j].Ended })
		for _, x := range ended[downloadsKept:] {
			delete(d.m, x.ID)
		}
	}
	if err := writeJSONFile(d.file, d.m); err != nil {
		log.Printf("downloads: %v", err)
	}
}

func (d *Downloads) flush() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.saveLocked()
}

// open: how many are running, so an update can wait for them.
func (d *Downloads) open() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, x := range d.m {
		if x.busy {
			n++
		}
	}
	return n
}

// ---- names ------------------------------------------------------------------

var winNames = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)`)

// cleanName makes one safe file or folder name out of whatever a site sent; "" when nothing is left.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r < 32 || r == 127 || r == utf8.RuneError:
			return -1
		case strings.ContainsRune(`<>:"/\|?*`, r):
			return '_'
		}
		return r
	}, s)
	s = strings.Trim(strings.Join(strings.Fields(s), " "), ". ")
	if winNames.MatchString(s) {
		s = "_" + s
	}
	if len(s) > 180 { // the file system's limit is 255 bytes, and the .part needs room
		ext := filepath.Ext(s)
		if len(ext) > 12 {
			ext = ""
		}
		stem := s[:180-len(ext)]
		for !utf8.ValidString(stem) {
			stem = stem[:len(stem)-1]
		}
		s = strings.TrimRight(stem, ". ") + ext
	}
	return s
}

func cleanFolder(s string) (string, error) {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
		if p = strings.TrimSpace(p); p == ".." {
			return "", errors.New("the folder must be inside the library")
		}
		if p = cleanName(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) > 8 {
		return "", errors.New("too many folders inside each other")
	}
	return strings.Join(out, "/"), nil
}

var dispositionRe = regexp.MustCompile(`(?i)filename\s*=\s*"?([^";]+)`)

// siteName is what the site calls the file: its header, else the end of the address.
func siteName(h http.Header, u *url.URL) string {
	cd := h.Get("Content-Disposition")
	if _, p, err := mime.ParseMediaType(cd); err == nil && cleanName(path.Base(p["filename"])) != "" {
		return cleanName(path.Base(p["filename"]))
	}
	if m := dispositionRe.FindStringSubmatch(cd); m != nil {
		if n := cleanName(path.Base(m[1])); n != "" {
			return n
		}
	}
	return urlName(u)
}

func urlName(u *url.URL) string {
	if b := path.Base(u.Path); b != "/" && b != "." {
		return cleanName(b)
	}
	return ""
}

func (d *Downloads) dir(x *Download) (string, error) {
	lib, ok := d.s.libs.Lib(x.Library)
	if !ok {
		return "", errors.New("its library is gone")
	}
	return filepath.Join(lib.Path, filepath.FromSlash(x.Folder)), nil
}

func (d *Downloads) part(x *Download) (string, error) {
	dir, err := d.dir(x)
	if err == nil && x.Name == "" {
		err = errors.New("no name yet")
	}
	return filepath.Join(dir, x.Name+"."+x.ID+".part"), err
}

// ---- the queue --------------------------------------------------------------

func (d *Downloads) pump() {
	d.mu.Lock()
	defer d.mu.Unlock()
	var wait []*Download
	n := 0
	for _, x := range d.m {
		if x.busy {
			n++
		} else if x.State == "queued" {
			wait = append(wait, x)
		}
	}
	sort.Slice(wait, func(i, j int) bool {
		if wait[i].Added != wait[j].Added {
			return wait[i].Added < wait[j].Added
		}
		return wait[i].ID < wait[j].ID
	})
	for _, x := range wait {
		if n >= downloadsAtOnce {
			break
		}
		n++
		ctx, stop := context.WithCancel(context.Background())
		x.State, x.Note, x.busy, x.stop = "running", "", true, stop
		go d.run(ctx, x)
	}
	d.saveLocked()
}

// fatal errors are not tried again by themselves.
type fatal struct{ error }

func (d *Downloads) run(ctx context.Context, x *Download) {
	var err error
	for try := 0; ; try++ {
		before := d.doneOf(x)
		err = d.fetch(ctx, x)
		if d.doneOf(x) > before+1<<20 {
			try = 0 // it is getting somewhere
		}
		if err == nil || ctx.Err() != nil || errors.As(err, &fatal{}) || try >= 5 {
			break
		}
		wait := time.Duration(3<<(2*min(try, 3))) * time.Second // 3, 12, 48, 192 s
		d.note(x, "trying again soon: "+err.Error())
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	x.stop()
	d.mu.Lock()
	x.busy, x.speed = false, 0
	switch {
	case x.gone:
		d.dropPart(x)
	case err == nil:
		x.State, x.Ended, x.Cookies = "done", time.Now().Unix(), nil
		log.Printf("download: %s is in (%s)", x.Name, x.User)
	case x.State == "running": // not paused
		x.State, x.Note, x.Ended = "failed", err.Error(), time.Now().Unix()
		log.Printf("download: %s from %s failed: %v", x.Name, hostOnly(x.URL), err)
	}
	gone, end := x.gone, *x
	d.saveLocked()
	d.mu.Unlock()
	if err == nil {
		go d.s.scan()
		if !gone {
			d.s.notifier.Done("“" + end.Name + "” is downloaded.")
			go d.s.arrived(end)
		}
	} else if end.State == "failed" {
		name := end.Name
		if name == "" {
			name = "A file from " + hostOnly(end.URL)
		}
		d.s.notifier.Problem("“" + name + "” could not be downloaded: " + end.Note)
	}
	d.pump()
}

func (d *Downloads) dropPart(x *Download) {
	if p, err := d.part(x); err == nil && x.State != "done" {
		os.Remove(p)
	}
}

func (d *Downloads) doneOf(x *Download) int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return x.done
}

func (d *Downloads) note(x *Download, n string) {
	d.mu.Lock()
	x.Note, x.speed = n, 0
	d.mu.Unlock()
}

func hostOnly(u string) string {
	if p, err := url.Parse(u); err == nil {
		return p.Hostname()
	}
	return ""
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// onlyInternet keeps a link from reaching the seedbox itself or the network behind it.
func onlyInternet(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	ip := ap.Addr().Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || cgnat.Contains(ip) {
		return fatal{errors.New("that address is not on the internet")}
	}
	return nil
}

func siteTransport() *http.Transport {
	dial := &net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second}
	if envOr("DELOSPS_DOWNLOAD_LAN", "") != "1" {
		dial.Control = onlyInternet
	}
	return &http.Transport{DialContext: dial.DialContext, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 20 * time.Second,
		ResponseHeaderTimeout: time.Minute, IdleConnTimeout: time.Minute}
}

func jarOf(cookies []siteCookie) http.CookieJar {
	jar, _ := cookiejar.New(nil)
	for _, c := range cookies {
		host := strings.TrimPrefix(c.Domain, ".")
		h := &http.Cookie{Name: c.Name, Value: c.Value, Path: c.Path, Secure: c.Secure}
		if !c.HostOnly {
			h.Domain = host
		}
		if host != "" {
			jar.SetCookies(&url.URL{Scheme: "https", Host: host, Path: "/"}, []*http.Cookie{h})
		}
	}
	return jar
}

// fetch makes one request and takes what it gives.
func (d *Downloads) fetch(ctx context.Context, x *Download) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	d.mu.Lock()
	c := *x
	d.mu.Unlock()
	dir, err := d.dir(&c)
	if err != nil {
		return fatal{err}
	}
	var have int64
	if p, err := d.part(&c); err == nil {
		if st, err := os.Stat(p); err == nil {
			have = st.Size()
		}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.URL, nil)
	if err != nil {
		return fatal{errors.New("bad link")}
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity") // sizes and resuming only work on the file as it is
	if c.Agent != "" {
		req.Header.Set("User-Agent", c.Agent)
	}
	if c.Page != "" {
		req.Header.Set("Referer", c.Page)
	}
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
		if c.Tag != "" {
			req.Header.Set("If-Range", c.Tag)
		}
	}
	tr := siteTransport()
	defer tr.CloseIdleConnections()
	resp, err := (&http.Client{Transport: tr, Jar: jarOf(c.Cookies)}).Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // without the address: it can hold a key
		}
		return err
	}
	defer resp.Body.Close()

	total := resp.ContentLength
	switch code := resp.StatusCode; {
	case code == 200:
		have = 0
	case code == 206 && have > 0:
		var from, to, all int64
		if n, _ := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &from, &to, &all); n < 3 || from != have || c.Size > 0 && all != c.Size {
			return d.startOver(&c, x, "the file on the site has changed")
		}
		total = all
	case code == 416 && have > 0:
		if have != c.Size {
			return d.startOver(&c, x, "the file on the site has changed")
		}
		return d.finish(x)
	case code == 408 || code == 429 || code >= 500:
		return fmt.Errorf("the site answered %s", resp.Status)
	case code == 401 || code == 403:
		return fatal{fmt.Errorf("the site refused (%d): it may need a sign-in, or the link has expired", code)}
	default:
		return fatal{fmt.Errorf("the site answered %s", resp.Status)}
	}
	ctype, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if ctype == "text/html" && !strings.Contains(strings.ToLower(resp.Header.Get("Content-Disposition")), "attachment") {
		return fatal{errors.New("that is a web page, not a file: it may need a sign-in, or the link has expired")}
	}
	if c.Name == "" {
		if c.Name = siteName(resp.Header, resp.Request.URL); c.Name == "" {
			c.Name = "download"
		}
	}
	if ctype == "application/x-bittorrent" || extOf(c.Name) == "torrent" {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, maxTorrentFile))
		if err != nil {
			return err
		}
		if len(raw) == 0 || raw[0] != 'd' {
			return fatal{errors.New("that is not a .torrent file")}
		}
		if err := d.s.addTorrent(raw, dir); err != nil {
			return fatal{err}
		}
		d.mu.Lock()
		x.Name, x.Size, x.done, x.Note = c.Name, int64(len(raw)), int64(len(raw)), "handed to rtorrent"
		d.mu.Unlock()
		return nil
	}
	if have == 0 {
		c.Size = max(total, 0)
		c.Tag = resp.Header.Get("ETag")
		if c.Tag == "" || strings.HasPrefix(c.Tag, "W/") {
			c.Tag = resp.Header.Get("Last-Modified")
		}
		if st, err := os.Stat(filepath.Join(dir, c.Name)); err == nil && c.Size > 0 && st.Size() == c.Size {
			d.mu.Lock()
			x.Name, x.Size, x.done, x.Note = c.Name, c.Size, c.Size, "was there already"
			d.mu.Unlock()
			return nil
		}
	}
	d.mu.Lock()
	x.Name, x.Size, x.Tag, x.done, x.Note = c.Name, c.Size, c.Tag, have, ""
	d.saveLocked()
	d.mu.Unlock()

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fatal{err}
	}
	if _, free, ok := diskUsage(dir); ok && c.Size > 0 && uint64(c.Size-have) > free {
		return fatal{errors.New("the disk is too full for it")}
	}
	p, _ := d.part(&c)
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if have == 0 {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(p, flags, 0o644)
	if err != nil {
		return fatal{err}
	}
	defer f.Close()

	stall := time.AfterFunc(stallAfter, func() { cancel(errors.New("nothing came for a minute")) })
	defer stall.Stop()
	buf := make([]byte, 256<<10)
	mark, got := time.Now(), int64(0)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			stall.Reset(stallAfter)
			if _, err := f.Write(buf[:n]); err != nil {
				return fatal{fmt.Errorf("can't write the file: %w", err)}
			}
			got += int64(n)
			d.mu.Lock()
			x.done += int64(n)
			if t := time.Since(mark); t >= time.Second {
				x.speed, mark, got = int64(float64(got)/t.Seconds()), time.Now(), 0
			}
			d.mu.Unlock()
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if cause := context.Cause(ctx); cause != nil {
				return cause
			}
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		return fatal{err}
	}
	return d.finish(x)
}

func (d *Downloads) startOver(c, x *Download, why string) error {
	if p, err := d.part(c); err == nil {
		os.Remove(p)
	}
	d.mu.Lock()
	x.done, x.Size, x.Tag = 0, 0, ""
	d.mu.Unlock()
	return errors.New(why)
}

// finish gives a complete file its name, without ever replacing one that is there.
func (d *Downloads) finish(x *Download) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, err := d.part(x)
	if err != nil {
		return fatal{err}
	}
	st, err := os.Stat(p)
	if err != nil {
		return err
	}
	if x.Size > 0 && st.Size() != x.Size {
		return errors.New("the connection ended early")
	}
	name, ext := x.Name, filepath.Ext(x.Name)
	for i := 2; ; i++ {
		if _, err := os.Lstat(filepath.Join(filepath.Dir(p), name)); os.IsNotExist(err) {
			break
		} else if err != nil || i > 999 {
			return fatal{errors.New("a file of that name is there already")}
		}
		name = strings.TrimSuffix(x.Name, ext) + " (" + strconv.Itoa(i) + ")" + ext
	}
	if err := os.Rename(p, filepath.Join(filepath.Dir(p), name)); err != nil {
		return fatal{err}
	}
	x.Name, x.Size, x.done = name, st.Size(), st.Size()
	return nil
}

// ---- adding -----------------------------------------------------------------

func (s *Server) addTorrent(src any, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return s.torrents.do(func(rt *RTorrent) error { return rt.Add(src, dir, "delos-ps") })
}

// guessLibrary goes by the file's name, for browsers set to "automatic".
func (s *Server) guessLibrary(user, name string) (Library, string, error) {
	typ, folder, ext := "?", "", extOf(name)
	sys := systemByExt[ext]
	switch {
	case ext == "pkg":
		typ = ""
	case ext == "elf":
		typ = "homebrew"
	case sys != nil:
		typ, folder = "roms", sys.ID
	}
	for _, l := range s.libs.List() {
		if l.Type != typ || !s.users.Sees(user, l.ID) {
			continue
		}
		if sys != nil { // a folder may be there under another of the system's names
			dirs, _ := os.ReadDir(l.Path)
			for _, e := range dirs {
				if e.IsDir() && systemByName[plainName(e.Name())] == sys {
					folder = e.Name()
				}
			}
		}
		return l, folder, nil
	}
	return Library{}, "", errors.New("can't tell which library this belongs in, choose one")
}

type downloadAsk struct {
	Library string       `json:"library"` // "" = by the file's name
	Folder  string       `json:"folder"`
	URL     string       `json:"url"`  // http, https or magnet
	File    string       `json:"file"` // or a .torrent, base64
	Name    string       `json:"name"`
	Page    string       `json:"page"`
	Agent   string       `json:"agent"`
	Cookies []siteCookie `json:"cookies"`
}

func headerOK(s string, n int) bool {
	return len(s) <= n && !strings.ContainsFunc(s, func(r rune) bool { return r < 32 || r == 127 })
}

func (s *Server) handleDownloadAdd(w http.ResponseWriter, r *http.Request) {
	var b downloadAsk
	if !decodeJSONMax(w, r, &b, maxTorrentFile*4/3+1<<20) {
		return
	}
	user := userOf(r)
	b.URL, b.Name = strings.TrimSpace(b.URL), cleanName(b.Name)
	magnet := strings.HasPrefix(strings.ToLower(b.URL), "magnet:?")
	var u *url.URL
	if !magnet && b.File == "" {
		var err error
		if u, err = url.Parse(b.URL); err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || len(b.URL) > 8192 {
			httpErr(w, 400, "that is not an http, https or magnet link")
			return
		}
	}
	var lib Library
	var err error
	if b.Library == "" {
		name := b.Name
		if name == "" && u != nil {
			name = urlName(u)
		}
		lib, b.Folder, err = s.guessLibrary(user, name)
	} else {
		var ok bool
		if lib, ok = s.libs.Lib(b.Library); !ok || !s.users.Sees(user, lib.ID) {
			err = errors.New("pick a library")
		} else {
			b.Folder, err = cleanFolder(b.Folder)
		}
	}
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	if lib.Type == "homebrew" && !isAdmin(r) {
		httpErr(w, 403, "only an admin may add to a homebrew library, on the server's own page")
		return
	}
	if u == nil {
		var src any = b.URL
		if !magnet {
			raw, err := base64.StdEncoding.DecodeString(b.File)
			if err != nil || len(raw) == 0 || raw[0] != 'd' {
				httpErr(w, 400, "that is not a .torrent file")
				return
			}
			src = raw
		}
		if err := s.addTorrent(src, filepath.Join(lib.Path, filepath.FromSlash(b.Folder))); err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		log.Printf("audit: %s added a torrent to %s (from %s)", user, lib.Name, clientAddr(r))
		writeJSON(w, 200, map[string]any{"torrent": true, "library": lib.Name, "folder": b.Folder})
		return
	}
	if !headerOK(b.Page, 4096) || !headerOK(b.Agent, 512) || len(b.Cookies) > 400 {
		httpErr(w, 400, "bad request")
		return
	}
	if p, err := url.Parse(b.Page); err != nil || p.Scheme != "http" && p.Scheme != "https" {
		b.Page = ""
	}
	x := &Download{ID: randHex(6), User: user, Library: lib.ID, Folder: b.Folder, Name: b.Name, URL: b.URL, Page: b.Page, Agent: b.Agent,
		Cookies: b.Cookies, State: "queued", Added: time.Now().Unix()}
	d := s.downloads
	d.mu.Lock()
	waiting := 0
	for _, o := range d.m {
		if o.State == "done" {
			continue
		}
		waiting++
		if o.URL == x.URL && o.Library == x.Library && o.Folder == x.Folder && o.User == user { // the same again: carry on with it
			if o.State == "failed" || o.State == "paused" {
				o.State, o.Cookies, o.Page, o.Agent = "queued", x.Cookies, x.Page, x.Agent
			}
			d.mu.Unlock()
			d.pump()
			writeJSON(w, 200, map[string]any{"id": o.ID, "again": true, "library": lib.Name, "folder": o.Folder})
			return
		}
	}
	if waiting >= downloadsWait {
		d.mu.Unlock()
		httpErr(w, 429, "the queue is full")
		return
	}
	d.m[x.ID] = x
	d.mu.Unlock()
	log.Printf("audit: %s added a download from %s to %s (from %s)", user, u.Hostname(), lib.Name, clientAddr(r))
	d.pump()
	writeJSON(w, 200, map[string]any{"id": x.ID, "library": lib.Name, "folder": x.Folder})
}

func (s *Server) handleDownloads(w http.ResponseWriter, r *http.Request) {
	type row struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Host    string `json:"host"` // never the whole link: it can hold a key
		User    string `json:"user"`
		Library string `json:"library"`
		Folder  string `json:"folder"`
		State   string `json:"state"`
		Note    string `json:"note"`
		Size    int64  `json:"size"`
		Done    int64  `json:"done"`
		Speed   int64  `json:"speed"`
		Added   int64  `json:"added"`
		Mine    bool   `json:"mine"` // may pause, resume and remove it
	}
	out := []row{}
	d := s.downloads
	d.mu.Lock()
	for _, x := range d.m {
		if mine := x.User == userOf(r) || isAdmin(r); mine || s.users.Sees(userOf(r), x.Library) {
			out = append(out, row{x.ID, x.Name, hostOnly(x.URL), x.User, x.Library, x.Folder, x.State, x.Note, x.Size, x.done, x.speed, x.Added, mine})
		}
	}
	d.mu.Unlock()
	rank := map[string]int{"running": 0, "queued": 1, "paused": 2, "failed": 2, "done": 3}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if rank[a.State] != rank[b.State] {
			return rank[a.State] < rank[b.State]
		}
		if a.Added != b.Added {
			return (a.Added < b.Added) == (a.State == "running" || a.State == "queued") // the queue in order, the past newest first
		}
		return a.ID < b.ID
	})
	writeJSON(w, 200, map[string]any{"downloads": out})
}

// POST {action: pause | resume | remove, url}: a new link may take an expired one's place.
func (s *Server) handleDownloadDo(w http.ResponseWriter, r *http.Request) {
	var b struct{ Action, URL string }
	if !decodeJSON(w, r, &b) {
		return
	}
	d := s.downloads
	d.mu.Lock()
	x := d.m[r.PathValue("id")]
	if x == nil || x.User != userOf(r) && !isAdmin(r) {
		d.mu.Unlock()
		httpErr(w, 404, "no such download")
		return
	}
	msg := ""
	switch b.Action {
	case "pause":
		if x.State == "running" || x.State == "queued" {
			x.State, x.Note = "paused", ""
			if x.busy {
				x.stop()
			}
		}
	case "resume":
		if x.State == "paused" || x.State == "failed" {
			if b.URL = strings.TrimSpace(b.URL); b.URL != "" {
				u, err := url.Parse(b.URL)
				if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
					msg = "that is not an http or https link"
					break
				}
				if u.Hostname() != hostOnly(x.URL) {
					x.Cookies = nil // they were for the old site
				}
				x.URL = b.URL
			}
			x.State, x.Note = "queued", ""
		}
	case "remove": // the unfinished part goes with it, a finished file stays
		delete(d.m, x.ID)
		if x.busy {
			x.gone = true
			x.stop()
		} else {
			d.dropPart(x)
		}
	default:
		msg = "unknown action"
	}
	d.mu.Unlock()
	if msg != "" {
		httpErr(w, 400, msg)
		return
	}
	d.pump()
	writeJSON(w, 200, map[string]bool{"ok": true})
}

var ownHostRe = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]{1,5})?$|^\[[0-9A-Fa-f:]+\](:[0-9]{1,5})?$`)

func (s *Server) downloadRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/downloads", s.browserToo(s.handleDownloads))
	mux.HandleFunc("POST /api/downloads", s.browserToo(s.handleDownloadAdd))
	mux.HandleFunc("POST /api/downloads/{id}", s.browserToo(s.handleDownloadDo))
	// Where a browser can send things.
	mux.HandleFunc("GET /api/downloads/targets", s.browserToo(func(w http.ResponseWriter, r *http.Request) {
		type target struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Type string `json:"type"`
			Free uint64 `json:"free"`
		}
		libs, sys := []target{}, []map[string]string{}
		for _, l := range s.libs.List() {
			if s.users.Sees(userOf(r), l.ID) && (l.Type != "homebrew" || isAdmin(r)) {
				_, free, _ := diskUsage(l.Path)
				libs = append(libs, target{l.ID, l.Name, l.Type, free})
			}
		}
		auto := []string{} // kinds of files whose library is clear from the name
		for _, l := range libs {
			if l.Type == "" && !slices.Contains(auto, "pkg") {
				auto = append(auto, "pkg")
			}
			if l.Type == "roms" && !slices.Contains(auto, "nes") {
				for x := range systemByExt {
					auto = append(auto, x)
				}
			}
		}
		for i := range systems {
			sys = append(sys, map[string]string{"id": systems[i].ID, "name": systems[i].Name})
		}
		writeJSON(w, 200, map[string]any{"version": version, "user": userOf(r), "libraries": libs, "systems": sys, "auto": auto})
	}))
	// The userscript, with this server's address in it. It holds no key: it pairs like a console.
	mux.HandleFunc("GET /delos-ps.user.js", func(w http.ResponseWriter, r *http.Request) {
		b, err := webFS.ReadFile("web/delos-ps.user.js")
		if err != nil || !ownHostRe.MatchString(r.Host) {
			http.NotFound(w, r)
			return
		}
		scheme := "http"
		if secureReq(r) {
			scheme = "https"
		}
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		io.WriteString(w, strings.NewReplacer("__SERVER__", scheme+"://"+r.Host, "__HOST__", strings.Trim(host, "[]"), "__VERSION__", version).Replace(string(b)))
	})
}
