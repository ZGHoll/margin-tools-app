package main

// Sending Margin's saved file, the same way the site's auto sync does (site/sync.js): when the game saves a newer
// file, trim it to what Margin reads and send it, at most once an hour per account; "too soon" or no connection
// tries again in 10 minutes; a file the service can't use (400) isn't sent again until the next save.

import (
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

var siteURL = "https://margintools.app" // tests point this at a fake server

const (
	sendEvery = time.Hour
	retry     = 10 * time.Minute
)

var client = &http.Client{Timeout: 60 * time.Second}
var userAgent = "MarginToolsApp/" + appVersion

type uploadReply struct {
	OK        bool   `json:"ok"`
	Error     string `json:"error"`
	Items     int    `json:"items"`
	Nodes     int    `json:"nodes"`
	Runs      int    `json:"runs"`
	Duplicate bool   `json:"duplicate"`
	status    int
}

var uploadBase string

// uploadURL: the upload service's address, as the site finds it (contributors.json "upload_url").
func uploadURL() (string, error) {
	if uploadBase != "" {
		return uploadBase, nil
	}
	req, _ := http.NewRequest("GET", siteURL+"/contributors.json", nil)
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var c struct {
		UploadURL string `json:"upload_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&c); err != nil || c.UploadURL == "" {
		return "", fmt.Errorf("no upload address")
	}
	uploadBase = strings.TrimRight(c.UploadURL, "/")
	return uploadBase, nil
}

func post(text string) (uploadReply, error) {
	var r uploadReply
	base, err := uploadURL()
	if err != nil {
		return r, err
	}
	req, _ := http.NewRequest("POST", base+"/upload", strings.NewReader(text))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return r, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	_ = json.Unmarshal(b, &r)
	r.status = resp.StatusCode
	return r, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%s %s", comma(n), many)
}

func comma(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func describe(r uploadReply) string {
	var parts []string
	if r.Runs > 0 {
		parts = append(parts, plural(r.Runs, "dungeon run", "dungeon runs"))
	}
	if r.Nodes > 0 {
		parts = append(parts, plural(r.Nodes, "node", "nodes"))
	}
	if r.Items > 0 {
		parts = append(parts, plural(r.Items, "price", "prices"))
	}
	return strings.Join(parts, " · ")
}

// checkFile looks at one account's saved file and sends it when it's due. force: "Send now".
// checkFile returns what happened to this file, in a few words, or "" when nothing was due.
func (a *app) checkFile(path string, force bool) (said string) {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	mt := st.ModTime().UnixMilli()
	now := time.Now()
	a.s.mu.Lock()
	f := a.s.file(path)
	fresh := mt != f.Read
	due := mt != f.Sent && (force || now.UnixMilli() >= f.TryAt)
	uploads, wow := a.s.Uploads && !a.s.Paused, a.s.Wow
	// (12/20/2026) Two saves don't wait out the hour: the last one before the game closes (a logout or quitting), and
	// one with a dungeon run not sent yet (checked below, once the file is read).
	hurry := mt != f.Sent && uploads && now.UnixMilli() >= f.Wait
	if !due && hurry && !fresh && !gameRunning() {
		due = true
	}
	a.s.mu.Unlock()
	if !fresh && !(due && (uploads || force)) {
		return ""
	}
	// WoW may still be writing it (a /reload or logout): wait until it has stood still for 3 seconds
	if now.Sub(st.ModTime()) < 3*time.Second && !force {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return // being written: next look
	}
	text := string(b)
	a.keepDrops(path, text)
	a.keepCooldowns(path, text)
	a.keepSite(path, text)
	a.shareCooldowns(wow) // now, not after the upload below: that can take a minute on a bad connection
	trimmed, ok := trimFile(text)
	runs := runsPrint(trimmed)
	if ok && !due && hurry && (runs != f.Runs || !gameRunning()) {
		due = true
	}
	a.s.mu.Lock()
	if fresh {
		f.Read = mt
		if ok {
			a.s.note(savedLine(path, savedFiles(a.s.Wow)))
		}
		a.s.save()
	}
	a.s.mu.Unlock()
	if !ok || !(due && (uploads || force)) {
		a.changed()
		return ""
	}
	a.busy(true)
	r, err := post(trimmed)
	a.busy(false)
	defer a.changed() // runs after the unlock below: a redraw takes the same lock
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	switch {
	case err != nil:
		f.TryAt = time.Now().Add(retry).UnixMilli()
		f.Wait = f.TryAt
		a.s.Problem = "Couldn't reach Margin to send your file. Trying again in 10 minutes."
		said = "Couldn't reach Margin. Trying again in 10 min."
	case r.OK:
		f.Sent, f.SentAt, f.What, f.Runs = mt, time.Now().UnixMilli(), describe(r), runs
		f.TryAt = time.Now().Add(sendEvery).UnixMilli()
		a.s.Problem = ""
		line := "Sent your file"
		if f.What != "" {
			line += ": " + f.What
		}
		a.s.note(line)
		said = "Sent"
		if f.What != "" {
			said += ": " + f.What
		}
	case r.status == 400:
		f.Sent, f.Runs = mt, runs // nothing Margin can use in this save: not again until the next one
		a.s.note("Nothing new to send yet (" + strings.TrimSuffix(r.Error, ".") + ")")
		said = "Nothing Margin can use in this save yet"
	default: // 429 too soon, 503 full for today, anything else: later
		f.TryAt = time.Now().Add(retry).UnixMilli()
		f.Wait = f.TryAt
		said = "Too soon for Margin. Sends itself at " + time.UnixMilli(f.TryAt).Format("3:04 PM") + "."
		if r.status == 503 {
			a.s.Problem = "Margin's uploads are full for today. Your file goes tomorrow."
			said = a.s.Problem
		} else if r.status != 429 {
			said = fmt.Sprintf("Margin couldn't take it (%d). Trying again in 10 min.", r.status)
		}
	}
	a.s.save()
	return said
}

// onOpen: when the app starts, a save it hasn't sent yet goes at once instead of waiting out the hour since the last
// send (12/20/2026). Paused or switched-off uploads stay that way; the upload service's own 10-minute limit
// still applies. Prices are fetched at start too (main.go).
func (a *app) onOpen() {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if !a.s.Started || a.s.Wow == "" || !a.s.Uploads || a.s.Paused {
		return
	}
	for _, path := range savedFiles(a.s.Wow) {
		st, err := os.Stat(path)
		if err != nil {
			continue
		}
		if f := a.s.file(path); st.ModTime().UnixMilli() != f.Sent {
			f.TryAt = 0
		}
	}
}

// sendNow (the window's Send now): each account's newest save goes at once, whatever the hour; the result is in a few
// words. A save already sent isn't sent again.
func (a *app) sendAll() string {
	a.s.mu.Lock()
	wow := a.s.Wow
	a.s.mu.Unlock()
	files := savedFiles(wow)
	if len(files) == 0 {
		return "No saved file yet: /reload in game first."
	}
	var out []string
	var last int64
	for _, f := range files {
		if r := a.checkFile(f, true); r != "" {
			out = append(out, r)
		}
		a.s.mu.Lock()
		if fs := a.s.Files[f]; fs != nil && fs.SentAt > last {
			last = fs.SentAt
		}
		a.s.mu.Unlock()
	}
	if len(out) == 0 {
		if last > 0 {
			return "Already sent at " + time.UnixMilli(last).Format("3:04 PM") + ". /reload to save again."
		}
		return "Nothing to send yet: /reload in game first."
	}
	return strings.Join(out, " · ")
}

// runsPrint: a short fingerprint of the dungeon runs in a trimmed file ("" without any), to tell a new run from none.
func runsPrint(trimmed string) string {
	i := strings.Index(trimmed, `["runs"] = {`)
	if i < 0 {
		return ""
	}
	open := i + len(`["runs"] = `)
	end := valueEnd(trimmed, open)
	if end <= open || end > len(trimmed) {
		return ""
	}
	return fmt.Sprintf("%08x", crc32.ChecksumIEEE([]byte(trimmed[open:end])))
}
