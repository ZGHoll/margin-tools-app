package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The upload service's /me part, as cloudflare/worker.js does it: only the secret an id was made from may change it.
type fakeMe struct {
	mu   sync.Mutex
	kept map[string]string // id -> line
	puts int
	down bool
}

func newFakeMe(t *testing.T) *fakeMe {
	f := &fakeMe{kept: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path == "/contributors.json" {
			io.WriteString(w, `{"upload_url":"http://`+r.Host+`"}`)
			return
		}
		id, ok := strings.CutPrefix(r.URL.Path, "/me/")
		h := sha256.Sum256([]byte(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")))
		if f.down || !ok || hex.EncodeToString(h[:])[:32] != id {
			w.WriteHeader(503)
			return
		}
		switch r.Method {
		case "PUT":
			var b struct {
				Me   string `json:"me"`
				Sent int64  `json:"sent"`
			}
			if json.NewDecoder(r.Body).Decode(&b) != nil || b.Me == "" || time.Since(time.UnixMilli(b.Sent)) > time.Minute {
				w.WriteHeader(400)
				return
			}
			f.kept[id] = b.Me
			f.puts++
		case "DELETE":
			delete(f.kept, id)
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(srv.Close)
	siteURL, uploadBase = srv.URL, ""
	return f
}

func (f *fakeMe) all() (out []string, puts int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.kept {
		out = append(out, v)
	}
	return out, f.puts
}

func (f *fakeMe) setDown(on bool) { f.mu.Lock(); f.down = on; f.mu.Unlock() }

func saveAs(path, sync string, at time.Time) {
	os.WriteFile(path, []byte("MarginScannerDB = {\n[\"gold\"] = {\n},\n[\"sync\"] = \""+sync+"\",\n}\n"), 0o644)
	os.Chtimes(path, at, at)
}

func TestWhoLine(t *testing.T) {
	for in, want := range map[string]string{
		`["sync"] = "h=1:113;p=Tailoring:300,First Aid:225;k=PRIEST;lv=57",`: "h=1:113;p=Tailoring:300,First Aid:225;k=PRIEST;lv=57",
		`["sync"] = "h=eu:1:113;name=Somebody;gold=99;k=MAGE;b=Boardname",`:  "h=eu:1:113;k=MAGE", // nothing else, whatever a later addon puts there
		`["items"] = {},`: "",
		`["sync"] = "",`:  "",
	} {
		if got := whoLine("MarginScannerDB = {\n" + in + "\n}\n"); got != want {
			t.Errorf("%s: got %q, want %q", in, got, want)
		}
	}
}

func TestConnectSite(t *testing.T) {
	wow, saved := fakeWow(t)
	f := newFakeMe(t)
	a := newApp(t, wow)
	opened := ""
	openLink = func(u string) { opened = u }
	line := "h=1:113;p=Tailoring:300;k=PRIEST;lv=57"
	at := time.Now().Add(-10 * time.Minute)

	// off (as it starts): nothing of it ever leaves
	saveAs(saved, line, at)
	a.keepSite(saved, "[\"sync\"] = \""+line+"\"")
	a.tellSite()
	if got, puts := f.all(); len(got) != 0 || puts != 0 {
		t.Fatal("sent without being turned on", got)
	}

	// no connection: it says so, stays off, opens nothing
	f.setDown(true)
	if said, ok := a.connectSite(); ok || a.s.Site != "" || opened != "" {
		t.Fatal("turned on without the server", said)
	}
	f.setDown(false)

	if said, ok := a.connectSite(); !ok {
		t.Fatal(said)
	}
	got, puts := f.all()
	if len(got) != 1 || got[0] != line || puts != 1 {
		t.Fatal("the server has", got, puts)
	}
	if opened != siteURL+"/#app="+siteID(a.s.Site) || strings.Contains(opened, a.s.Site) {
		t.Fatal("opened", opened)
	}
	if v := a.view(); !v.Site || v.SiteLink != opened {
		t.Fatal("the window doesn't say it's on", v.Site, v.SiteLink)
	}
	if b, _ := json.Marshal(a.view()); strings.Contains(string(b), a.s.Site) {
		t.Fatal("the window was given the secret")
	}

	// the same again within the hour: nothing; a new level: at once; the same after an hour: again (the time stays true)
	keep := func(l string) { a.keepSite(saved, "[\"sync\"] = \""+l+"\""); a.tellSite() }
	keep(line)
	if _, puts := f.all(); puts != 1 {
		t.Fatal("sent the same again", puts)
	}
	up := strings.Replace(line, "lv=57", "lv=58", 1)
	keep(up)
	if got, puts := f.all(); puts != 2 || got[0] != up {
		t.Fatal("a new level wasn't sent", got, puts)
	}
	a.s.SiteAt = time.Now().Add(-61 * time.Minute).UnixMilli()
	keep(up)
	if _, puts := f.all(); puts != 3 {
		t.Fatal("not refreshed after an hour", puts)
	}

	// another account saved later: that's who you are now; this one's older save says nothing
	other := filepath.Join(wow, "WTF", "Account", "999#1", "SavedVariables", "MarginScanner.lua")
	os.MkdirAll(filepath.Dir(other), 0o755)
	saveAs(other, "h=1:113;k=MAGE", time.Now().Add(-time.Minute))
	keep(strings.Replace(line, "lv=57", "lv=59", 1))
	if _, puts := f.all(); puts != 3 {
		t.Fatal("an older account's save was sent")
	}
	a.keepSite(other, "[\"sync\"] = \"h=1:113;k=MAGE\"")

	// uploads paused: it waits; back on: it goes
	a.s.Paused = true
	a.tellSite()
	if _, puts := f.all(); puts != 3 {
		t.Fatal("sent while paused")
	}
	a.s.Paused = false
	a.tellSite()
	if got, _ := f.all(); got[0] != "h=1:113;k=MAGE" {
		t.Fatal("not sent after the pause", got)
	}

	// a failure waits 10 minutes, and nothing is lost
	f.setDown(true)
	a.keepSite(other, "[\"sync\"] = \"h=1:113;k=MAGE;lv=12\"")
	a.tellSite()
	f.setDown(false)
	a.tellSite()
	if got, _ := f.all(); got[0] != "h=1:113;k=MAGE" || a.s.SiteWant == "" {
		t.Fatal("didn't wait after a failure", got)
	}
	a.s.SiteTry = 0
	a.tellSite()
	if got, _ := f.all(); got[0] != "h=1:113;k=MAGE;lv=12" || a.s.SiteWant != "" {
		t.Fatal("not sent after the wait", got)
	}

	// turned off with no connection: off here at once, deleted there as soon as it can be, also after a restart
	f.setDown(true)
	a.dropSite()
	if a.s.Site != "" || a.view().Site || len(a.s.SiteDrops) != 1 {
		t.Fatal("still on")
	}
	f.setDown(false)
	b := &app{s: loadState(), kick: make(chan bool, 1)}
	b.s.SiteTry = 0
	b.tellSite()
	if got, _ := f.all(); len(got) != 0 || len(b.s.SiteDrops) != 0 {
		t.Fatal("still on the server", got, b.s.SiteDrops)
	}
	// on again: a new number, never the old one
	was := opened
	if _, ok := b.connectSite(); !ok || opened == was {
		t.Fatal("the old number came back", opened)
	}
}

func TestConnectNoSave(t *testing.T) {
	wow, saved := fakeWow(t)
	newFakeMe(t)
	a := newApp(t, wow)
	os.Remove(saved)
	openLink = func(string) { t.Fatal("opened the browser for nothing") }
	if said, ok := a.connectSite(); ok || said == "" {
		t.Fatal("connected with nothing to show")
	}
	// the switch says it's working, then what happened
	a.actSite(true)
	if v := a.view(); v.Site || !v.Said["site"].Bad || v.Doing["site"] {
		t.Fatal("the switch", v.Site, v.Said, v.Doing)
	}
}
