package main

// "Keep margintools.app up to date" (12/28/2026, Zach: "Why does my own website say I last synced 7 days ago when I have
// the companion app?"). The app sends your file to Margin's server, which says nothing to your browser: the site kept
// showing the professions and level it had last read itself. Turned on, the app also puts who you are (professions,
// level, class, auction house: the file's ["sync"] line, no names, no gold) on that server under a random number, and
// opens margintools.app with that number. The browser can only read it. Turned off, it's deleted.
//
// "Add my auction house gold to it" (12/29/2026, Zach: a day, week, month and lifetime of the auction house "strictly for
// the website via companion", without an account): the file's ["ahLine"] goes along, what the auction house earned and cost
// you a day and the three items of each that mattered most. Its own switch, off until you turn it on. No character names.
//
// The secret stays in state.json; the number is made from it, so only this app can change or delete what's there.

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

var syncLine = regexp.MustCompile(`\["sync"\]\s*=\s*"([^"\\]{0,400})"`)

// whoLine: the parts of the file's sync line the site can use, nothing else that may ever be in it. "" without one.
func whoLine(text string) string {
	m := syncLine.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	var out []string
	for _, part := range strings.Split(m[1], ";") {
		key, _, ok := strings.Cut(part, "=")
		if ok && (key == "h" || key == "p" || key == "k" || key == "lv") {
			out = append(out, part)
		}
	}
	return strings.Join(out, ";")
}

var ahLine = regexp.MustCompile(`\["ahLine"\]\s*=\s*"(a1;[0-9a-z;,.]*)"`)

// goldLine: the auction house line the addon wrote (its own marks only: digits, small letters, ; , and .), or "".
func goldLine(text string) string {
	if m := ahLine.FindStringSubmatch(text); m != nil && len(m[1]) <= 8000 && strings.Count(m[1], ";") == 9 {
		return m[1]
	}
	return ""
}

func siteID(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(h[:])[:32]
}

func siteLink(secret string) string { return siteURL + "/#app=" + siteID(secret) }

// callMe: PUT (line, and gold if there's any) or DELETE (neither) what the site shows for this secret.
func callMe(method, secret, line, gold string) error {
	base, err := uploadURL()
	if err != nil {
		return err
	}
	var body []byte
	if method == "PUT" {
		say := map[string]any{"me": line, "sent": time.Now().UnixMilli()}
		if gold != "" {
			say["gold"] = gold
		}
		body, _ = json.Marshal(say)
	}
	req, _ := http.NewRequest(method, base+"/me/"+siteID(secret), bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("the server said %d", resp.StatusCode)
	}
	return nil
}

// newestSave: the account last played, whose professions the site shows.
func newestSave(wow string) (path string) {
	var at time.Time
	for _, f := range savedFiles(wow) {
		if st, err := os.Stat(f); err == nil && st.ModTime().After(at) {
			path, at = f, st.ModTime()
		}
	}
	return
}

// keepSite: a save was just read. What it says about you goes to the site when it changed, or once an hour so the site's
// "synced" time stays true. Gold alone, which changes with every purchase, waits for that hour or for the game to close.
func (a *app) keepSite(path, text string) {
	a.s.mu.Lock()
	on, wow := a.s.Site != "", a.s.Wow
	a.s.mu.Unlock()
	line := whoLine(text)
	if !on || line == "" || newestSave(wow) != path {
		return
	}
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if a.s.Site == "" {
		return
	}
	gold := ""
	if a.s.SiteGold {
		gold = goldLine(text)
	}
	hour := time.UnixMilli(a.s.SiteAt).Add(sendEvery)
	if line != a.s.SiteMe || !time.Now().Before(hour) {
		a.s.SiteWant, a.s.SiteGoldWant, a.s.SiteSoon = line, gold, 0
	} else if gold != a.s.SiteGoldMe {
		if a.s.SiteWant == "" { // (something already on its way isn't held up)
			a.s.SiteSoon = hour.UnixMilli()
		}
		a.s.SiteWant, a.s.SiteGoldWant = line, gold
	}
}

