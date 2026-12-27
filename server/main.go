// Delos PS server: your own PS4 and PS5 packages, from a seedbox to your console.
// Built on the parts of Delos that fit (users, HTTPS, rtorrent, logs, updates).
package main

import (
	"crypto/rand"
	"crypto/tls"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // TZ in the Docker image, which has nothing but this server
)

//go:embed web
var webFS embed.FS

type Config struct {
	Root, Listen, User, Pass string
	DataDir                  string
	TLSCert, TLSKey, TLS     string
}

type Server struct {
	secret    []byte
	started   time.Time
	users     *UserStore
	devices   *Devices
	settings  *SettingsStore
	libs      *Libraries
	links     Signer
	xfers     Transfers
	history   *History
	torrents  *Torrents
	downloads *Downloads
	files     FileJobs
	trash     *Trash
	unpacker  *Unpacker
	checker   *Checker
	notifier  *Notifier
	consoles  *Consoles
	ownRT     *OwnRT
	tls       *TLSManager
	updater   *Updater
	logs      *LogBook
	meta      *MetaStore
	guess     Guess
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "user":
			runUserCLI(os.Args[2:])
			return
		case "health": // for Docker: is the server there?
			c := &http.Client{Timeout: 5 * time.Second}
			resp, err := c.Get("http://127.0.0.1" + portOf(envOr("DELOSPS_LISTEN", ":26490")) + "/")
			if err != nil || resp.StatusCode != 200 {
				fmt.Println("no answer", err)
				os.Exit(1)
			}
			return
		case "version", "-version", "--version":
			fmt.Println("delos-ps", version)
			return
		}
	}
	var cfg Config
	flag.StringVar(&cfg.Root, "root", envOr("DELOSPS_ROOT", ""), "folder of the first library (more in the web page)")
	flag.StringVar(&cfg.Listen, "listen", envOr("DELOSPS_LISTEN", ":26490"), "listen address, http and https on the same port")
	flag.StringVar(&cfg.User, "user", envOr("DELOSPS_USER", "admin"), "first admin (only used while there are no users)")
	flag.StringVar(&cfg.Pass, "pass", envOr("DELOSPS_PASS", ""), "first admin's password (made up when empty)")
	flag.StringVar(&cfg.DataDir, "data", envOr("DELOSPS_DATA", defaultDataDir()), "data folder")
	flag.StringVar(&cfg.TLSCert, "tls-cert", envOr("DELOSPS_TLS_CERT", ""), "your own certificate (read again when it changes)")
	flag.StringVar(&cfg.TLSKey, "tls-key", envOr("DELOSPS_TLS_KEY", ""), "its key")
	flag.StringVar(&cfg.TLS, "tls", envOr("DELOSPS_TLS", ""), "off = no https")
	flag.Parse()

	dropRoot(cfg.DataDir)
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		log.Fatal(err)
	}
	s, err := newServer(cfg)
	if err != nil {
		log.Fatal(err)
	}
	go s.users.Watch()
	go s.updater.Loop()
	go s.meta.Loop()
	go s.notifier.Loop()
	go s.notifier.watchTorrents()
	go s.unpacker.Loop()
	go s.ownRT.Loop()
	go s.checker.Loop()
	s.downloads.pump()
	go s.rescanLoop()
	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
		log.Printf("%v: saving and stopping", <-ch)
		s.flushAll()
		if os.Getenv("DELOSPS_DOCKER") != "" { // it would be killed with the container
			s.ownRT.mu.Lock()
			_ = s.ownRT.stop()
		}
		os.Exit(0)
	}()

	srv := &http.Server{Handler: s.routes(), ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute}
	ln, err := listenRetry(cfg.Listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("Delos PS %s on %s (%d libraries, %d users)", version, cfg.Listen, len(s.libs.List()), s.users.Count())
	if !s.tls.Enabled() {
		log.Fatal(srv.Serve(ln))
	}
	sn := newSniffListener(ln)
	srv.TLSConfig = &tls.Config{GetCertificate: s.tls.GetCertificate, MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}}
	log.Printf("http and https (%s certificate) on the same port", s.tls.mode)
	go func() { log.Fatal(srv.ServeTLS(sn.tls, "", "")) }()
	log.Fatal(srv.Serve(sn.plain))
}

