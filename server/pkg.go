package main

// Reads what a .pkg says about itself. Only the headers and two small entries
// (param.sfo / param.json) are read; the pictures are only located, never the game data.
//
//	PS4: a "\x7FCNT" container at offset 0 (big-endian).
//	PS5: a "\x7FFIH" header (little-endian) that points to a "\x7FCNT" container.

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const (
	entryParamSFO  = 0x1000
	entryPic1      = 0x1006 // the picture shown while a PS4 game starts
	entryIcon0     = 0x1200
	entryPic0      = 0x1220 // the background on the home screen
	entryParamJSON = 0x2000

	maxEntries   = 4096
	maxParamSize = 4 << 20
	maxIconSize  = 16 << 20
	maxPicSize   = 40 << 20 // a PS5 background is a 4K PNG
)

// PkgInfo is what the library shows for one file.
type PkgInfo struct {
	Platform  string `json:"platform"` // "PS4" | "PS5"
	Kind      string `json:"kind"`     // "game" | "patch" | "dlc" | "other"
	ContentID string `json:"content_id"`
	TitleID   string `json:"title_id"`
	Title     string `json:"title"`
	Version   string `json:"version"`

	iconOff, iconSize int64
	picOff, picSize   int64
	wantSize          int64 // size the header records, 0 if unknown
}

var titleIDRe = regexp.MustCompile(`[A-Z]{4}[0-9]{5}`)

func readAt(r io.ReaderAt, off int64, n int) ([]byte, error) {
	b := make([]byte, n)
	m, err := r.ReadAt(b, off)
	if m == n {
		return b, nil
	}
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	return nil, err
}

func parsePkg(r io.ReaderAt, size int64) (*PkgInfo, error) {
	head, err := readAt(r, 0, 0x100)
	if err != nil {
		return nil, errors.New("file too short")
	}
	info := &PkgInfo{Platform: "PS4"}
	var base int64
	switch string(head[:4]) {
	case "\x7fCNT":
	case "\x7fFIH":
		info.Platform = "PS5"
		off := binary.LittleEndian.Uint64(head[0x58:])
		if off == 0 || off >= uint64(size) {
			return nil, errors.New("PS5 header points outside the file (incomplete?)")
		}
		base = int64(off)
	default:
		return nil, errors.New("not a pkg (wrong magic, or not downloaded yet)")
	}

	h, err := readAt(r, base, 0x480)
	if err != nil {
		return nil, errors.New("container header cut short")
	}
	be32 := func(o int) uint32 { return binary.BigEndian.Uint32(h[o:]) }
	if string(h[:4]) != "\x7fCNT" {
		return nil, errors.New("no container where the header says (incomplete?)")
	}
	info.ContentID = cString(h[0x40:0x70])
	if len(info.ContentID) >= 16 {
		info.TitleID = titleIDRe.FindString(info.ContentID[7:])
	}
	ctype, flags := be32(0x74), be32(0x78)
	switch ctype {
	case 0x1b, 0x1c, 0x21, 0x22:
		info.Kind = "dlc"
	case 0x1e:
		info.Kind = "patch"
	case 0x1a, 0x20:
		info.Kind = "game"
		if flags&0x60100000 != 0 {
			info.Kind = "patch"
		}
	default:
		info.Kind = "other"
	}
	if info.Platform == "PS4" {
		if s := binary.BigEndian.Uint64(h[0x430:]); s > 0 && s < 1<<43 {
			info.wantSize = int64(s)
		}
	}

	count, table := int(be32(0x10)), int64(be32(0x18))
	if count <= 0 || count > maxEntries {
		return nil, fmt.Errorf("implausible entry count %d", count)
	}
	tb, err := readAt(r, base+table, count*0x20)
	if err != nil {
		return nil, errors.New("entry table cut short")
	}
	wantPic := uint32(entryPic1) // the other one will do when it's missing
	if info.Platform == "PS5" {
		wantPic = entryPic0
	}
	for i := 0; i < count; i++ {
		e := tb[i*0x20:]
		id := binary.BigEndian.Uint32(e)
		encrypted := binary.BigEndian.Uint32(e[8:])&0x80000000 != 0
		off := base + int64(binary.BigEndian.Uint32(e[16:]))
		n := int64(binary.BigEndian.Uint32(e[20:]))
		if encrypted || n <= 0 || off+n > size {
			continue
		}
		switch id {
		case entryPic0, entryPic1:
			if n <= maxPicSize && (id == wantPic || info.picSize == 0) {
				info.picOff, info.picSize = off, n
			}
		case entryIcon0:
			if n <= maxIconSize {
				info.iconOff, info.iconSize = off, n
			}
		case entryParamSFO, entryParamJSON:
			if n > maxParamSize {
				continue
			}
			b, err := readAt(r, off, int(n))
			if err != nil {
				continue
			}
			if id == entryParamSFO {
				info.applySFO(parseSFO(b))
			} else {
				info.applyJSON(b)
			}
		}
	}
	if info.Title == "" {
		info.Title = info.TitleID
	}
	return info, nil
}