// tellSite: sends what's waiting for the site, and finishes a "turn off" that couldn't reach the server. After a failure
// it waits 10 minutes. "Pause uploads" holds the sending, never the deleting.
func (a *app) tellSite() {
	a.s.mu.Lock()
	secret, line, drops := a.s.Site, a.s.SiteWant, append([]string{}, a.s.SiteDrops...)
	gold, soon, forget := a.s.SiteGoldWant, a.s.SiteSoon, a.s.SiteUngold
	wait := time.Now().UnixMilli() < a.s.SiteTry
	paused := a.s.Paused
	a.s.mu.Unlock()
	if wait {
		return
	}
	for _, drop := range drops {
		err := callMe("DELETE", drop, "", "")
		a.s.mu.Lock()
		if err != nil {
			a.s.SiteTry = time.Now().Add(retry).UnixMilli()
		} else {
			a.s.SiteDrops = slices.DeleteFunc(a.s.SiteDrops, func(d string) bool { return d == drop })
		}
		a.s.save()
		a.s.mu.Unlock()
		if err != nil {
			return
		}
	}
	if secret == "" || line == "" || (paused && !forget) {
		return
	}
	if time.Now().UnixMilli() < soon && playing() {
		return
	}
	err := callMe("PUT", secret, line, gold)
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if a.s.Site != secret { // turned off meanwhile: what just arrived goes too
		if err == nil && !slices.Contains(a.s.SiteDrops, secret) {
			a.s.SiteDrops = append(a.s.SiteDrops, secret)
		}
	} else if err != nil {
		a.s.SiteTry = time.Now().Add(retry).UnixMilli()
	} else {
		a.s.SiteMe, a.s.SiteAt, a.s.SiteGoldMe = line, time.Now().UnixMilli(), gold
		if a.s.SiteWant == line && a.s.SiteGoldWant == gold { // (nothing newer came meanwhile, a switch included)
			a.s.SiteWant, a.s.SiteGoldWant, a.s.SiteSoon, a.s.SiteUngold = "", "", 0, false
		}
		if gold != "" && !a.s.SiteGold { // switched off while this was on its way: once more, without it
			a.s.SiteWant, a.s.SiteGoldWant, a.s.SiteSoon, a.s.SiteUngold = line, "", 0, true
		}
	}
	a.s.save()
}

var playing = gameRunning // (tests say it themselves)

// lastLines: what the newest save says about you, and its auction house line.
func lastLines(wow string) (line, gold string) {
	if path := newestSave(wow); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			return whoLine(string(b)), goldLine(string(b))
		}
	}
	return "", ""
}

// connectSite (the switch turned on): sends who you are and opens the browser. Says what happened in a few words.
func (a *app) connectSite() (said string, ok bool) {
	a.s.mu.Lock()
	wow, secret, withGold := a.s.Wow, a.s.Site, a.s.SiteGold
	a.s.mu.Unlock()
	line, gold := lastLines(wow)
	if !withGold {
		gold = ""
	}
	if line == "" {
		return "Log in once with the addon, then /reload", false
	}
	if secret == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return "Windows couldn't make a number for it", false
		}
		secret = hex.EncodeToString(b)
	}
	if callMe("PUT", secret, line, gold) != nil {
		return "Couldn't reach Margin. Try again soon", false
	}
	a.s.mu.Lock()
	a.s.Site, a.s.SiteMe, a.s.SiteAt, a.s.SiteWant = secret, line, time.Now().UnixMilli(), ""
	a.s.SiteGoldMe, a.s.SiteGoldWant, a.s.SiteSoon, a.s.SiteUngold = gold, "", 0, false
	a.s.save()
	a.s.mu.Unlock()
	openLink(siteLink(secret))
	return "Connected. See your browser", true
}

