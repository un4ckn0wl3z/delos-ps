package main

// ROM libraries: games for emulators. The system comes from the folder a file is in
// (named as RetroArch's and ES-DE's folders are, "snes" or "psx"), or from an extension
// only one system uses. A .cue, .gdi or .m3u and the files it names are one game.

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type System struct {
	ID, Name string
	Alias    []string // other folder names
	Ext      []string // what counts as a game in its folder; zip and 7z always do
	Own      []string // extensions nobody else uses
	Art      string   // libretro-thumbnails repository
	IGDB     []int    // platform numbers
}

func words(s string) []string { return strings.Fields(s) }

var systems = []System{
	{"nes", "NES", words("famicom fc"), words("nes unf unif"), words("nes unf unif"), "Nintendo_-_Nintendo_Entertainment_System", []int{18, 99}},
	{"fds", "Famicom Disk System", nil, words("fds"), words("fds"), "Nintendo_-_Family_Computer_Disk_System", []int{51, 99, 18}},
	{"snes", "SNES", words("sfc superfamicom supernintendo"), words("sfc smc fig swc bs"), words("sfc smc"), "Nintendo_-_Super_Nintendo_Entertainment_System", []int{19, 58}},
	{"n64", "Nintendo 64", words("nintendo64"), words("z64 n64 v64"), words("z64 n64 v64"), "Nintendo_-_Nintendo_64", []int{4}},
	{"gb", "Game Boy", words("gameboy"), words("gb"), words("gb"), "Nintendo_-_Game_Boy", []int{33}},
	{"gbc", "Game Boy Color", words("gameboycolor"), words("gbc gb"), words("gbc"), "Nintendo_-_Game_Boy_Color", []int{22, 33}},
	{"gba", "Game Boy Advance", words("gameboyadvance"), words("gba"), words("gba"), "Nintendo_-_Game_Boy_Advance", []int{24}},
	{"nds", "Nintendo DS", words("ds nintendods"), words("nds"), words("nds"), "Nintendo_-_Nintendo_DS", []int{20}},
	{"virtualboy", "Virtual Boy", words("vb"), words("vb vboy"), words("vb vboy"), "Nintendo_-_Virtual_Boy", []int{87}},
	{"pokemini", "Pokémon Mini", nil, words("min"), nil, "Nintendo_-_Pokemon_Mini", []int{166}},
	{"gc", "GameCube", words("gamecube ngc"), words("iso rvz gcz ciso gcm"), words("gcm gcz"), "Nintendo_-_GameCube", []int{21}},
	{"wii", "Wii", nil, words("iso rvz wbfs wia ciso wad"), words("wbfs"), "Nintendo_-_Wii", []int{5}},
	{"mastersystem", "Master System", words("sms markiii"), words("sms"), words("sms"), "Sega_-_Master_System_-_Mark_III", []int{64}},
	{"megadrive", "Mega Drive", words("genesis md segagenesis"), words("md gen smd bin"), words("gen smd"), "Sega_-_Mega_Drive_-_Genesis", []int{29}},
	{"segacd", "Sega CD", words("megacd"), words("chd cue m3u iso"), nil, "Sega_-_Mega-CD_-_Sega_CD", []int{78}},
	{"sega32x", "Sega 32X", words("32x"), words("32x"), words("32x"), "Sega_-_32X", []int{30}},
	{"gamegear", "Game Gear", words("gg"), words("gg"), words("gg"), "Sega_-_Game_Gear", []int{35}},
	{"sg-1000", "SG-1000", words("sg1000"), words("sg"), words("sg"), "Sega_-_SG-1000", []int{84}},
	{"saturn", "Saturn", words("segasaturn ss"), words("chd cue m3u ccd iso"), nil, "Sega_-_Saturn", []int{32}},
	{"dreamcast", "Dreamcast", words("dc"), words("chd gdi cdi m3u cue"), words("gdi cdi"), "Sega_-_Dreamcast", []int{23}},
	{"psx", "PlayStation", words("ps1 playstation ps"), words("m3u cue chd pbp iso ccd"), nil, "Sony_-_PlayStation", []int{7}},
	{"ps2", "PlayStation 2", words("playstation2"), words("iso chd cso cue m3u"), nil, "Sony_-_PlayStation_2", []int{8}},
	{"psp", "PSP", words("playstationportable"), words("iso cso chd pbp"), nil, "Sony_-_PlayStation_Portable", []int{38}},
	{"pcengine", "PC Engine", words("pce tg16 turbografx16"), words("pce"), words("pce"), "NEC_-_PC_Engine_-_TurboGrafx_16", []int{86}},
	{"pcenginecd", "PC Engine CD", words("tg-cd tgcd turbografxcd"), words("chd cue ccd m3u"), nil, "NEC_-_PC_Engine_CD_-_TurboGrafx-CD", []int{150, 86}},
	{"arcade", "Arcade", words("fbneo mame"), nil, nil, "FBNeo_-_Arcade_Games", []int{52}},
	{"neogeo", "Neo Geo", words("neogeoaes"), nil, nil, "FBNeo_-_Arcade_Games", []int{80, 79}},
	{"neogeocd", "Neo Geo CD", words("neocd"), words("chd cue"), nil, "SNK_-_Neo_Geo_CD", []int{136, 80}},
	{"ngp", "Neo Geo Pocket", words("ngpc neogeopocket"), words("ngp ngc"), words("ngp"), "SNK_-_Neo_Geo_Pocket_Color", []int{119, 120}},
	{"wonderswan", "WonderSwan", words("ws"), words("ws"), words("ws"), "Bandai_-_WonderSwan", []int{57}},
	{"wonderswancolor", "WonderSwan Color", words("wsc"), words("wsc ws"), words("wsc"), "Bandai_-_WonderSwan_Color", []int{123, 57}},
	{"atari2600", "Atari 2600", words("a2600"), words("a26 bin"), words("a26"), "Atari_-_2600", []int{59}},
	{"atari5200", "Atari 5200", words("a5200"), words("a52 bin"), words("a52"), "Atari_-_5200", []int{66}},
	{"atari7800", "Atari 7800", words("a7800"), words("a78 bin"), words("a78"), "Atari_-_7800", []int{60}},
	{"atarilynx", "Atari Lynx", words("lynx"), words("lnx"), words("lnx"), "Atari_-_Lynx", []int{61}},
	{"atarijaguar", "Atari Jaguar", words("jaguar"), words("j64 jag"), words("j64 jag"), "Atari_-_Jaguar", []int{62}},
	{"3do", "3DO", nil, words("iso chd cue"), nil, "The_3DO_Company_-_3DO", []int{50}},
	{"colecovision", "ColecoVision", words("coleco"), words("col"), words("col"), "Coleco_-_ColecoVision", []int{68}},
	{"intellivision", "Intellivision", nil, words("int bin"), words("int"), "Mattel_-_Intellivision", []int{67}},
	{"vectrex", "Vectrex", nil, words("vec"), words("vec"), "GCE_-_Vectrex", []int{70}},
	{"msx", "MSX", words("msx1 msx2"), words("rom mx1 mx2 dsk"), words("mx1 mx2"), "Microsoft_-_MSX", []int{27}},
	{"amiga", "Amiga", nil, words("adf ipf hdf lha"), words("adf ipf"), "Commodore_-_Amiga", []int{16}},
	{"c64", "Commodore 64", words("commodore64"), words("d64 t64 prg crt tap"), words("d64 t64 crt"), "Commodore_-_64", []int{15}},
	{"dos", "DOS", nil, words("dosz"), words("dosz"), "DOS", []int{13}},
}

