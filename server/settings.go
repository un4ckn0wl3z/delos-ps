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
	AutoUpdate     bool   `json:"autoUpdate"`
	RTorrent       string `json:"rtorrent"`    // endpoint, "" = look for it, "off" = don't use it
	RescanMins     int    `json:"rescanMins"`  // 0 = only by hand
	LinkHours      int    `json:"linkHours"`   // how long an install link works
	LogRequests    bool   `json:"logRequests"` // a line per download request
	LogKeepDays    int    `json:"logKeepDays"`
	RomArt         bool   `json:"romArt"`        // box art for ROMs from libretro-thumbnails
	IGDBID         string `json:"igdbId"`        // Twitch application, for IGDB
	IGDBSecret     string `json:"igdbSecret"`    // never sent to a browser
	TrashDays      int    `json:"trashDays"`     // the bin; 0 = none
	Unpack         bool   `json:"unpack"`        // archives that were downloaded
	UnpackDelete   bool   `json:"unpackDelete"`  // and then delete them
	CheckNew       bool   `json:"checkNew"`      // packages that were downloaded
	DiscordHook    string `json:"discordHook"`   // never sent to a browser
	TelegramToken  string `json:"telegramToken"` // never sent to a browser
	TelegramChat   string `json:"telegramChat"`
	NotifyDone     bool   `json:"notifyDone"`
	NotifyProblems bool   `json:"notifyProblems"`
	Backgrounds    bool   `json:"backgrounds"` // large pictures from the packages on a game's panel
}

type SettingsStore struct {
	mu   sync.Mutex
	file string
	v    ServerSettings
}

func NewSettingsStore(dir string) *SettingsStore {
	st := &SettingsStore{file: filepath.Join(dir, "settings.json"),
		v: ServerSettings{AutoUpdate: true, RescanMins: 10, LinkHours: 24, LogRequests: true, LogKeepDays: 14, Backgrounds: true, RomArt: true, TrashDays: 7, Unpack: true, CheckNew: true, NotifyDone: true, NotifyProblems: true}}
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
	if v.TrashDays < 0 || v.TrashDays > 365 {
		return errors.New("keep things in the bin 0–365 days")
	}
	v.RTorrent = strings.TrimSpace(v.RTorrent)
	v.TelegramChat = strings.TrimSpace(v.TelegramChat)
	if err := v.notifyOK(); err != nil {
		return err
	}
	v.IGDBID, v.IGDBSecret = strings.TrimSpace(v.IGDBID), strings.TrimSpace(v.IGDBSecret)
	if len(v.IGDBID) > 100 || len(v.IGDBSecret) > 100 {
		return errors.New("that is not a Twitch key")
	}
	if v.IGDBID == "" {
		v.IGDBSecret = ""
	}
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

// settingsView leaves the secret out and says whether there is one.
func (s *Server) settingsView() any {
	v := s.settings.Get()
	set, hook, bot := v.IGDBSecret != "", v.DiscordHook != "", v.TelegramToken != ""
	v.IGDBSecret, v.DiscordHook, v.TelegramToken = "", "", ""
	return struct {
		ServerSettings
		IGDBSet     bool `json:"igdbSet"`
		DiscordSet  bool `json:"discordSet"`
		TelegramSet bool `json:"telegramSet"`
	}{v, set, hook, bot}
}

func (s *Server) handleSettingsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.settingsView())
}

// POST: only the fields sent change.
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	v := s.settings.Get()
	old := v
	if !decodeJSON(w, r, &v) {
		return
	}
	// For the secret ones, empty keeps what is saved and "-" clears it.
	for _, x := range []struct {
		now *string
		was string
	}{{&v.IGDBSecret, old.IGDBSecret}, {&v.DiscordHook, old.DiscordHook}, {&v.TelegramToken, old.TelegramToken}} {
		if *x.now = strings.TrimSpace(*x.now); *x.now == "" {
			*x.now = x.was
		} else if *x.now == "-" {
			*x.now = ""
		}
	}
	if err := s.settings.Set(v); err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	s.torrents.forget()
	s.meta.Wake()
	writeJSON(w, 200, s.settingsView())
}
