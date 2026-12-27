package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// Links are signed, not stored, so they go on working after a server restart in the
// middle of a long install. A link opens one file, for one user, until it expires; it
// stops working when the user is removed or may no longer see the library.
//
//	<item>.<route>.<expiry, base36>.<user, base64url>.<signature>
type Link struct {
	Item, Route, User string
	Until             time.Time
}

type Signer struct{ secret []byte }

func (s Signer) mac(body string) string {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte("delos-ps link v1\n" + body))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])
}

func (s Signer) Make(l Link) string {
	body := strings.Join([]string{l.Item, l.Route, strconv.FormatInt(l.Until.Unix(), 36),
		base64.RawURLEncoding.EncodeToString([]byte(l.User))}, ".")
	return body + "." + s.mac(body)
}

func (s Signer) Check(tok string) (Link, bool) {
	p := strings.Split(tok, ".")
	if len(p) != 5 || !hmac.Equal([]byte(p[4]), []byte(s.mac(strings.Join(p[:4], ".")))) {
		return Link{}, false
	}
	exp, err := strconv.ParseInt(p[2], 36, 64)
	user, err2 := base64.RawURLEncoding.DecodeString(p[3])
	if err != nil || err2 != nil || time.Now().Unix() > exp {
		return Link{}, false
	}
	return Link{p[0], p[1], string(user), time.Unix(exp, 0)}, true
}

// linkKey names a link in lists and files without giving it away.
func linkKey(tok string) string { return hashKey(tok)[:24] }
