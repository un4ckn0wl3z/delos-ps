package main

// Is there an rtorrent, and if not, one of our own: a static build that needs neither
// root nor a package manager. It lives in <data>/rtorrent, runs apart from this server
// (updates don't stop it) and is started again when it went away.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const ownRTVersion = "0.9.8-r16"

// github.com/jesec/rtorrent, pinned: another file under the same name is refused.
var ownRTSums = map[string]string{
	"amd64": "974c367b92eca69b85de8afde4937559b8396dc996694da2e7cb4fdc38dc8b40",
	"arm64": "93723ee9f6ec575d46d68e6d760aedd827250621d5a2fa1d8600ad282344d91c",
}

type OwnRT struct {
	s   *Server
	dir string
	mu  sync.Mutex // one change at a time
}

func (o *OwnRT) bin() string     { return filepath.Join(o.dir, "rtorrent") }
func (o *OwnRT) sock() string    { return filepath.Join(o.dir, "rpc.sock") }
func (o *OwnRT) off() string     { return filepath.Join(o.dir, "stopped") } // stopped by hand: leave it so
func (o *OwnRT) rt() *RTorrent   { return &RTorrent{Endpoint: o.sock()} }
func (o *OwnRT) installed() bool { _, err := os.Stat(o.bin()); return err == nil }
func (o *OwnRT) running() bool   { _, err := o.rt().Version(); return err == nil }
func (o *OwnRT) wanted() bool    { _, err := os.Stat(o.off()); return o.installed() && err != nil }
func (o *OwnRT) canSetUp() string { // "" = yes
	switch {
	case runtime.GOOS != "linux" || ownRTSums[runtime.GOARCH] == "":
		return "there is only a build for Linux on x86-64 and ARM64"
	case len(o.sock()) > 100:
		return "the data folder's path is too long for a socket"
	}
	return ""
}

// foundRTorrent: a program that is there but may not be running.
func foundRTorrent() string {
	if p, err := exec.LookPath("rtorrent"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, p := range []string{"bin/rtorrent", ".local/bin/rtorrent", "apps/rtorrent/rtorrent"} {
		if st, err := os.Stat(filepath.Join(home, p)); home != "" && err == nil && st.Mode().IsRegular() {
			return filepath.Join(home, p)
		}
	}
	return ""
}

func (o *OwnRT) install() error {
	if why := o.canSetUp(); why != "" {
		return errors.New(why)
	}
	if err := os.MkdirAll(filepath.Join(o.dir, "session"), 0o700); err != nil {
		return err
	}
	base := envOr("DELOSPS_RTORRENT_URL", "https://github.com/jesec/rtorrent/releases/download/v"+ownRTVersion)
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Get(base + "/rtorrent-linux-" + runtime.GOARCH)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("GitHub answered %s", resp.Status)
	}
	tmp := o.bin() + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 64<<20))
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != ownRTSums[runtime.GOARCH] {
		return errors.New("the download is not the file it should be (its checksum is wrong)")
	}
	return os.Rename(tmp, o.bin())
}

