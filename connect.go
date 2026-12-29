package main

// "Keep margintools.app up to date" (12/28/2026, Zach: "Why does my own website say I last synced 7 days ago when I have
// the companion app?"). The app sends your file to Margin's server, which says nothing to your browser: the site kept
// showing the professions and level it had last read itself. Turned on, the app also puts who you are (professions,
// level, class, auction house: the file's ["sync"] line, no names, no gold) on that server under a random number, and
// opens margintools.app with that number. The browser can only read it. Turned off, it's deleted.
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

func siteID(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(h[:])[:32]
}

func siteLink(secret string) string { return siteURL + "/#app=" + siteID(secret) }

// callMe: PUT (line) or DELETE (no line) what the site shows for this secret.
func callMe(method, secret, line string) error {
	base, err := uploadURL()
	if err != nil {
		return err
	}
	var body []byte
	if method == "PUT" {
		body, _ = json.Marshal(map[string]any{"me": line, "sent": time.Now().UnixMilli()})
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
// "synced" time stays true.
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
	if a.s.Site != "" && (line != a.s.SiteMe || time.Since(time.UnixMilli(a.s.SiteAt)) >= sendEvery) {
		a.s.SiteWant = line
	}
}

// tellSite: sends what's waiting for the site, and finishes a "turn off" that couldn't reach the server. After a failure
// it waits 10 minutes. "Pause uploads" holds the sending, never the deleting.
func (a *app) tellSite() {
	a.s.mu.Lock()
	secret, line, drops := a.s.Site, a.s.SiteWant, append([]string{}, a.s.SiteDrops...)
	wait := time.Now().UnixMilli() < a.s.SiteTry
	paused := a.s.Paused
	a.s.mu.Unlock()
	if wait {
		return
	}
	for _, drop := range drops {
		err := callMe("DELETE", drop, "")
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
	if secret == "" || line == "" || paused {
		return
	}
	err := callMe("PUT", secret, line)
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if a.s.Site != secret { // turned off meanwhile: what just arrived goes too
		if err == nil && !slices.Contains(a.s.SiteDrops, secret) {
			a.s.SiteDrops = append(a.s.SiteDrops, secret)
		}
	} else if err != nil {
		a.s.SiteTry = time.Now().Add(retry).UnixMilli()
	} else {
		a.s.SiteMe, a.s.SiteAt, a.s.SiteWant = line, time.Now().UnixMilli(), ""
	}
	a.s.save()
}

// connectSite (the switch turned on): sends who you are and opens the browser. Says what happened in a few words.
func (a *app) connectSite() (said string, ok bool) {
	a.s.mu.Lock()
	wow, secret := a.s.Wow, a.s.Site
	a.s.mu.Unlock()
	line := ""
	if path := newestSave(wow); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			line = whoLine(string(b))
		}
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
	if callMe("PUT", secret, line) != nil {
		return "Couldn't reach Margin. Try again soon", false
	}
	a.s.mu.Lock()
	a.s.Site, a.s.SiteMe, a.s.SiteAt, a.s.SiteWant = secret, line, time.Now().UnixMilli(), ""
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
		a.s.save()
	}
	a.s.mu.Unlock()
	a.tellSite()
}

// actSite: the switch, with the row's words saying what it's doing and then what happened for a few seconds.
func (a *app) actSite(on bool) {
	defer stopped()
	a.mu.Lock()
	if a.doing == nil {
		a.doing, a.said = map[string]bool{}, map[string]said{}
	}
	if a.doing["site"] {
		a.mu.Unlock()
		return
	}
	a.doing["site"] = true
	delete(a.said, "site")
	a.mu.Unlock()
	a.changed()
	text, ok := "Off. Removed from Margin", true
	if on {
		text, ok = a.connectSite()
	} else {
		a.dropSite()
	}
	a.mu.Lock()
	a.doing["site"] = false
	a.said["site"] = said{Text: text, At: time.Now(), Bad: !ok}
	a.mu.Unlock()
	a.changed()
	go func() { time.Sleep(8 * time.Second); a.changed() }()
}