func newServer(cfg Config) (*Server, error) {
	logs := NewLogBook(filepath.Join(cfg.DataDir, "logs"))
	log.SetOutput(io.MultiWriter(os.Stderr, logs))

	keyFile := filepath.Join(cfg.DataDir, "secret.key")
	secret, err := os.ReadFile(keyFile)
	if err != nil || len(secret) < 32 {
		secret = make([]byte, 32)
		rand.Read(secret)
		if err := os.WriteFile(keyFile, secret, 0o600); err != nil {
			return nil, err
		}
	}
	users, err := NewUserStore(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	if users.Count() == 0 {
		pw := cfg.Pass
		if pw == "" {
			pw = randomPassword()
		}
		if err := users.AddBootstrap(cfg.User, pw); err != nil {
			return nil, fmt.Errorf("create admin %q: %w", cfg.User, err)
		}
		log.Printf("created admin user %q", cfg.User)
		if cfg.Pass == "" {
			fmt.Printf("\n  First admin, sign in at http://localhost%s\n    user:     %s\n    password: %s\n  (shown once)\n\n", portOf(cfg.Listen), cfg.User, pw)
		}
	}
	s := &Server{secret: secret, started: time.Now(), users: users, devices: NewDevices(cfg.DataDir),
		settings: NewSettingsStore(cfg.DataDir), libs: NewLibraries(cfg.DataDir, cfg.Root), links: Signer{secret},
		xfers: Transfers{m: map[string]*Transfer{}}, history: NewHistory(cfg.DataDir), logs: logs}
	logs.SetKeep(s.logKeepDays)
	s.torrents = &Torrents{s: s}
	s.ownRT = &OwnRT{s: s, dir: filepath.Join(cfg.DataDir, "rtorrent")}
	s.notifier = NewNotifier(s)
	s.trash = NewTrash(cfg.DataDir)
	s.unpacker = NewUnpacker(s)
	s.checker = NewChecker(s, cfg.DataDir)
	s.consoles = &Consoles{m: map[string]*consoleState{}}
	s.history.onFinish = func(x Install) {
		if x.Kind != "rom" && x.Kind != "payload" {
			where := x.Console
			if where == "" {
				where = "the console"
			}
			s.notifier.Done("“" + x.Title + "” has gone out to " + where + " in full.")
		}
	}
	s.downloads = NewDownloads(s, cfg.DataDir)
	s.meta = NewMetaStore(s, cfg.DataDir)
	s.updater = NewUpdater(s, s.settings)
	if s.tls, err = NewTLSManager(cfg, cfg.TLS); err != nil {
		if cfg.TLSCert != "" {
			return nil, fmt.Errorf("tls: %w", err)
		}
		log.Printf("tls: %v, https is off", err)
		s.tls = &TLSManager{mode: "off"}
	}
	return s, nil
}

func (s *Server) flushAll() {
	s.devices.flush()
	s.meta.flush()
	s.downloads.flush()
}

// scan reads the libraries again and has the metadata of what is new looked up.
func (s *Server) scan() {
	s.libs.Scan()
	s.meta.Wake()
}

// sweep takes away what an unpacking that was cut off left behind.
func (s *Server) sweep() {
	for _, l := range s.libs.List() {
		_ = filepath.WalkDir(l.Path, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() && strings.HasPrefix(d.Name(), ".delos-") {
				if strings.HasPrefix(d.Name(), ".delos-unpack-") && !s.unpacker.busy() {
					os.RemoveAll(p)
				}
				return filepath.SkipDir
			}
			return nil
		})
	}
}

