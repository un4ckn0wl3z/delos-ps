package main

import (
	"sort"
	"sync"
	"time"
)

type span struct{ a, b int64 }

// Transfer follows one install link: which bytes of the file have gone out, and
// how the console asked for them (which is what this proof of concept is for).
type Transfer struct {
	Key      string `json:"key"` // names it without giving the link away
	ID       string `json:"id"`
	Title    string `json:"title"`
	TitleID  string `json:"title_id"`
	Route    string `json:"route"`
	Size     int64  `json:"size"`
	Got      int64  `json:"got"`   // distinct bytes of the file sent
	Sent     int64  `json:"sent"`  // all bytes sent, repeats included
	Speed    int64  `json:"speed"` // bytes/s, recent
	Requests int    `json:"requests"`
	Open     int    `json:"open"`
	User     string `json:"user"`
	Agent    string `json:"agent"`
	LastReq  string `json:"last_request"`
	Started  int64  `json:"started"`
	Active   int64  `json:"active"`

	Stopped bool `json:"-"` // cancelled: reads fail from now on

	spans []span
	ticks [6]struct{ sec, n int64 }
}

type Transfers struct {
	mu sync.Mutex
	m  map[string]*Transfer // by token
}

const maxTransfers = 100

func (t *Transfers) begin(tok string, it *Item, l Link, agent, req string) *Transfer {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now().Unix()
	x := t.m[tok]
	if x == nil {
		if len(t.m) >= maxTransfers {
			var oldest string
			for k, v := range t.m {
				if v.Open == 0 && (oldest == "" || v.Active < t.m[oldest].Active) {
					oldest = k
				}
			}
			delete(t.m, oldest)
		}
		x = &Transfer{Key: linkKey(tok), ID: it.ID, Title: it.Title, TitleID: it.TitleID, Route: l.Route, User: l.User, Size: it.Size, Started: now}
		t.m[tok] = x
	}
	x.Requests++
	x.Open++
	x.Agent, x.LastReq, x.Active = agent, req, now
	return x
}

// active: the items consoles are reading now, or were a moment ago.
func (t *Transfers) active() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []string
	for _, x := range t.m {
		if x.Open > 0 || !x.Stopped && x.Got < x.Size && time.Now().Unix()-x.Active < 120 {
			out = append(out, x.ID)
		}
	}
	return out
}

func (t *Transfers) open() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 0
	for _, x := range t.m {
		n += x.Open
	}
	return n
}

// end reports whether the whole file has gone out by now.
func (t *Transfers) end(x *Transfer) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	x.Open--
	x.Active = time.Now().Unix()
	return x.Got >= x.Size
}

func (t *Transfers) add(x *Transfer, off, n int64) {
	if n <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now().Unix()
	x.Sent += n
	x.Active = now
	c := &x.ticks[now%int64(len(x.ticks))]
	if c.sec != now {
		c.sec, c.n = now, 0
	}
	c.n += n
	x.cover(off, off+n)
}

// Cancel stops what is going out for a link. user "" = anyone's (an admin).
func (t *Transfers) Cancel(key, user string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, x := range t.m {
		if x.Key == key && (user == "" || x.User == user) {
			x.Stopped = true
		}
	}
}

func (t *Transfers) stopped(x *Transfer) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return x.Stopped
}

// finish: the console says it has the whole thing (files it already had weren't sent).
func (t *Transfers) finish(x *Transfer) {
	t.mu.Lock()
	x.cover(0, x.Size)
	t.mu.Unlock()
}

// cover merges [a,b) into the sorted, disjoint spans.
func (x *Transfer) cover(a, b int64) {
	i := sort.Search(len(x.spans), func(i int) bool { return x.spans[i].b >= a })
	j := i
	for j < len(x.spans) && x.spans[j].a <= b {
		a, b = min(a, x.spans[j].a), max(b, x.spans[j].b)
		x.Got -= x.spans[j].b - x.spans[j].a
		j++
	}
	x.Got += b - a
	if j == i {
		x.spans = append(x.spans, span{})
		copy(x.spans[i+1:], x.spans[i:])
	} else {
		x.spans = append(x.spans[:i+1], x.spans[j:]...)
	}
	x.spans[i] = span{a, b}
}

// list: newest first; user "" = everyone's.
func (t *Transfers) list(user string) []Transfer {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now().Unix()
	out := make([]Transfer, 0, len(t.m))
	for _, x := range t.m {
		if x.Stopped || user != "" && x.User != user {
			continue
		}
		c := *x
		c.spans = nil
		for _, k := range x.ticks {
			if k.sec < now && k.sec >= now-5 { // whole seconds only
				c.Speed += k.n
			}
		}
		c.Speed /= 5
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Started != out[j].Started {
			return out[i].Started > out[j].Started
		}
		return out[i].Title < out[j].Title
	})
	return out
}
