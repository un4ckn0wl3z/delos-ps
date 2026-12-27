package main

// What a console tells about itself, and orders for it. The payload asks for orders in a
// long poll, so the console needs no open port. The only order there is, is to install a
// package its own user can see: nothing here runs a payload or writes a file. The package
// comes from this server or, by the route "lan", from the user's PC on the console's own
// network, where the Windows app hands it on.

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	orderLasts = 10 * time.Minute // not picked up by then: forgotten
	pollFor    = 20 * time.Second
	onlineFor  = 60 * time.Second
	maxOrders  = 50
)

type Order struct {
	ID    string `json:"id"`
	Item  string `json:"item"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
	Route string `json:"route"`
	State string `json:"state"` // waiting taken done failed expired
	Note  string `json:"note"`
	T     int64  `json:"t"`
	url   string // route lan
}

type consoleState struct {
	Version string            `json:"version"`
	Free    int64             `json:"free"` // -1 = not known
	Remote  bool              `json:"remote"`
	LAN     string            `json:"lan"`  // its address at home, from 0.7 on
	Have    map[string]string `json:"have"` // title ID → version, "" = not known
	Online  bool              `json:"online"`
	Orders  []*Order          `json:"orders"`

	seen time.Time
	wake chan struct{}
}

type Consoles struct {
	mu sync.Mutex
	m  map[string]*consoleState // by device
}

func (c *Consoles) get(id string) *consoleState {
	x := c.m[id]
	if x == nil {
		x = &consoleState{Free: -1, Have: map[string]string{}, wake: make(chan struct{}, 1)}
		c.m[id] = x
	}
	return x
}

func (x *consoleState) tidy() {
	keep := x.Orders[:0]
	for _, o := range x.Orders {
		age := time.Since(time.Unix(o.T, 0))
		if o.State == "waiting" && age > orderLasts {
			o.State, o.Note = "expired", "the console didn't pick it up"
		}
		if age < 24*time.Hour {
			keep = append(keep, o)
		}
	}
	if n := len(keep) - maxOrders; n > 0 {
		keep = keep[n:]
	}
	x.Orders = keep
}

// view is a copy for the web page.
func (c *Consoles) view(id string) *consoleState {
	c.mu.Lock()
	defer c.mu.Unlock()
	x := c.m[id]
	if x == nil {
		return nil
	}
	x.tidy()
	v := *x
	v.Online = time.Since(x.seen) < onlineFor
	v.Orders = []*Order{}
	for i := len(x.Orders) - 1; i >= 0; i-- {
		o := *x.Orders[i]
		v.Orders = append(v.Orders, &o)
	}
	v.wake = nil
	return &v
}

func (c *Consoles) forget(id string) {
	c.mu.Lock()
	delete(c.m, id)
	c.mu.Unlock()
}

var lanPathRe = regexp.MustCompile(`^/f/[0-9a-f]{32}/[A-Za-z0-9._-]{1,80}\.pkg$`)

func lanIP(s string) bool {
	ip, err := netip.ParseAddr(s)
	return err == nil && ip.Is4() && (ip.IsPrivate() || ip.IsLoopback() && envOr("DELOSPS_DOWNLOAD_LAN", "") == "1") // env: tests
}

// lanURL: a file the Windows app offers, and nothing else.
func lanURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "http" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Port() != "" && lanIP(u.Hostname()) && lanPathRe.MatchString(u.EscapedPath()) && len(s) < 200
}

var haveRe = regexp.MustCompile(`^([A-Z]{4}[0-9]{5}):([0-9.]{0,16})$`)

func deviceOf(r *http.Request) string {
	p := strings.SplitN(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), "_", 3)
	if len(p) != 3 {
		return ""
	}
	return p[1]
}

func (s *Server) consoleRoutes(mux *http.ServeMux) {
	c := s.consoles
	// The payload: v, free, remote, have=ID:version,… → 200 "order\nitem\nroute\n" or 204.
	mux.HandleFunc("POST /api/console/poll", s.keyOnly(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		id := deviceOf(r)
		have := map[string]string{}
		for _, h := range strings.Split(r.FormValue("have"), ",") {
			if m := haveRe.FindStringSubmatch(h); m != nil && len(have) < 5000 {
				have[m[1]] = m[2]
			}
		}
		free, err := strconv.ParseInt(r.FormValue("free"), 10, 64)
		if err != nil {
			free = -1
		}
		c.mu.Lock()
		x := c.get(id)
		x.Version, x.Free, x.Remote, x.Have, x.seen = clip(r.FormValue("v"), 20), free, r.FormValue("remote") == "1", have, time.Now()
		if x.LAN = r.FormValue("lan"); !lanIP(x.LAN) {
			x.LAN = ""
		}
		wake := x.wake
		c.mu.Unlock()
		end := time.After(pollFor)
		for {
			c.mu.Lock()
			x.tidy()
			var o *Order
			if x.Remote {
				for _, y := range x.Orders {
					if y.State == "waiting" {
						o = y
						break
					}
				}
			}
			if o != nil {
				o.State, o.Note = "taken", ""
				line := fmt.Sprintf("%s\n%s\n%s\n", o.ID, o.Item, o.Route)
				if o.Route == "lan" {
					line += o.url + "\n" + clip(strings.Join(strings.Fields(o.Title), " "), 100) + "\n"
				}
				c.mu.Unlock()
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				fmt.Fprint(w, line)
				return
			}
			c.mu.Unlock()
			select {
			case <-wake:
			case <-end:
				w.WriteHeader(http.StatusNoContent)
				return
			case <-r.Context().Done():
				return
			}
		}
	}))
	mux.HandleFunc("POST /api/console/done", s.keyOnly(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, o := range c.get(deviceOf(r)).Orders {
			if o.ID == r.FormValue("id") && o.State == "taken" {
				o.State, o.Note = "failed", clip(strings.Join(strings.Fields(r.FormValue("text")), " "), 300)
				if r.FormValue("ok") == "1" {
					o.State = "done"
				} else {
					s.notifier.Problem("“" + o.Title + "” could not be installed: " + o.Note)
				}
			}
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	// {item, route}: the console's own user only, for what that user may see.
	mux.HandleFunc("POST /api/devices/{id}/install", s.pcToo(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Item, Route, URL string }
		if !decodeJSON(w, r, &b) {
			return
		}
		id := r.PathValue("id")
		dev, ok := s.devices.Get(id)
		if !ok || dev.Kind != "" || dev.User != userOf(r) {
			httpErr(w, 404, "no such console")
			return
		}
		it := s.item(userOf(r), b.Item)
		if it == nil {
			httpErr(w, 404, "no such package")
			return
		}
		if b.Route == "lan" && it.routeOK("pc") {
			if !lanURL(b.URL) {
				httpErr(w, 400, "that is not an address on your own network")
				return
			}
		} else if !it.routeOK(b.Route) || b.Route == "copy" || b.Route == "send" || b.Route == "pc" {
			httpErr(w, 400, "only packages can be sent to a console from here")
			return
		}
		order := ""
		err := func() error {
			c.mu.Lock()
			defer c.mu.Unlock()
			x := c.m[id]
			switch {
			case x == nil || time.Since(x.seen) > onlineFor:
				return errors.New(dev.Name + " isn't there: the payload has to be running")
			case !x.Remote:
				return errors.New("installing from here is switched off on " + dev.Name)
			}
			if b.Route == "lan" && x.LAN == "" {
				return errors.New("the payload on " + dev.Name + " is older than 0.7")
			}
			for _, o := range x.Orders {
				if o.Item == it.ID && o.State == "waiting" {
					o.Route, o.url, order = b.Route, b.URL, o.ID
					return nil
				}
			}
			order = randHex(6)
			x.Orders = append(x.Orders, &Order{ID: order, url: b.URL, Item: it.ID, Title: it.Title, Kind: it.Kind, Route: b.Route, State: "waiting", T: time.Now().Unix()})
			select {
			case x.wake <- struct{}{}:
			default:
			}
			return nil
		}()
		if err != nil {
			httpErr(w, 409, err.Error())
			return
		}
		log.Printf("install: %s sent %s to %s by %s (%s)", userOf(r), it.File, dev.Name, b.Route, clientAddr(r))
		writeJSON(w, 200, map[string]any{"ok": true, "name": dev.Name, "order": order})
	}))
}
