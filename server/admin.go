package main

import (
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

func (s *Server) adminRoutes(mux *http.ServeMux) {
	ok := map[string]bool{"ok": true}
	done := func(w http.ResponseWriter, err error) {
		if err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, ok)
	}
	mux.HandleFunc("GET /api/admin/overview", s.adminOnly(s.handleOverview))
	mux.HandleFunc("GET /api/admin/settings", s.adminOnly(s.handleSettingsGet))
	mux.HandleFunc("POST /api/admin/settings", s.adminOnly(s.handleSettings))
	mux.HandleFunc("GET /api/admin/update", s.adminOnly(s.handleUpdateStatus))
	mux.HandleFunc("POST /api/admin/update/check", s.adminOnly(s.handleUpdateCheck))
	mux.HandleFunc("POST /api/admin/update/install", s.adminOnly(s.handleUpdateInstall))
	mux.HandleFunc("POST /api/admin/restart", s.adminOnly(s.handleRestart))

	mux.HandleFunc("POST /api/admin/rescan", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		s.scan()
		writeJSON(w, 200, ok)
	}))
	mux.HandleFunc("GET /api/admin/libraries", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		_, skipped, _ := s.libs.Snapshot()
		writeJSON(w, 200, map[string]any{"libraries": s.libs.List(), "skipped": skipped})
	}))
	mux.HandleFunc("POST /api/admin/libraries", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name, Path, Type string
		}
		if !decodeJSON(w, r, &b) {
			return
		}
		_, err := s.libs.Add(b.Name, b.Path, b.Type)
		if err == nil {
			s.scan()
		}
		done(w, err)
	}))
	mux.HandleFunc("POST /api/admin/libraries/{id}", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Type string }
		if !decodeJSON(w, r, &b) {
			return
		}
		err := s.libs.SetType(r.PathValue("id"), b.Type)
		if err == nil {
			s.scan()
		}
		done(w, err)
	}))
	mux.HandleFunc("DELETE /api/admin/libraries/{id}", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		err := s.libs.Remove(r.PathValue("id"))
		if err == nil {
			s.scan()
		}
		done(w, err)
	}))

	mux.HandleFunc("GET /api/admin/users", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"users": s.users.List(), "devices": s.devices.List("")})
	}))
	mux.HandleFunc("POST /api/admin/users", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name, Password string
			Admin          bool
		}
		if !decodeJSON(w, r, &b) {
			return
		}
		pw, err := s.users.Add(strings.TrimSpace(b.Name), b.Password, b.Admin)
		if err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		out := map[string]any{"ok": true}
		if b.Password == "" {
			out["password"] = pw // made up here: shown once
		}
		writeJSON(w, 200, out)
	}))
	// Any of: password ("" = make one up), admin, downloader, libraries (null = all).
	mux.HandleFunc("POST /api/admin/users/{name}", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		var b struct {
			Password     *string
			Admin        *bool
			Downloader   *bool
			AllLibraries *bool
			Libraries    *[]string
		}
		if !decodeJSON(w, r, &b) {
			return
		}
		out := map[string]any{"ok": true}
		var err error
		if b.Password != nil {
			var pw string
			if pw, err = s.users.SetPassword(name, *b.Password); err == nil && *b.Password == "" {
				out["password"] = pw
			}
		}
		if err == nil && b.Admin != nil {
			err = s.users.SetAdmin(name, *b.Admin)
		}
		if err == nil && b.Downloader != nil {
			err = s.users.SetDownloader(name, *b.Downloader)
		}
		if err == nil && b.AllLibraries != nil && *b.AllLibraries {
			err = s.users.SetLibraries(name, nil)
		} else if err == nil && b.Libraries != nil {
			err = s.users.SetLibraries(name, b.Libraries)
		}
		if err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, out)
	}))
	mux.HandleFunc("DELETE /api/admin/users/{name}", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if name == userOf(r) {
			httpErr(w, 400, "you can't delete yourself")
			return
		}
		err := s.users.Delete(name)
		if err == nil {
			s.devices.RemoveUser(name)
		}
		done(w, err)
	}))
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	items, skipped, scanned := s.libs.Snapshot()
	var bytes int64
	for _, it := range items {
		bytes += it.Size
	}
	consoles := 0
	for _, d := range s.devices.List("") {
		if d.Kind == "" {
			consoles++
		}
	}
	disks := []map[string]any{}
	for _, l := range s.libs.List() {
		if total, free, ok := diskUsage(l.Path); ok {
			disks = append(disks, map[string]any{"name": l.Name, "total": total, "free": free})
		}
	}
	writeJSON(w, 200, map[string]any{"version": version, "started": s.started.Unix(), "packages": len(items), "skipped": len(skipped),
		"bytes": bytes, "scanned": scanned.Unix(), "users": s.users.Count(), "consoles": consoles, "disks": disks,
		"update": s.updater.Status()})
}

func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	if !restartSupported() {
		httpErr(w, 400, "restarting from here isn't supported on this platform")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 202, map[string]bool{"ok": true})
	go func() {
		time.Sleep(300 * time.Millisecond)
		s.flushAll()
		if err := restartSelf(exe); err != nil {
			log.Printf("restart failed: %v", err)
		}
	}()
}
