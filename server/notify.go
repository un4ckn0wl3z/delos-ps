package main

// Messages to Discord or Telegram when something is done or went wrong.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Notifier struct {
	s     *Server
	queue chan string
	http  *http.Client
}

func NewNotifier(s *Server) *Notifier {
	return &Notifier{s: s, queue: make(chan string, 200), http: &http.Client{Timeout: 20 * time.Second}}
}

var (
	discordRe  = regexp.MustCompile(`^https://(ptb\.|canary\.)?discord(app)?\.com/api/webhooks/[0-9]+/[A-Za-z0-9_-]+$`)
	telegramRe = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]{30,}$`)
	chatRe     = regexp.MustCompile(`^(-?[0-9]+|@[A-Za-z0-9_]+)$`)
)

func (v ServerSettings) notifyOK() error {
	switch {
	case v.DiscordHook != "" && !discordRe.MatchString(v.DiscordHook) && envOr("DELOSPS_NOTIFY_ANY", "") == "": // env: tests only
		return errors.New("that is not a Discord webhook address")
	case v.TelegramToken != "" && !telegramRe.MatchString(v.TelegramToken):
		return errors.New("that is not a Telegram bot token")
	case v.TelegramChat != "" && !chatRe.MatchString(v.TelegramChat):
		return errors.New("the Telegram chat is a number, or a channel's @name")
	}
	return nil
}

func (n *Notifier) on() bool {
	v := n.s.settings.Get()
	return v.DiscordHook != "" || v.TelegramToken != "" && v.TelegramChat != ""
}

func (n *Notifier) say(text string) {
	if !n.on() {
		return
	}
	select {
	case n.queue <- text:
	default: // the sites don't answer; the log has it all
	}
}

func (n *Notifier) Done(text string) {
	if n.s.settings.Get().NotifyDone {
		n.say("✅ " + text)
	}
}

func (n *Notifier) Problem(text string) {
	if n.s.settings.Get().NotifyProblems {
		n.say("⚠️ " + text)
	}
}

func (n *Notifier) Loop() {
	for text := range n.queue {
		if err := n.send(text); err != nil {
			log.Printf("notify: %v", err)
		}
	}
}

func (n *Notifier) send(text string) error {
	v := n.s.settings.Get()
	var errs []error
	if v.DiscordHook != "" {
		if err := n.post(v.DiscordHook, map[string]any{"username": "Delos PS", "content": clip(text, 1900), "allowed_mentions": map[string]any{"parse": []string{}}}); err != nil {
			errs = append(errs, fmt.Errorf("Discord: %w", err))
		}
	}
	if v.TelegramToken != "" && v.TelegramChat != "" {
		if err := n.post(envOr("DELOSPS_TELEGRAM_URL", "https://api.telegram.org")+"/bot"+v.TelegramToken+"/sendMessage", map[string]any{"chat_id": v.TelegramChat, "text": clip(text, 4000)}); err != nil {
			errs = append(errs, fmt.Errorf("Telegram: %w", err))
		}
	}
	return errors.Join(errs...)
}

func (n *Notifier) post(to string, body any) error {
	b, _ := json.Marshal(body)
	for try := 0; ; try++ {
		resp, err := n.http.Post(to, "application/json", bytes.NewReader(b))
		if err != nil {
			var u *url.Error
			if errors.As(err, &u) {
				err = u.Err // the address holds the key
			}
			return err
		}
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
		resp.Body.Close()
		if resp.StatusCode < 300 {
			return nil
		}
		if resp.StatusCode == 429 && try < 3 {
			wait, _ := strconv.ParseFloat(resp.Header.Get("Retry-After"), 64)
			time.Sleep(time.Duration(min(max(wait, 1), 60) * float64(time.Second)))
			continue
		}
		var e struct{ Description, Message string }
		_ = json.Unmarshal(msg, &e)
		return fmt.Errorf("it answered %s %s", resp.Status, clip(e.Description+e.Message, 200))
	}
}

// watchTorrents tells when one in a library is complete.
func (n *Notifier) watchTorrents() {
	var had map[string]bool
	for range time.Tick(30 * time.Second) {
		if !n.on() {
			had = nil
			continue
		}
		list, err := n.s.torrents.List()
		if err != nil {
			continue
		}
		now := map[string]bool{}
		for _, t := range list {
			now[t.Hash] = t.Complete
			if had == nil || !t.Complete || had[t.Hash] {
				continue
			}
			for _, l := range n.s.libs.List() {
				if p := t.dataPath(); p != "" && under(l.Path, p) {
					n.Done("The torrent “" + t.Name + "” is complete, in " + l.Name + ".")
					break
				}
			}
		}
		had = now
	}
}

func (s *Server) notifyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/notify/test", s.adminOnly(func(w http.ResponseWriter, r *http.Request) {
		if !s.notifier.on() {
			httpErr(w, 400, "save a Discord webhook or a Telegram bot first")
			return
		}
		if err := s.notifier.send("👋 Delos PS can reach you here."); err != nil {
			httpErr(w, 502, strings.ReplaceAll(err.Error(), "\n", "; "))
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
}
