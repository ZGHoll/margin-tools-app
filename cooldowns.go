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
func accountsLua(files []string, cds map[string]map[string]map[string]cooldown, saved map[string]int64) string {
	var b strings.Builder
	b.WriteString("-- Written by the Margin Tools app: cooldowns on this PC's other WoW accounts. Rewritten when they change.\n")
	b.WriteString("MarginAccounts = { v = 1, list = {\n")
	for i, f := range files {
		chars := cds[f]
		fmt.Fprintf(&b, "  { n = %d, saved = %d, cds = {\n", i+1, saved[f])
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
	c := readCooldowns(text)
	var at int64
	if st, err := os.Stat(path); err == nil {
		at = st.ModTime().Unix()
	}
	a.mu.Lock()
	if a.cds == nil {
		a.cds, a.cdSaved = map[string]map[string]map[string]cooldown{}, map[string]int64{}
	}
	a.cds[path], a.cdSaved[path] = c, at
	a.mu.Unlock()
}

// noAccounts is the file as the addon ships it (from 2.0.5), word for word. The game only loads files that were there
// when it started, so the addon ships one and the app only ever changes what's in it: a /reload then reads it.
const noAccounts = "-- Written by the Margin Tools app: cooldowns on this PC's other WoW accounts. Rewritten when they change.\nMarginAccounts = { v = 1, list = {} }\n"

// shareCooldowns writes Accounts.lua when what it should say differs from what's there: after a save, and after an
// addon update took the file away. Nothing before every file
// has been read once. With one account it's the empty file the addon ships.
func (a *app) shareCooldowns(wow string) {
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
	text := noAccounts // one account: none to show, and no stale characters left from a folder that went away
	if len(files) >= 2 {
		text = accountsLua(files, a.cds, a.cdSaved)
	}
	a.mu.Unlock()
	if have, err := os.ReadFile(out); err == nil && string(have) == text {
		return
	}
	writeFile(out, []byte(text))
}