func (s *Server) rescanLoop() {
	s.scan()
	last := time.Now()
	s.sweep()
	hour := time.Now()
	for range time.Tick(30 * time.Second) {
		if time.Since(hour) > time.Hour {
			hour = time.Now()
			if d := s.settings.Get().TrashDays; s.files.op.TryLock() {
				s.trash.purge(d)
				s.files.op.Unlock()
			}
		}
		if m := s.settings.Get().RescanMins; m > 0 && time.Since(last) >= time.Duration(m)*time.Minute {
			s.scan()
			last = time.Now()
		}
	}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	page := func(name, ctype string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			b, err := webFS.ReadFile("web/" + name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", ctype)
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = w.Write(b)
		}
	}
	mux.HandleFunc("GET /{$}", page("index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /app.js", page("app.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /app.css", page("app.css", "text/css; charset=utf-8"))
	mux.HandleFunc("GET /icon.svg", page("icon.svg", "image/svg+xml"))

	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		clearSession(w, r)
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/me", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"user": userOf(r), "admin": isAdmin(r), "downloader": s.users.IsDownloader(userOf(r)), "version": version})
	}))
	mux.HandleFunc("POST /api/me/password", s.sessionOnly(s.handleOwnPassword))

	mux.HandleFunc("GET /api/library", s.auth(s.handleLibrary))
	mux.HandleFunc("GET /api/icon/{id}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		s.picture(w, r, func(it *Item) (int64, int64) { return it.iconOff, it.iconSize }, func(m Meta) string { return m.Cover })
	}))
	mux.HandleFunc("GET /api/pic/{id}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		s.picture(w, r, func(it *Item) (int64, int64) { return it.picOff, it.picSize }, func(m Meta) string { return m.Art })
	}))
	// Admins in a browser see everyone's; consoles and users their own.
	whose := func(r *http.Request) string {
		if isAdmin(r) {
			return ""
		}
		return userOf(r)
	}
	mux.HandleFunc("GET /api/transfers", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"transfers": s.xfers.list(whose(r))})
	}))
	mux.HandleFunc("POST /api/transfers/{key}/cancel", s.auth(func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("key")
		if !s.history.Cancel(key, whose(r)) {
			httpErr(w, 404, "no such install")
			return
		}
		s.xfers.Cancel(key, whose(r))
		log.Printf("install: %s cancelled one (from %s)", userOf(r), clientAddr(r))
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("GET /api/history", s.auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"history": s.history.List(whose(r))})
	}))
	mux.HandleFunc("POST /api/link", s.auth(s.handleLink))
	mux.HandleFunc("GET /dl/{tok}/{name}", s.handleDownload) // GET covers HEAD

	s.metaRoutes(mux)
	s.deviceRoutes(mux)
	s.torrentRoutes(mux)
	s.downloadRoutes(mux)
	s.fileRoutes(mux)
	s.trashRoutes(mux)
	s.unpackRoutes(mux)
	s.checkRoutes(mux)
	s.notifyRoutes(mux)
	s.consoleRoutes(mux)
	s.rtSetupRoutes(mux)
	s.adminRoutes(mux)
	s.logRoutes(mux)
	s.tlsRoutes(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		mux.ServeHTTP(w, r)
	})
}

// item: one the user may see, or nil.
func (s *Server) item(user, id string) *Item {
	if it := s.libs.Get(id); it != nil && s.users.Sees(user, it.Library) {
		return it
	}
	return nil
}

func (s *Server) handleLibrary(w http.ResponseWriter, r *http.Request) {
	items, _, at := s.libs.Snapshot()
	coming := s.torrents.incomplete()
	pics := s.settings.Get().Backgrounds
	brew := map[string]bool{}
	incoming := func(c *Item, p string) bool {
		if under(p, c.path) || c.Kind == "app" && under(c.path, p) {
			return true
		}
		for _, f := range c.files {
			if c.Kind == "rom" && filepath.Join(c.path, f.path) == p {
				return true
			}
		}
		return false
	}
	for _, l := range s.libs.List() {
		brew[l.ID] = l.Type == "homebrew"
	}
	out := make([]Item, 0, len(items))
	for _, it := range items {
		if !s.users.Sees(userOf(r), it.Library) {
			continue
		}
		c := *it
		if m, ok := s.meta.Get(metaKey(it, brew[c.Library])); ok {
			c.HasIcon, c.HasPic, c.Year = c.HasIcon || m.Cover != "", c.HasPic || m.Art != "", m.Year
		}
		c.HasPic = c.HasPic && pics
		c.Homebrew = brew[c.Library]
		if x, ok := s.checker.result(it.onDisk()[0]); ok && x.State == "bad" {
			c.Warning = "broken"
		}
		for _, p := range coming {
			if incoming(&c, p) {
				c.Warning = "downloading"
			}
		}
		out = append(out, c)
	}
	libs := []map[string]string{}
	for _, l := range s.libs.List() {
		if s.users.Sees(userOf(r), l.ID) {
			libs = append(libs, map[string]string{"id": l.ID, "name": l.Name, "type": l.Type})
		}
	}
	writeJSON(w, 200, map[string]any{"version": version, "items": out, "libraries": libs, "scanned": at.Unix()})
}

