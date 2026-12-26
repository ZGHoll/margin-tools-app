package main

// Your big drops, for the Looted tab: the addon keeps them in its saved file (gold.drops, MarginDrops.lua) and the app
// shows the last 7 days. They stay on this PC: trimFile leaves them out of every upload, and state.json doesn't keep them.

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	dropDays = 7 * 24 * time.Hour
	dropRows = 30
)

type drop struct {
	At      int64 // unix seconds
	Name    string
	Quality int
	BoE     bool
	Copper  int64 // what it brings after the auction house's cut; 0: no price
}

type dropRow struct {
	When    string `json:"when"`
	Name    string `json:"name"`
	Quality int    `json:"q"`
	BoE     bool   `json:"boe"`
	Price   string `json:"price"`
}

// luaString: the text of a quoted Lua string as WoW writes it.
func luaString(s string) string {
	if len(s) < 2 || (s[0] != '"' && s[0] != '\'') {
		return ""
	}
	s = s[1 : len(s)-1]
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		n := i
		for n < len(s) && n < i+3 && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		if n > i { // \195\169: a letter's bytes
			if c, err := strconv.Atoi(s[i:n]); err == nil && c < 256 {
				b.WriteByte(byte(c))
			}
			i = n - 1
		} else if s[i] == 'n' {
			b.WriteByte(' ')
		} else {
			b.WriteByte(s[i])
		}
	}
	return strings.ToValidUTF8(b.String(), "")
}

// inTable: the entry called key in the table whose "{" is at open, as the place of its own "{" (-1: none).
func inTable(text string, open int, key string) int {
	for _, e := range entries(text, open) {
		if e.hasKey && e.key == key && e.at < len(text) && text[e.at] == '{' {
			return e.at
		}
	}
	return -1
}

// readDrops: what the addon kept in this saved file. Anything that isn't right is left out.
func readDrops(text string) []drop {
	loc := dbStart.FindStringIndex(text)
	if loc == nil {
		return nil
	}
	at := inTable(text, loc[1]-1, "gold")
	if at >= 0 {
		at = inTable(text, at, "drops")
	}
	if at < 0 {
		return nil
	}
	var out []drop
	for _, row := range entries(text, at) {
		if row.at >= len(text) || text[row.at] != '{' {
			continue
		}
		var d drop
		for _, e := range entries(text, row.at) {
			v := strings.TrimSpace(text[e.at:e.end])
			n, _ := strconv.ParseFloat(v, 64)
			switch e.key {
			case "t":
				d.At = int64(n)
			case "n":
				d.Name = luaString(v)
			case "q":
				d.Quality = int(n)
			case "b":
				d.BoE = n == 1
			case "v":
				d.Copper = int64(n)
			}
		}
		if d.At > 0 && d.Name != "" && utf8.RuneCountInString(d.Name) <= 100 {
			out = append(out, d)
		}
	}
	return out
}

// goldText: "about 1,350g", "about 40s" under a gold, "" without a price.
func goldText(c int64) string {
	switch {
	case c >= 10000:
		s := strconv.FormatInt((c+5000)/10000, 10)
		for i := len(s) - 3; i > 0; i -= 3 {
			s = s[:i] + "," + s[i:]
		}
		return "about " + s + "g"
	case c >= 100:
		return fmt.Sprintf("about %ds", c/100)
	}
	return ""
}

// lootRows: the last 7 days from every account on this PC, newest first. Today's show the time, older ones the date.
func lootRows(files map[string][]drop, now time.Time) []dropRow {
	var all []drop
	for _, f := range files {
		for _, d := range f {
			if age := now.Sub(time.Unix(d.At, 0)); age < dropDays && age > -24*time.Hour {
				all = append(all, d)
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].At > all[j].At })
	if len(all) > dropRows {
		all = all[:dropRows]
	}
	y, mo, day := now.Date()
	out := []dropRow{}
	for _, d := range all {
		t := time.Unix(d.At, 0).In(now.Location())
		when := t.Format("01/02")
		if ty, tm, td := t.Date(); ty == y && tm == mo && td == day {
			when = t.Format("3:04 PM")
		}
		out = append(out, dropRow{When: when, Name: d.Name, Quality: d.Quality, BoE: d.BoE, Price: goldText(d.Copper)})
	}
	return out
}

func (a *app) keepDrops(path, text string) {
	d := readDrops(text)
	a.mu.Lock()
	if a.drops == nil {
		a.drops = map[string][]drop{}
	}
	a.drops[path] = d
	a.mu.Unlock()
}

// loadDrops reads every account's file once: when the app starts, and after another WoW folder is picked. From then on
// checkFile does it at each save.
func (a *app) loadDrops() {
	defer stopped()
	a.s.mu.Lock()
	wow := a.s.Wow
	a.s.mu.Unlock()
	a.mu.Lock()
	a.drops, a.cds, a.cdSaved, a.cdIDs, a.cdsRead = nil, nil, nil, nil, false
	a.mu.Unlock()
	for _, f := range savedFiles(wow) {
		if b, err := os.ReadFile(f); err == nil {
			a.keepDrops(f, string(b))
			a.keepCooldowns(f, string(b))
		}
	}
	a.mu.Lock()
	a.cdsRead = true
	a.mu.Unlock()
	a.shareCooldowns(wow)
	a.changed()
}
