package main

// Consoles signed in to the server. A console never sees a password: it shows a
// six-digit code, a signed-in user types that code on the web page, and the console
// gets a key of its own, which the user or an admin can take away at any time.
// Browsers that send downloads here (extension, userscript) pair the same way; their
// keys start with br_ and only open the downloads. The Windows app does too: its pc_ keys
// open the library, and may send its own packages to a console of the same user.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Device struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	User     string `json:"user"`
	Hash     string `json:"hash,omitempty"` // sha256 of the key
	Created  int64  `json:"created"`
	LastSeen int64  `json:"lastSeen"`
	Agent    string `json:"agent"`
	Kind     string `json:"kind,omitempty"` // "" a console, "browser", "pc" the Windows app
}

type pairing struct {
	secret, code, name, from, kind string
	until                          time.Time
	key                            string // set once a user approved it
}

const (
	pairFor     = 10 * time.Minute
	maxPairings = 200
	maxPerAddr  = 5
)

type Devices struct {
	mu    sync.Mutex
	file  string
	m     map[string]*Device
	pairs map[string]*pairing // by secret
	dirty bool
}

func NewDevices(dir string) *Devices {
	d := &Devices{file: filepath.Join(dir, "devices.json"), m: map[string]*Device{}, pairs: map[string]*pairing{}}
	readJSONFile(d.file, &d.m)
	go func() {
		for range time.Tick(time.Minute) {
			d.flush()
		}
	}()
	return d
}

func hashKey(k string) string { h := sha256.Sum256([]byte(k)); return hex.EncodeToString(h[:]) }

func (d *Devices) flush() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.dirty && writeJSONFile(d.file, d.m) == nil {
		d.dirty = false
	}
}