var systemByName, systemByExt, systemByID = func() (n, e, id map[string]*System) {
	n, e, id = map[string]*System{}, map[string]*System{}, map[string]*System{}
	for i := range systems {
		s := &systems[i]
		id[s.ID] = s
		for _, a := range append([]string{s.ID, s.Art}, s.Alias...) {
			if _, taken := n[plainName(a)]; !taken {
				n[plainName(a)] = s
			}
		}
		for _, x := range s.Own {
			e[x] = s
		}
	}
	return
}()

func plainName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToLower(s))
}

// systemOf looks at the folders from the file upwards, then at the extension.
func systemOf(rel, libName string) *System {
	dir := filepath.ToSlash(filepath.Dir(rel))
	if dir != "." {
		parts := strings.Split(dir, "/")
		for i := len(parts) - 1; i >= 0; i-- {
			if s := systemByName[plainName(parts[i])]; s != nil {
				return s
			}
		}
	}
	if s := systemByName[plainName(libName)]; s != nil {
		return s
	}
	return systemByExt[extOf(rel)]
}

func extOf(p string) string { return strings.ToLower(strings.TrimPrefix(filepath.Ext(p), ".")) }

var (
	cueFileRe = regexp.MustCompile(`(?i)^\s*FILE\s+(?:"([^"]+)"|(\S+))`)
	gdiFileRe = regexp.MustCompile(`^\s*\d+\s+\d+\s+\d+\s+\d+\s+(?:"([^"]+)"|(\S+))`)
	tagRe     = regexp.MustCompile(`\s*[\(\[][^\)\]]*[\)\]]`)
	regionRe  = regexp.MustCompile(`\(([^)]*)\)`)
)

