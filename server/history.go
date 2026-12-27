package main

import (
	"path/filepath"
	"sync"
	"time"
)

// Install is one time somebody asked a console to install something.
type Install struct {
	T        int64  `json:"t"`
	User     string `json:"user"`
	Console  string `json:"console"`
	Title    string `json:"title"`
	TitleID  string `json:"title_id"`
	Kind     string `json:"kind"`
	Version  string `json:"version"`
	Route    string `json:"route"`
	Size     int64  `json:"size"`
	Finished int64  `json:"finished"` // every byte has gone out; 0 = not (yet)

	Cancelled bool `json:"cancelled,omitempty"` // its link no longer works

	Tok string `json:"tok"` // a hash of the link, to match its transfer
}

const maxHistory = 500

type History struct {
	mu   sync.Mutex
	file string
	list []Install // oldest first

	onFinish func(Install)
}

func NewHistory(dir string) *History {
	h := &History{file: filepath.Join(dir, "history.json")}
	readJSONFile(h.file, &h.list)
	return h
}

func (h *History) Add(x Install) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.list = append(h.list, x)
	if n := len(h.list) - maxHistory; n > 0 {
		h.list = append([]Install{}, h.list[n:]...)
	}
	_ = writeJSONFile(h.file, h.list)
}

func (h *History) Finish(tok string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.list {
		if h.list[i].Tok == tok && h.list[i].Finished == 0 {
			h.list[i].Finished = time.Now().Unix()
			_ = writeJSONFile(h.file, h.list)
			if h.onFinish != nil {
				h.onFinish(h.list[i])
			}
		}
	}
}

// Cancel ends an install's link for good. user "" = anyone's (an admin).
func (h *History) Cancel(key, user string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.list {
		if x := &h.list[i]; x.Tok == key && (user == "" || x.User == user) {
			x.Cancelled = true
			_ = writeJSONFile(h.file, h.list)
			return true
		}
	}
	return false
}

func (h *History) IsCancelled(key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := len(h.list) - 1; i >= 0; i-- {
		if h.list[i].Tok == key {
			return h.list[i].Cancelled
		}
	}
	return false
}

// List: newest first; user "" = everyone's.
func (h *History) List(user string) []Install {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []Install{}
	for i := len(h.list) - 1; i >= 0; i-- {
		if x := h.list[i]; user == "" || x.User == user {
			x.Tok = ""
			out = append(out, x)
		}
	}
	return out
}