// User is who a device key belongs to.
func (d *Devices) User(key, agent string) (string, bool) {
	p := strings.SplitN(key, "_", 3)
	if len(p) != 3 {
		return "", false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	x := d.m[p[1]]
	if x == nil || x.Hash != hashKey(key) { // hashes of random keys: nothing to learn from timing
		return "", false
	}
	x.LastSeen, x.Agent, d.dirty = time.Now().Unix(), clip(agent, 64), true
	return x.User, true
}

func (d *Devices) List(user string) []Device {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []Device{}
	for _, x := range d.m {
		if user == "" || x.User == user {
			c := *x
			c.Hash = ""
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out
}

func (d *Devices) Get(id string) (Device, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	x := d.m[id]
	if x == nil {
		return Device{}, false
	}
	return *x, true
}

// Remove: user "" = any (an admin).
func (d *Devices) Remove(id, user string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	x := d.m[id]
	if x == nil || (user != "" && x.User != user) {
		return errors.New("no such console")
	}
	delete(d.m, id)
	return writeJSONFile(d.file, d.m)
}

func (d *Devices) RemoveUser(user string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, x := range d.m {
		if x.User == user {
			delete(d.m, id)
		}
	}
	_ = writeJSONFile(d.file, d.m)
}

func (d *Devices) startPair(name, from, kind string) (*pairing, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	same := 0
	for k, p := range d.pairs {
		if time.Now().After(p.until) {
			delete(d.pairs, k)
		} else if p.from == from {
			same++
		}
	}
	if len(d.pairs) >= maxPairings || same >= maxPerAddr {
		return nil, errors.New("too many consoles are pairing, wait a few minutes")
	}
	p := &pairing{secret: randHex(24), name: name, from: from, kind: kind, until: time.Now().Add(pairFor)}
	for p.code == "" {
		n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
		if err != nil {
			return nil, err
		}
		p.code = fmt.Sprintf("%06d", n)
		for _, o := range d.pairs {
			if o.code == p.code {
				p.code = ""
				break
			}
		}
	}
	d.pairs[p.secret] = p
	return p, nil
}

func (d *Devices) approve(code, user, kind string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, p := range d.pairs {
		if p.code != code || p.kind != kind && !(kind == "" && p.kind == "pc") || p.key != "" || time.Now().After(p.until) {
			continue
		}
		x := &Device{ID: randHex(6), Name: p.name, User: user, Created: time.Now().Unix(), Kind: p.kind}
		key := map[string]string{"": "ps_", "browser": "br_", "pc": "pc_"}[p.kind] + x.ID + "_" + randHex(24)
		x.Hash = hashKey(key)
		d.m[x.ID] = x
		if err := writeJSONFile(d.file, d.m); err != nil {
			delete(d.m, x.ID)
			return "", err
		}
		p.key = key
		return p.name, nil
	}
	return "", errors.New("nothing is waiting with that code (codes last 10 minutes)")
}

func (s *Server) deviceRoutes(mux *http.ServeMux) {
	// The payload asks in plain lines: secret, code.
	mux.HandleFunc("POST /api/pair/start", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		name := clip(strings.Join(strings.Fields(r.FormValue("name")), " "), 40)
		kind := ""
		if k := r.FormValue("kind"); k == "browser" || k == "pc" {
			kind = k
		}
		if name == "" {
			name = map[string]string{"": "PS5", "browser": "Browser", "pc": "PC"}[kind]
		}
		p, err := s.devices.startPair(name, clientAddr(r), kind)
		if err != nil {
			http.Error(w, err.Error(), http.StatusTooManyRequests)
			return
		}
		fmt.Fprintf(w, "%s\n%s\n", p.secret, p.code)
	})
	// 200 + the key once, 202 while waiting, 410 when it's over.
	mux.HandleFunc("POST /api/pair/poll", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		d := s.devices
		d.mu.Lock()
		defer d.mu.Unlock()
		p := d.pairs[r.FormValue("secret")]
		switch {
		case p == nil || time.Now().After(p.until):
			http.Error(w, "the code has expired", http.StatusGone)
		case p.key == "":
			w.WriteHeader(http.StatusAccepted)
		default:
			delete(d.pairs, p.secret)
			fmt.Fprintf(w, "%s\n", p.key)
		}
	})
	mux.HandleFunc("GET /api/devices", s.auth(func(w http.ResponseWriter, r *http.Request) {
		type row struct {
			Device
			State *consoleState `json:"state"`
		}
		out := []row{}
		for _, d := range s.devices.List(userOf(r)) {
			out = append(out, row{d, s.consoles.view(d.ID)})
		}
		writeJSON(w, 200, map[string]any{"devices": out})
	}))
	mux.HandleFunc("POST /api/devices", s.sessionOnly(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Code, Kind string }
		if !decodeJSON(w, r, &b) {
			return
		}
		if s.guess.locked(userOf(r)) {
			httpErr(w, 429, "too many wrong codes, wait a minute")
			return
		}
		name, err := s.devices.approve(strings.ReplaceAll(strings.TrimSpace(b.Code), " ", ""), userOf(r), b.Kind)
		if err != nil {
			s.guess.wrong(userOf(r))
			httpErr(w, 400, err.Error())
			return
		}
		log.Printf("audit: %s paired %q (from %s)", userOf(r), name, clientAddr(r))
		writeJSON(w, 200, map[string]any{"name": name})
	}))
	mux.HandleFunc("DELETE /api/devices/{id}", s.sessionOnly(func(w http.ResponseWriter, r *http.Request) {
		user := userOf(r)
		if isAdmin(r) {
			user = ""
		}
		if err := s.devices.Remove(r.PathValue("id"), user); err != nil {
			httpErr(w, 404, err.Error())
			return
		}
		s.consoles.forget(r.PathValue("id"))
		log.Printf("audit: %s removed a paired device (from %s)", userOf(r), clientAddr(r))
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
}

// Name of the console a key belongs to.
func (d *Devices) Name(key string) string {
	p := strings.SplitN(key, "_", 3)
	if len(p) != 3 {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if x := d.m[p[1]]; x != nil {
		return x.Name
	}
	return ""
}
