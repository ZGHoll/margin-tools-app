package main

// Cooldowns on other WoW accounts (12/25/2026): the game keeps addon data per WoW account, so a character on a second
// subscription never shows in the first one's Margin Tools. The addon keeps each character's cooldowns in its saved
// file (gold.cds, MarginCooldowns.lua); the app reads them from every account's file on this PC and writes them into
// the addon's folder as Accounts.lua, which the addon reads at login and /reload. Accounts are numbered 1, 2... in the
// folders' order, as savedLine numbers them; their folder names are never written down. Only names, times and icons:
// no gold, nothing else from the files. It stays on this PC.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	cdChars = 60 // characters per account, at most
	cdRows  = 40 // cooldowns per character, at most
)

type cooldown struct {
	Name    string
	ReadyAt int64
	Icon    string // a texture path, or a file id as digits; "" for none
}

// readCooldowns: gold.cds of one saved file, { "Name-Realm" = { key = cooldown } }. Anything that isn't right is left out.
func readCooldowns(text string) map[string]map[string]cooldown {
	loc := dbStart.FindStringIndex(text)
	if loc == nil {
		return nil
	}
	at := inTable(text, loc[1]-1, "gold")
	if at >= 0 {
		at = inTable(text, at, "cds")
	}
	if at < 0 {
		return nil
	}
	out := map[string]map[string]cooldown{}
	for _, ch := range entries(text, at) {
		if !ch.hasKey || ch.at >= len(text) || text[ch.at] != '{' || len(out) >= cdChars {
			continue
		}
		who := luaString(`"` + ch.key + `"`)
		if who == "" || utf8.RuneCountInString(who) > 80 {
			continue
		}
		rows := map[string]cooldown{}
		for _, r := range entries(text, ch.at) {
			if !r.hasKey || r.at >= len(text) || text[r.at] != '{' || len(rows) >= cdRows {
				continue
			}
			key := luaString(`"` + r.key + `"`)
			var c cooldown
			for _, e := range entries(text, r.at) {
				v := strings.TrimSpace(text[e.at:e.end])
				switch e.key {
				case "name":
					c.Name = luaString(v)
				case "readyAt":
					n, _ := strconv.ParseFloat(v, 64)
					c.ReadyAt = int64(n)
				case "icon":
					if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
						c.Icon = strconv.FormatInt(n, 10)
					} else if s := luaString(v); strings.HasPrefix(strings.ToLower(s), `interface\`) && len(s) <= 200 {
						c.Icon = s
					}
				}
			}
			if key != "" && len(key) <= 120 && c.ReadyAt > 0 && utf8.RuneCountInString(c.Name) <= 100 {
				rows[key] = c
			}
		}
		if len(rows) > 0 {
			out[who] = rows
		}
	}
	return out
}

var accountID = regexp.MustCompile(`^[a-z0-9]{8,32}$`)

// readAccountID: the made-up id the addon (2.0.6) gives each account's data (gold.acctId), so it can tell its own entry
// from another account's even when characters share a name; "" from older ones.
func readAccountID(text string) string {
	loc := dbStart.FindStringIndex(text)
	if loc == nil {
		return ""
	}
	at := inTable(text, loc[1]-1, "gold")
	if at < 0 {
		return ""
	}
	for _, e := range entries(text, at) {
		if e.key == "acctId" {
			if id := luaString(strings.TrimSpace(text[e.at:e.end])); accountID.MatchString(id) {
				return id
			}
		}
	}
	return ""
}

// luaQuote: s as a Lua string WoW reads back as written (letters past ASCII stay as they are).
func luaQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 32 || c == 127:
			fmt.Fprintf(&b, "\\%03d", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// accountsLua: the file the addon reads. files is every account's saved file, in order; cds and saved are by file.
// The same cooldowns always make the same file, so it's only written again when something changed.
func accountsLua(files []string, cds map[string]map[string]map[string]cooldown, saved map[string]int64, ids map[string]string) string {
	var b strings.Builder
	b.WriteString("-- Written by the Margin Tools app: cooldowns on this PC's other WoW accounts. Rewritten when they change.\n")
	// (app and files: so the addon can say what's missing when there's nothing to show, /margin cd check)
	fmt.Fprintf(&b, "MarginAccounts = { v = 1, app = %s, files = %d, list = {\n", luaQuote(appVersion), len(files))
	for i, f := range files {
		chars := cds[f]
		id := ""
		if ids[f] != "" {
			id = " id = " + luaQuote(ids[f]) + ","
		}
		fmt.Fprintf(&b, "  { n = %d,%s saved = %d, cds = {\n", i+1, id, saved[f])
		for _, who := range sortedKeys(chars) {
			fmt.Fprintf(&b, "    [%s] = {\n", luaQuote(who))
			rows := chars[who]
			for _, key := range sortedKeys(rows) {
				c := rows[key]
				fmt.Fprintf(&b, "      [%s] = { name = %s, readyAt = %d", luaQuote(key), luaQuote(c.Name), c.ReadyAt)
				if _, err := strconv.ParseInt(c.Icon, 10, 64); err == nil {
					fmt.Fprintf(&b, ", icon = %s", c.Icon)
				} else if c.Icon != "" {
					fmt.Fprintf(&b, ", icon = %s", luaQuote(c.Icon))
				}
				b.WriteString(" },\n")
			}
			b.WriteString("    },\n")
		}
		b.WriteString("  } },\n")
	}
	b.WriteString("} }\n")
	return b.String()
}

func (a *app) keepCooldowns(path, text string) {
	c, id := readCooldowns(text), readAccountID(text)
	var at int64
	if st, err := os.Stat(path); err == nil {
		at = st.ModTime().Unix()
	}
	a.mu.Lock()
	if a.cds == nil {
		a.cds, a.cdSaved, a.cdIDs = map[string]map[string]map[string]cooldown{}, map[string]int64{}, map[string]string{}
	}
	a.cds[path], a.cdSaved[path], a.cdIDs[path] = c, at, id
	a.mu.Unlock()
}

const cantShare = "Couldn't write Accounts.lua in the addon folder: "

// shareCooldowns writes Accounts.lua when what it should say differs from what's there: after a save, and after an
// addon update took the file away. Nothing before Start is clicked the first time, or before every file has been read
// once. The addon ships an empty one (from 2.0.5): the game only loads files that were there when it started, so the
// app only ever changes what's in it and a /reload then reads it.
func (a *app) shareCooldowns(wow string) {
	a.s.mu.Lock()
	started := a.s.Started
	a.s.mu.Unlock()
	if !started {
		return
	}
	files := savedFiles(wow)
	dir := addonDir(wow)
	if addonVersion(wow) == "" {
		return
	}
	out := filepath.Join(dir, "Accounts.lua")
	a.mu.Lock()
	if !a.cdsRead {
		a.mu.Unlock()
		return
	}
	var missed []string // one that couldn't be read when the app started: tried again here, or its characters would stay away
	for _, f := range files {
		if _, ok := a.cds[f]; !ok {
			missed = append(missed, f)
		}
	}
	a.mu.Unlock()
	for _, f := range missed {
		if b, err := os.ReadFile(f); err == nil {
			a.keepCooldowns(f, string(b))
		}
	}
	a.mu.Lock()
	text := accountsLua(files, a.cds, a.cdSaved, a.cdIDs)
	a.mu.Unlock()
	if have, err := os.ReadFile(out); err != nil || string(have) != text {
		if err := writeFile(out, []byte(text)); err != nil {
			a.s.mu.Lock()
			said := strings.HasPrefix(a.s.Problem, cantShare)
			a.s.mu.Unlock()
			if !said { // (tried again every 5 seconds: said once)
				a.problem(cantShare + err.Error())
			}
			return
		}
	}
	// it's right now: written here, or it already was (a retry, the start-up read)
	a.s.mu.Lock()
	said := strings.HasPrefix(a.s.Problem, cantShare)
	a.s.mu.Unlock()
	if said {
		a.ok()
	}
}