func (o *OwnRT) config() error {
	into := filepath.Join(o.dir, "downloads")
	for _, l := range o.s.libs.List() {
		if l.Type == "" {
			into = l.Path
			break
		}
	}
	if err := os.MkdirAll(into, 0o755); err != nil {
		return err
	}
	ports := "49200-49999"
	if p, err := strconv.ParseUint(os.Getenv("DELOSPS_TORRENT_PORT"), 10, 16); err == nil && p > 0 {
		ports = fmt.Sprintf("%d-%d", p, p) // the one that Docker lets in
	}
	lines := []string{
		"# Written by Delos PS at every start. Your own lines go into own.rc beside this file.",
		"directory.default.set = " + rcQuote(into),
		"session.path.set = " + rcQuote(filepath.Join(o.dir, "session")),
		"network.scgi.open_local = " + rcQuote(o.sock()),
		"system.daemon.set = true",
		"system.umask.set = 0022",
		"network.port_range.set = " + ports,
		"network.port_random.set = yes",
		"dht.mode.set = auto", // never for private torrents
		"protocol.pex.set = yes",
		"protocol.encryption.set = allow_incoming,try_outgoing,enable_retry",
		"trackers.use_udp.set = yes",
	}
	for _, ca := range []string{"/etc/ssl/certs/ca-certificates.crt", "/etc/pki/tls/certs/ca-bundle.crt", "/etc/ssl/ca-bundle.pem", "/etc/ssl/cert.pem"} {
		if _, err := os.Stat(ca); err == nil { // a static build doesn't know where this system keeps them
			lines = append(lines, "network.http.cacert.set = "+ca)
			break
		}
	}
	own := filepath.Join(o.dir, "own.rc")
	if _, err := os.Stat(own); err == nil {
		lines = append(lines, "import = "+rcQuote(own))
	}
	return os.WriteFile(filepath.Join(o.dir, "rtorrent.rc"), []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

func rcQuote(p string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", "").Replace(p) + `"`
}

func (o *OwnRT) start() error {
	if o.running() {
		return nil
	}
	if err := o.config(); err != nil {
		return err
	}
	os.Remove(o.sock())                                         // nobody answers on it
	os.Remove(filepath.Join(o.dir, "session", "rtorrent.lock")) // so nobody holds this either
	out, err := os.OpenFile(filepath.Join(o.dir, "rtorrent.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	cmd := exec.Command(o.bin(), "-n", "-o", "import="+filepath.Join(o.dir, "rtorrent.rc"))
	cmd.Dir, cmd.Stdout, cmd.Stderr = o.dir, out, out
	apart(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	gone := make(chan struct{})
	go func() { _ = cmd.Wait(); close(gone) }()
	for range 40 {
		select {
		case <-gone:
			b, _ := os.ReadFile(out.Name())
			return errors.New("rtorrent stopped at once: " + clip(strings.Join(strings.Fields(string(b)), " "), 300))
		case <-time.After(250 * time.Millisecond):
		}
		if o.running() {
			return nil
		}
	}
	return errors.New("rtorrent started but doesn't answer")
}

func (o *OwnRT) stop() error {
	if !o.running() {
		return nil
	}
	if _, err := o.rt().Call("system.shutdown.normal", ""); err != nil {
		return err
	}
	for range 60 { // it tells the trackers first
		if !o.running() {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("rtorrent is still shutting down")
}

// Loop starts it with the server and again when it went away.
func (o *OwnRT) Loop() {
	failed := ""
	for ; ; time.Sleep(time.Minute) {
		if !o.wanted() || !o.mu.TryLock() {
			continue
		}
		if !o.running() {
			err := o.start()
			o.s.torrents.forget()
			if err == nil {
				failed = ""
				log.Printf("rtorrent: started")
			} else if err.Error() != failed {
				failed = err.Error()
				log.Printf("rtorrent: %v", err)
			}
		}
		o.mu.Unlock()
	}
}

func (s *Server) rtSetupRoutes(mux *http.ServeMux) {
	o := s.ownRT
	mux.HandleFunc("GET /api/admin/rtorrent", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("again") == "1" {
			s.torrents.forget()
		}
		s.torrents.mu.Lock()
		rt, err := s.torrents.rtLocked()
		s.torrents.mu.Unlock()
		out := map[string]any{"own": o.installed(), "ownRunning": o.installed() && o.running(), "ownVersion": ownRTVersion, "cannot": o.canSetUp(), "program": foundRTorrent()}
		switch {
		case s.settings.Get().RTorrent == "off":
			out["state"] = "off"
		case err != nil:
			out["state"] = "missing"
		default:
			out["address"] = rt.Endpoint
			if v, err := rt.Version(); err != nil {
				out["state"], out["error"] = "silent", err.Error()
			} else {
				out["state"], out["version"] = "ok", v
				if l, err := s.torrents.List(); err == nil {
					out["torrents"] = len(l)
				}
			}
		}
		writeJSON(w, 200, out)
	}))
	// {action: setup | start | stop | remove}
	mux.HandleFunc("POST /api/admin/rtorrent", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Action string }
		if !decodeJSON(w, r, &b) {
			return
		}
		if !o.mu.TryLock() {
			httpErr(w, 409, "it is still busy with the last change")
			return
		}
		defer o.mu.Unlock()
		var err error
		switch b.Action {
		case "setup":
			if err = o.install(); err == nil {
				os.Remove(o.off())
				err = o.start()
			}
			if err == nil && s.settings.Get().RTorrent != "" { // an address that led nowhere would hide it
				v := s.settings.Get()
				v.RTorrent = ""
				err = s.settings.Set(v)
			}
		case "start":
			if !o.installed() {
				err = errors.New("it isn't set up")
			} else {
				os.Remove(o.off())
				err = o.start()
			}
		case "stop":
			_ = os.WriteFile(o.off(), nil, 0o600)
			err = o.stop()
		case "remove": // its torrent list (session) and the files stay
			if err = o.stop(); err == nil {
				err = os.Remove(o.bin())
			}
		default:
			err = errors.New("unknown action")
		}
		s.torrents.forget()
		if err != nil {
			log.Printf("rtorrent: %s: %v", clip(b.Action, 10), err)
			httpErr(w, 400, err.Error())
			return
		}
		log.Printf("audit: %s: rtorrent %s (from %s)", userOf(r), b.Action, clientAddr(r))
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
}