// picture sends one straight out of the package: nothing is unpacked, resized or stored.
func (s *Server) picture(w http.ResponseWriter, r *http.Request, where func(*Item) (off, size int64), found func(Meta) string) {
	it := s.item(userOf(r), r.PathValue("id"))
	if it == nil {
		http.NotFound(w, r)
		return
	}
	off, size := where(it)
	file := it.path
	if it.iconFile != "" {
		file = it.iconFile
	}
	if size == 0 {
		_, m := s.metaOf(it)
		s.meta.serve(w, r, found(m))
		return
	}
	f, err := os.Open(file)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", time.Unix(it.Modified, 0), io.NewSectionReader(f, off, size))
}

var (
	nameRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// handleLink answers in plain lines so the payload needs no JSON parser:
// download path, title ID, title.
func (s *Server) handleLink(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	user, route := userOf(r), r.FormValue("route")
	it := s.item(user, r.FormValue("id"))
	if it == nil {
		httpErr(w, 404, "no such package")
		return
	}
	if !it.routeOK(route) {
		httpErr(w, 400, "this can't go to the console that way")
		return
	}
	name := it.ContentID
	if !nameRe.MatchString(name) {
		name = "package"
	}
	name += ".pkg"
	switch it.Kind {
	case "payload":
		name = "payload.elf"
	case "app", "rom":
		name = "files"
	}
	until := time.Now().Add(time.Duration(s.settings.Get().LinkHours) * time.Hour)
	tok := s.links.Make(Link{it.ID, route, user, until})
	console := ""
	if key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		console = s.devices.Name(key)
	}
	s.history.Add(Install{T: time.Now().Unix(), User: user, Console: console, Title: it.Title, TitleID: it.TitleID, Kind: it.Kind,
		Version: it.Version, Route: route, Size: it.Size, Tok: linkKey(tok)})
	log.Printf("install: %s asked for %s (%s) by %s", user, it.File, it.TitleID, route)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	what := it.TitleID
	if it.Kind == "rom" {
		what = "rom:" + it.TitleID // the console asks where it should go
	}
	fmt.Fprintf(w, "/dl/%s/%s\n%s\n%s\n", tok, name, what, strings.Join(strings.Fields(it.Title), " "))
}

// counted reports what http.ServeContent reads, which is what goes out.
// It hides sendfile, a small price for knowing the progress.
type counted struct {
	f   *os.File
	pos int64
	on  func(off, n int64)
	off func() bool // cancelled?
}

func (c *counted) Read(p []byte) (int, error) {
	if c.off() {
		return 0, errors.New("cancelled")
	}
	n, err := c.f.Read(p)
	c.on(c.pos, int64(n))
	c.pos += int64(n)
	return n, err
}

func (c *counted) Seek(off int64, whence int) (int64, error) {
	n, err := c.f.Seek(off, whence)
	c.pos = n
	return n, err
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	tok := r.PathValue("tok")
	l, ok := s.links.Check(tok)
	if !ok {
		http.Error(w, "link expired", http.StatusForbidden)
		return
	}
	if s.history.IsCancelled(linkKey(tok)) {
		http.Error(w, "cancelled", http.StatusGone)
		return
	}
	it := s.item(l.User, l.Item)
	if it == nil {
		http.NotFound(w, r)
		return
	}
	if it.Kind == "app" || it.Kind == "rom" {
		s.serveApp(w, r, tok, l, it)
		return
	}
	f, err := os.Open(it.path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.Error(w, "cannot read the file", http.StatusInternalServerError)
		return
	}
	req := r.Method + " " + r.Proto + " range=" + r.Header.Get("Range")
	x := s.xfers.begin(tok, it, l, r.UserAgent(), req)
	defer func() {
		if s.xfers.end(x) {
			s.history.Finish(linkKey(tok))
		}
	}()
	if s.settings.Get().LogRequests && r.Header.Get("X-Delos-Part") == "" { // the payload asks for a file in many pieces
		log.Printf("dl %s %s tls=%v agent=%q %s", l.Route, req, r.TLS != nil, clip(r.UserAgent(), 80), it.File)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", st.ModTime(), &counted{f: f, on: func(off, n int64) { s.xfers.add(x, off, n) }, off: func() bool { return s.xfers.stopped(x) }})
}