func (p *PkgInfo) applySFO(m map[string]string) {
	p.Title = m["TITLE"]
	if m["TITLE_ID"] != "" {
		p.TitleID = m["TITLE_ID"]
	}
	p.Version = m["APP_VER"]
	if p.Version == "" {
		p.Version = m["VERSION"]
	}
	if p.Kind == "game" || p.Kind == "other" {
		switch c := m["CATEGORY"]; {
		case strings.HasPrefix(c, "gp"):
			p.Kind = "patch"
		case c == "ac":
			p.Kind = "dlc"
		case strings.HasPrefix(c, "gd"):
			p.Kind = "game"
		}
	}
}

func (p *PkgInfo) applyJSON(b []byte) {
	b = []byte(strings.TrimRight(string(b), "\x00"))
	var j struct {
		TitleID        string                     `json:"titleId"`
		TitleName      string                     `json:"titleName"`
		ContentVersion string                     `json:"contentVersion"`
		MasterVersion  string                     `json:"masterVersion"`
		Localized      map[string]json.RawMessage `json:"localizedParameters"`
	}
	if json.Unmarshal(b, &j) != nil {
		return
	}
	if j.TitleID != "" {
		p.TitleID = j.TitleID
	}
	p.Version = j.ContentVersion
	if p.Version == "" {
		p.Version = j.MasterVersion
	}
	name := func(lang string) string {
		var l struct {
			TitleName string `json:"titleName"`
		}
		_ = json.Unmarshal(j.Localized[lang], &l)
		return l.TitleName
	}
	var def string
	_ = json.Unmarshal(j.Localized["defaultLanguage"], &def)
	for _, n := range []string{name("en-US"), name(def), j.TitleName} {
		if n != "" {
			p.Title = n
			return
		}
	}
}

// parseSFO reads the string values of a param.sfo.
func parseSFO(b []byte) map[string]string {
	out := map[string]string{}
	if len(b) < 0x14 || string(b[:4]) != "\x00PSF" {
		return out
	}
	le := binary.LittleEndian
	keys, data, n := uint64(le.Uint32(b[8:])), uint64(le.Uint32(b[12:])), uint64(le.Uint32(b[16:]))
	size := uint64(len(b))
	for i := uint64(0); i < n && 0x14+(i+1)*16 <= size; i++ {
		e := b[0x14+i*16:]
		k := keys + uint64(le.Uint16(e))
		format := le.Uint16(e[2:])
		l, d := uint64(le.Uint32(e[4:])), data+uint64(le.Uint32(e[12:]))
		if k >= size || d+l > size || (format != 0x0204 && format != 0x0004) {
			continue
		}
		out[cString(b[k:])] = cString(b[d : d+l])
	}
	return out
}

func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			b = b[:i]
			break
		}
	}
	return strings.ToValidUTF8(string(b), "")
}
