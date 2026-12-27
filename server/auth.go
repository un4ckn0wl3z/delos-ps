package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cookieName     = "delosps"
	cookieNameHTTP = "delosps_h" // an http:// page may not replace the Secure cookie an https:// visit left
	sessionFor     = 30 * 24 * time.Hour
)

type ctxKey int

const (
	ctxUser ctxKey = iota
	ctxAdmin
)

func userOf(r *http.Request) string { v, _ := r.Context().Value(ctxUser).(string); return v }
func isAdmin(r *http.Request) bool  { v, _ := r.Context().Value(ctxAdmin).(bool); return v }

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		log.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeJSONMax(w, r, v, 16384)
}

func decodeJSONMax(w http.ResponseWriter, r *http.Request, v any, max int64) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, max)).Decode(v); err != nil {
		httpErr(w, 400, "bad request")
		return false
	}
	return true
}

// Guess locks a name out for a minute after ten wrong tries.
type Guess struct {
	mu sync.Mutex
	m  map[string]*guessCount
}

type guessCount struct {
	n     int
	until time.Time
}

func (g *Guess) locked(k string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.m[k]
	return c != nil && time.Now().Before(c.until)
}

func (g *Guess) wrong(k string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.m == nil || len(g.m) > 10000 {
		g.m = map[string]*guessCount{}
	}
	c := g.m[k]
	if c == nil {
		c = &guessCount{}
		g.m[k] = c
	}
	if c.n++; c.n >= 10 {
		c.n, c.until = 0, time.Now().Add(time.Minute)
	}
}

func secureReq(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) setSession(w http.ResponseWriter, r *http.Request, tok string, exp time.Time) {
	name, secure := cookieNameHTTP, false
	if secureReq(r) {
		name, secure = cookieName, true
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: tok, Path: "/", Expires: exp, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: secure})
}

func clearSession(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieNameHTTP, Path: "/", MaxAge: -1, HttpOnly: true})
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: secureReq(r)})
}

func (s *Server) sign(payload string) string {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte("delos-ps session v1\n" + payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *Server) makeToken(user string, gen int) (string, time.Time) {
	exp := time.Now().Add(sessionFor)
	p := base64.RawURLEncoding.EncodeToString([]byte(user + "|" + strconv.FormatInt(exp.Unix(), 10) + "|" + strconv.Itoa(gen)))
	return p + "." + s.sign(p), exp
}

func (s *Server) validToken(tok string) (user string, admin, ok bool) {
	payload, sig, _ := strings.Cut(tok, ".")
	if !hmac.Equal([]byte(sig), []byte(s.sign(payload))) {
		return "", false, false
	}
	raw, _ := base64.RawURLEncoding.DecodeString(payload)
	p := strings.Split(string(raw), "|")
	if len(p) != 3 {
		return "", false, false
	}
	exp, err1 := strconv.ParseInt(p[1], 10, 64)
	gen, err2 := strconv.Atoi(p[2])
	if err1 != nil || err2 != nil || time.Now().Unix() >= exp {
		return "", false, false
	}
	admin, ok = s.users.Valid(p[0], gen)
	return p[0], admin, ok
}

// auth takes a browser session, or a console's own key ("Authorization: Bearer ps_…").
// A console is never an admin, whoever it belongs to.
func (s *Server) auth(h http.HandlerFunc) http.HandlerFunc { return s.authAs(h, "ps_ pc_") }

// sessionOnly: people signed in on the web page, no keys.
func (s *Server) sessionOnly(h http.HandlerFunc) http.HandlerFunc { return s.authAs(h, "") }

// keyOnly: a console's key, never a browser's session.
func (s *Server) keyOnly(h http.HandlerFunc) http.HandlerFunc {
	return s.auth(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ps_") {
			httpErr(w, 403, "for consoles only")
			return
		}
		h(w, r)
	})
}

// pcToo: the web page, or the key of the Windows app ("pc_…").
func (s *Server) pcToo(h http.HandlerFunc) http.HandlerFunc { return s.authAs(h, "pc_") }

// browserToo: the web page, or the key of a browser's extension or userscript ("br_…"),
// which opens nothing but this. Only for users who may add downloads.
func (s *Server) browserToo(h http.HandlerFunc) http.HandlerFunc {
	return s.authAs(func(w http.ResponseWriter, r *http.Request) {
		if !s.users.IsDownloader(userOf(r)) {
			httpErr(w, 403, "you may not add downloads here, ask an admin")
			return
		}
		h(w, r)
	}, "br_")
}

func (s *Server) authAs(h http.HandlerFunc, keys string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var user string
		var admin, ok bool
		if key, given := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); given {
			from := "key " + clientAddr(r)
			if s.guess.locked(from) {
				httpErr(w, 429, "too many wrong keys, wait a minute")
				return
			}
			if user, ok = s.devices.User(key, r.UserAgent()); !ok {
				s.guess.wrong(from)
			}
			ok = ok && slices.Contains(strings.Fields(keys), key[:min(3, len(key))]) && s.users.Exists(user)
		} else {
			for _, c := range r.Cookies() {
				if (c.Name == cookieName || c.Name == cookieNameHTTP) && !ok {
					user, admin, ok = s.validToken(c.Value)
				}
			}
		}
		if !ok {
			httpErr(w, http.StatusUnauthorized, "not signed in")
			return
		}
		h(w, r.WithContext(context.WithValue(context.WithValue(r.Context(), ctxUser, user), ctxAdmin, admin)))
	}
}

func (s *Server) adminOnly(h http.HandlerFunc) http.HandlerFunc {
	h = auditAdmin(h)
	return s.sessionOnly(func(w http.ResponseWriter, r *http.Request) {
		if !isAdmin(r) {
			httpErr(w, http.StatusForbidden, "admin only")
			return
		}
		s.tls.Learn(r.Host)
		h(w, r)
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var b struct{ Username, Password string }
	if !decodeJSON(w, r, &b) {
		return
	}
	from := "login " + clientAddr(r)
	if s.guess.locked(from) {
		httpErr(w, 429, "too many wrong passwords, wait a minute")
		return
	}
	gen, ok := s.users.Authenticate(b.Username, b.Password)
	if !ok {
		s.guess.wrong(from)
		time.Sleep(time.Second)
		log.Printf("audit: failed sign-in as %q from %s", clip(b.Username, 64), clientAddr(r))
		httpErr(w, 401, "wrong username or password")
		return
	}
	tok, exp := s.makeToken(b.Username, gen)
	s.setSession(w, r, tok, exp)
	log.Printf("audit: %s signed in from %s", b.Username, clientAddr(r))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) handleOwnPassword(w http.ResponseWriter, r *http.Request) {
	var b struct{ Old, New string }
	if !decodeJSON(w, r, &b) {
		return
	}
	if _, ok := s.users.Authenticate(userOf(r), b.Old); !ok {
		time.Sleep(time.Second)
		httpErr(w, 403, "the current password is wrong")
		return
	}
	if len(b.New) < 6 {
		httpErr(w, 400, "password must be at least 6 characters")
		return
	}
	if _, err := s.users.SetPassword(userOf(r), b.New); err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	gen, _ := s.users.GenOf(userOf(r)) // other sessions end; this one goes on
	tok, exp := s.makeToken(userOf(r), gen)
	s.setSession(w, r, tok, exp)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