// dropSite (the switch turned off): deleted from the server now, or as soon as it can be reached.
func (a *app) dropSite() {
	a.s.mu.Lock()
	if a.s.Site != "" {
		a.s.SiteDrops = append(a.s.SiteDrops, a.s.Site)
		a.s.Site, a.s.SiteMe, a.s.SiteWant, a.s.SiteAt, a.s.SiteTry = "", "", "", 0, 0
		a.s.SiteGold, a.s.SiteGoldMe, a.s.SiteGoldWant, a.s.SiteSoon, a.s.SiteUngold = false, "", "", 0, false // (on again later: asked for again)
		a.s.save()
	}
	a.s.mu.Unlock()
	a.tellSite()
}

// goldOn (the second switch turned on): sent with who you are, and the site opened on Your ledger.
func (a *app) goldOn() (said string, ok bool) {
	a.s.mu.Lock()
	wow, secret := a.s.Wow, a.s.Site
	a.s.mu.Unlock()
	if secret == "" {
		return "Turn on the one above first", false
	}
	line, gold := lastLines(wow)
	if line == "" || gold == "" { // an addon from before it, or nothing bought or sold yet
		a.s.mu.Lock()
		a.s.SiteGold = true
		a.s.save()
		a.s.mu.Unlock()
		return "On. Shows after your next sale", true
	}
	if callMe("PUT", secret, line, gold) != nil {
		return "Couldn't reach Margin. Try again soon", false
	}
	a.s.mu.Lock()
	if a.s.Site != secret { // disconnected meanwhile
		if !slices.Contains(a.s.SiteDrops, secret) {
			a.s.SiteDrops = append(a.s.SiteDrops, secret)
		}
		a.s.save()
		a.s.mu.Unlock()
		return "Turn on the one above first", false
	}
	a.s.SiteGold, a.s.SiteMe, a.s.SiteGoldMe, a.s.SiteAt = true, line, gold, time.Now().UnixMilli()
	a.s.SiteWant, a.s.SiteGoldWant, a.s.SiteSoon, a.s.SiteUngold = "", "", 0, false
	a.s.save()
	a.s.mu.Unlock()
	openLink(siteURL + "/ledger#app=" + siteID(secret))
	return "On. See your browser", true
}

// goldOff: the server gets who you are again without the gold, which takes the gold away, now or as soon as it answers.
func (a *app) goldOff() string {
	a.s.mu.Lock()
	a.s.SiteGold = false
	if a.s.Site != "" && a.s.SiteMe != "" && (a.s.SiteGoldMe != "" || a.s.SiteGoldWant != "") {
		if a.s.SiteWant == "" {
			a.s.SiteWant = a.s.SiteMe
		}
		a.s.SiteGoldWant, a.s.SiteSoon, a.s.SiteTry, a.s.SiteUngold = "", 0, 0, true
	}
	a.s.save()
	a.s.mu.Unlock()
	a.tellSite()
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if a.s.SiteUngold {
		return "Off. Removed once Margin answers"
	}
	return "Off. Removed from Margin"
}

// actSite: the switch, with the row's words saying what it's doing and then what happened for a few seconds.
func (a *app) actSite(on bool) {
	a.actRow("site", func() (string, bool) {
		if on {
			return a.connectSite()
		}
		a.dropSite()
		return "Off. Removed from Margin", true
	})
}

func (a *app) actGold(on bool) {
	a.actRow("gold", func() (string, bool) {
		if on {
			return a.goldOn()
		}
		return a.goldOff(), true
	})
}

func (a *app) actRow(row string, do func() (string, bool)) {
	defer stopped()
	a.mu.Lock()
	if a.doing == nil {
		a.doing, a.said = map[string]bool{}, map[string]said{}
	}
	if a.doing["site"] || a.doing["gold"] { // (they write to the same place: one at a time)
		a.mu.Unlock()
		return
	}
	a.doing[row] = true
	delete(a.said, row)
	a.mu.Unlock()
	a.changed()
	text, ok := do()
	a.mu.Lock()
	a.doing[row] = false
	a.said[row] = said{Text: text, At: time.Now(), Bad: !ok}
	a.mu.Unlock()
	a.changed()
	go func() { time.Sleep(8 * time.Second); a.changed() }()
}
