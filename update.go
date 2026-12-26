package main

// "A newer version is out": margintools.app/app.json, read at start and every 6 hours, says which version is the
// newest. The window shows one quiet line for it, and asks once when Margin starts (selfupdate.go). No file, no
// connection or a file that isn't right means no line, and nothing in the activity list.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	updateEvery = 6 * time.Hour
	updateLook  = time.Minute      // is the game closed yet?
	updateRetry = 15 * time.Minute // no connection (often so right after Windows starts)
	updateMax   = 4 * 1024
)

// newer: a version newer than this one. URL is empty when the file's address isn't one the app opens.
type newer struct {
	Version string
	URL     string
	Note    string
	SHA     string // its zip's SHA-256; "" means no one-click update, only the link
}

var versionForm = regexp.MustCompile(`^\d{1,6}(\.\d{1,6}){0,3}$`)

// newerThan compares versions number by number: 0.1.10 is newer than 0.1.9, and 0.2 is the same as 0.2.0.
func newerThan(a, b string) bool {
	if !versionForm.MatchString(a) || !versionForm.MatchString(b) {
		return false
	}
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(x) || i < len(y); i++ {
		var p, q int
		if i < len(x) {
			p, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			q, _ = strconv.Atoi(y[i])
		}
		if p != q {
			return p > q
		}
	}
	return false
}

// updateLink: the address as it will be opened, or "" unless it's https on exactly one of these sites.
func updateLink(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return ""
	}
	switch strings.ToLower(u.Host) {
	case "margintools.app", "drive.google.com", "github.com":
		return u.String()
	}
	return ""
}

// readUpdate: what app.json says, or nil when there's nothing newer or it isn't right.
func readUpdate(b []byte) *newer {
	var f struct {
		Version string `json:"version"`
		URL     string `json:"url"`
		Note    string `json:"note"`
		SHA     string `json:"sha256"`
	}
	if json.Unmarshal(b, &f) != nil || !newerThan(f.Version, appVersion) {
		return nil
	}
	note := []rune(strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, f.Note)))
	if len(note) > 100 {
		note = append(note[:97], []rune("...")...)
	}
	sha := strings.ToLower(strings.TrimSpace(f.SHA))
	if !shaForm.MatchString(sha) {
		sha = ""
	}
	return &newer{Version: f.Version, URL: updateLink(f.URL), Note: string(note), SHA: sha}
}

// checkUpdate reads app.json once. An error means no answer (try again sooner than 6 hours).
func (a *app) checkUpdate() error {
	var n *newer
	b, err := fetchUpdate()
	if err == nil {
		n = readUpdate(b)
	}
	a.mu.Lock()
	a.newer = n
	a.mu.Unlock()
	a.changed()
	return err
}

func fetchUpdate() ([]byte, error) {
	req, err := http.NewRequest("GET", siteURL+"/app.json", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, updateMax+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 500 {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	if resp.StatusCode != 200 || len(b) > updateMax {
		return nil, nil // not there, or not the file it should be: the usual 6 hours
	}
	return b, nil
}

func (a *app) watchUpdate() {
	defer stopped()
	var next time.Time
	offered := "" // the version already asked about since Margin started
	for {
		if now := time.Now(); now.After(next) {
			next = now.Add(updateEvery)
			if a.checkUpdate() != nil {
				next = now.Add(updateRetry)
			}
		}
		// A version that comes out while Margin runs is asked about too, and one found while the game was open is asked
		// about once it's closed (12/26/2026: it only ever asked right after a start, so a Margin left on never did).
		a.mu.Lock()
		n := a.newer
		a.mu.Unlock()
		if n != nil && n.Version != offered && !gameRunning() {
			offered = n.Version
			a.offerUpdate(func() { openWindow(a) })
		}
		time.Sleep(updateLook)
	}
}

// openUpdate opens the newer version's page in the browser (Get it, where there's no one-click update).
func (a *app) openUpdate() {
	a.mu.Lock()
	n := a.newer
	a.mu.Unlock()
	if n != nil && n.URL != "" {
		openLink(n.URL)
	}
}
