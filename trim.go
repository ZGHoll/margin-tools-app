package main

// trimFile: only what Margin reads leaves the PC. A port of trimFile in site/sync.js (keep the two the same:
// trim_test.go checks this against the site's own output). WoW writes SavedVariables one entry per line; this walks
// the Lua table properly anyway (strings, escapes, -- comments), so a brace inside a string can't throw it off.

import (
	"regexp"
	"strings"
)

var trimTop = map[string]bool{"items": true, "skills": true, "scanned": true, "build": true, "version": true,
	"disenchant": true, "errors": true, "usage": true, "ahSeen": true}
var trimGold = map[string]bool{"nodes": true, "skins": true, "legs": true, "runs": true, "sales": true, "ahSeen": true, "board": true}

type entry struct {
	key            string
	hasKey         bool
	start, at, end int
}

func skipString(t string, i int) int {
	q := t[i]
	for i++; i < len(t); i++ {
		c := t[i]
		if c == '\\' {
			i++
			continue
		}
		if c == q || c == '\n' {
			return i + 1
		}
	}
	return len(t)
}

func skipGap(t string, i int) int {
	for i < len(t) {
		c := t[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',' || c == ';' {
			i++
			continue
		}
		if c == '-' && i+1 < len(t) && t[i+1] == '-' {
			e := strings.IndexByte(t[i:], '\n')
			if e == -1 {
				i = len(t)
			} else {
				i += e + 1
			}
			continue
		}
		break
	}
	return i
}

func valueEnd(t string, i int) int {
	if i >= len(t) {
		return len(t)
	}
	c := t[i]
	if c == '"' || c == '\'' {
		return skipString(t, i)
	}
	if c == '{' {
		depth := 0
		for i < len(t) {
			c = t[i]
			if c == '"' || c == '\'' {
				i = skipString(t, i)
				continue
			}
			if c == '-' && i+1 < len(t) && t[i+1] == '-' {
				e := strings.IndexByte(t[i:], '\n')
				if e == -1 {
					i = len(t)
				} else {
					i += e
				}
				continue
			}
			if c == '{' {
				depth++
			} else if c == '}' {
				depth--
				if depth == 0 {
					return i + 1
				}
			}
			i++
		}
		return len(t)
	}
	j := i
	for j < len(t) && t[j] != ',' && t[j] != ';' && t[j] != '\n' && t[j] != '}' {
		j++
	}
	if j < i+1 {
		return i + 1
	}
	return j
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// entries of the table whose "{" is at open.
func entries(t string, open int) []entry {
	var out []entry
	i := open + 1
	for {
		i = skipGap(t, i)
		if i >= len(t) || t[i] == '}' {
			break
		}
		e := entry{start: i}
		if t[i] == '[' {
			j := i + 1
			for j < len(t) && t[j] == ' ' {
				j++
			}
			if j < len(t) && t[j] == '"' {
				k := skipString(t, j)
				e.key, e.hasKey = t[j+1:k-1], true
				j = k
			}
			cl := strings.IndexByte(t[j:], ']')
			if cl == -1 {
				break
			}
			cl += j
			if !e.hasKey {
				e.key, e.hasKey = strings.TrimSpace(t[j:cl]), true
			}
			k := cl + 1
			for k < len(t) && isSpace(t[k]) {
				k++
			}
			if k >= len(t) || t[k] != '=' {
				break
			}
			k++
			for k < len(t) && isSpace(t[k]) {
				k++
			}
			i = k
		}
		e.at = i
		e.end = valueEnd(t, i)
		out = append(out, e)
		i = e.end
	}
	return out
}

var dbStart = regexp.MustCompile(`MarginScannerDB\s*=\s*\{`)
var falseRe = regexp.MustCompile(`^false\b`)
var clsRe = regexp.MustCompile(`\["cls"\]\s*=\s*"[A-Z]*",?`)

func trimFile(text string) (string, bool) {
	loc := dbStart.FindStringIndex(text)
	if loc == nil {
		return "", false
	}
	out := []string{"MarginScannerDB = {"}
	top := entries(text, loc[1]-1)
	var gold []entry
	haveGold := false
	for _, e := range top {
		if e.hasKey && e.key == "gold" && e.at < len(text) && text[e.at] == '{' {
			gold, haveGold = entries(text, e.at), true
		}
	}
	// "Share with Margin" off (gold.nodeLog / recordClass = false): what was saved before stays home too
	off := func(k string) bool {
		for _, x := range gold {
			if x.hasKey && x.key == k && falseRe.MatchString(strings.TrimSpace(text[x.at:x.end])) {
				return true
			}
		}
		return false
	}
	noShare, noClass := off("nodeLog"), off("recordClass")
	for _, e := range top {
		if e.hasKey && trimTop[e.key] {
			if noShare && e.key == "usage" {
				continue
			}
			out = append(out, text[e.start:e.end]+",")
		} else if e.hasKey && e.key == "gold" && haveGold {
			var g []entry
			for _, x := range gold {
				if x.hasKey && trimGold[x.key] && !(noShare && (x.key == "nodes" || x.key == "skins" || x.key == "sales")) {
					g = append(g, x)
				}
			}
			if len(g) == 0 {
				continue
			}
			out = append(out, `["gold"] = {`)
			for _, x := range g {
				part := text[x.start:x.end]
				if noClass && x.key == "runs" {
					part = clsRe.ReplaceAllString(part, "")
				}
				out = append(out, part+",")
			}
			out = append(out, "},")
		}
	}
	out = append(out, "}")
	return strings.Join(out, "\n") + "\n", true
}
