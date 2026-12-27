package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type ServerSettings struct {
	AutoUpdate  bool   `json:"autoUpdate"`
	RTorrent    string `json:"rtorrent"`    // endpoint, "" = look for it, "off" = don't use it
	RescanMins  int    `json:"rescanMins"`  // 0 = only by hand
	LinkHours   int    `json:"linkHours"`   // how long an install link works
	LogRequests bool   `json:"logRequests"` // a line per download request
	LogKeepDays int    `json:"logKeepDays"`
	Backgrounds bool   `json:"backgrounds"` // large pictures from the packages on a game's panel
}

type SettingsStore struct {
	mu   sync.Mutex
	file string
	v    ServerSettings
}

func NewSettingsStore(dir string) *SettingsStore {
	st := &SettingsStore{file: filepath.Join(dir, "settings.json"),
		v: ServerSettings{AutoUpdate: true, RescanMins: 10, LinkHours: 24, LogRequests: true, LogKeepDays: 14, Backgrounds: true}}
	readJSONFile(st.file, &st.v)
	return st
}

func (st *SettingsStore) Get() ServerSettings {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.v
}

func (st *SettingsStore) Set(v ServerSettings) error {
	switch {
	case v.RescanMins < 0 || v.RescanMins > 1440:
		return errors.New("rescan: 0–1440 minutes")
	case v.LinkHours < 1 || v.LinkHours > 168:
		return errors.New("install links: 1–168 hours")
	case v.LogKeepDays < 1 || v.LogKeepDays > 3650:
		return errors.New("keep the logs 1–3650 days")
	}
	v.RTorrent = strings.TrimSpace(v.RTorrent)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.v = v
	return writeJSONFile(st.file, v)
}

// readJSONFile leaves v as it is when the file isn't there or can't be read.
func readJSONFile(path string, v any) {
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, v)
	}
}

func writeJSONFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func (s *Server) handleSettingsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.settings.Get())
}

// POST: only the fields sent change.
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	v := s.settings.Get()
	if !decodeJSON(w, r, &v) {
		return
	}
	if err := s.settings.Set(v); err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	s.torrents.forget()
	writeJSON(w, 200, s.settings.Get())
}