// partsOf: the files a .cue / .gdi / .m3u names, itself first. Only plain names of files
// beside it count.
func partsOf(dir, name string, depth int) ([]string, error) {
	out := []string{name}
	var re *regexp.Regexp
	switch extOf(name) {
	case "cue":
		re = cueFileRe
	case "gdi":
		re = gdiFileRe
	case "m3u":
	default:
		return out, nil
	}
	f, err := os.OpenInRoot(dir, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || st.Size() > 1<<20 {
		return nil, errors.New("its list of files can't be read")
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		part := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if re != nil {
			m := re.FindStringSubmatch(sc.Text())
			if m == nil {
				continue
			}
			part = m[1] + m[2]
		} else if part == "" || part[0] == '#' {
			continue
		}
		if part != filepath.Base(part) || strings.ContainsAny(part, `\/`) {
			return nil, errors.New("it names a file in another folder: " + clip(part, 80))
		}
		if _, err := os.Lstat(filepath.Join(dir, part)); err != nil {
			return nil, errors.New("a file it needs is missing: " + clip(part, 80))
		}
		if depth > 0 {
			more, err := partsOf(dir, part, depth-1)
			if err != nil {
				return nil, err
			}
			out = append(out, more...)
		} else {
			out = append(out, part)
		}
	}
	return out, sc.Err()
}

// scanROMs reads one ROM library.
func scanROMs(lib Library, skip func(rel string, err error)) []*Item {
	var out []*Item
	_ = filepath.WalkDir(lib.Path, func(dir string, d fs.DirEntry, err error) error {
		if err != nil {
			skip(dir, err)
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") && dir != lib.Path {
			return filepath.SkipDir
		}
		ents, err := os.ReadDir(dir)
		if err != nil {
			return nil
		}
		type game struct {
			name string
			sys  *System
		}
		var games []game
		for _, e := range ents {
			if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			rel, _ := filepath.Rel(lib.Path, filepath.Join(dir, e.Name()))
			ext := extOf(rel)
			sys := systemOf(rel, lib.Name)
			if sys != nil && (slices.Contains(sys.Ext, ext) || ext == "zip" || ext == "7z") {
				games = append(games, game{e.Name(), sys})
			} else if sys == nil && slices.Contains(words("iso chd cue m3u cso pbp zip 7z bin"), ext) {
				skip(rel, errors.New("which system is it for? put it in a folder named like psx, ps2 or snes"))
			}
		}
		// Lists first, longest reach first: what they name isn't a game of its own.
		rank := map[string]int{"m3u": 0, "cue": 1, "gdi": 1}
		slices.SortStableFunc(games, func(a, b game) int {
			ra, oka := rank[extOf(a.name)]
			rb, okb := rank[extOf(b.name)]
			if !oka {
				ra = 2
			}
			if !okb {
				rb = 2
			}
			return ra - rb
		})
		taken := map[string]bool{}
		for _, g := range games {
			if taken[g.name] {
				continue
			}
			rel, _ := filepath.Rel(lib.Path, filepath.Join(dir, g.name))
			parts, err := partsOf(dir, g.name, 1)
			if err != nil {
				skip(rel, err)
				continue
			}
			it := &Item{Library: lib.ID, File: rel, path: dir, system: g.sys}
			seen := map[string]bool{}
			for _, p := range parts {
				st, err := os.Lstat(filepath.Join(dir, p))
				if seen[p] || err != nil || !st.Mode().IsRegular() || !romNameOK(p) {
					if !seen[p] {
						skip(rel, errors.New("a file name in it can't be used: "+clip(p, 80)))
						it = nil
						break
					}
					continue
				}
				seen[p], taken[p] = true, true
				it.files = append(it.files, appFile{p, st.Size(), it.Size, st.ModTime().Unix()})
				it.Size += st.Size()
				it.Modified = max(it.Modified, st.ModTime().Unix())
				if sparse(st) {
					it.Warning = "sparse"
				}
			}
			if it == nil {
				continue
			}
			it.ID = itemID(lib.ID, filepath.Join(dir, g.name))
			it.Kind, it.Platform, it.TitleID = "rom", g.sys.Name, g.sys.ID
			it.Title, it.Version = romTitle(g.name)
			out = append(out, it)
		}
		return nil
	})
	return out
}

func romNameOK(n string) bool {
	return len(n) < 240 && !strings.ContainsFunc(n, func(r rune) bool { return r < 32 || r == 127 || r == '\\' || r == '/' || r == 0xfffd })
}

// romTitle: "Legend of X, The (USA) (Rev 1).sfc" -> "The Legend of X", "USA, Rev 1".
func romTitle(file string) (title, tags string) {
	base := strings.TrimSuffix(file, filepath.Ext(file))
	var t []string
	for _, m := range regionRe.FindAllStringSubmatch(base, -1) {
		t = append(t, m[1])
	}
	title = strings.TrimSpace(tagRe.ReplaceAllString(base, ""))
	if !strings.Contains(title, " ") {
		title = strings.TrimSpace(strings.ReplaceAll(title, "_", " "))
	}
	head, sub, _ := strings.Cut(title, " - ")
	for _, a := range []string{"The", "A", "An"} {
		if h, ok := strings.CutSuffix(head, ", "+a); ok {
			head = a + " " + h
		}
	}
	title = head
	if sub != "" {
		title += ": " + sub
	}
	if title == "" {
		title = base
	}
	return title, strings.Join(t, ", ")
}
