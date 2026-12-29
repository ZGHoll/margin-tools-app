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
	gold map[string]string // id -> auction house line
	puts int
	down bool
}

func newFakeMe(t *testing.T) *fakeMe {
	f := &fakeMe{kept: map[string]string{}, gold: map[string]string{}}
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
				Gold string `json:"gold"`
			}
			if json.NewDecoder(r.Body).Decode(&b) != nil || b.Me == "" || time.Since(time.UnixMilli(b.Sent)) > time.Minute {
				w.WriteHeader(400)
				return
			}
			f.kept[id], f.gold[id] = b.Me, b.Gold
			f.puts++
		case "DELETE":
			delete(f.kept, id)
			delete(f.gold, id)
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

func TestGoldLine(t *testing.T) {
	b, err := os.ReadFile("testdata/ahline.txt")
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(b))
	for in, want := range map[string]string{
		`["ahLine"] = "` + line + `",`:                   line,
		`["ahLine"] = "a1;20261229;20261229;;;1.2;;;;",`: "a1;20261229;20261229;;;1.2;;;;",
		`["ahLine"] = "a1;20261229;20261229;;;1.2;;;",`:  "", // a part missing
		`["ahLine"] = "a1;Suln Somebody;;;;;;;;",`:       "", // a name
		`["ahLine"] = "a2;1;1;;;1.2;;;;",`:               "", // from a newer addon: not known here
		`["ledger"] = "a1;1;1;;;1.2;;;;",`:               "",
	} {
		if got := goldLine("MarginScannerDB = {\n" + in + "\n}\n"); got != want {
			t.Errorf("%.40s: got %.40q, want %.40q", in, got, want)
		}
	}
}

// The auction house gold: only with its own switch on, gone from the server when it's off, and never a write more than needed.
func TestSiteGold(t *testing.T) {
	wow, saved := fakeWow(t)
	f := newFakeMe(t)
	a := newApp(t, wow)
	opened := ""
	openLink = func(u string) { opened = u }
	inGame := true
	playing = func() bool { return inGame }
	t.Cleanup(func() { playing = gameRunning })
	who, one, two := "h=1:113;k=PRIEST", "a1;20261229;20261229;;;1.2;;;;", "a1;20261229;20261229;;;1.3;;;;"
	text := func(sync, gold string) string {
		return "MarginScannerDB = {\n[\"sync\"] = \"" + sync + "\",\n[\"ahLine\"] = \"" + gold + "\",\n}\n"
	}
	save := func(sync, gold string) {
		os.WriteFile(saved, []byte(text(sync, gold)), 0o644)
		a.keepSite(saved, text(sync, gold))
		a.tellSite()
	}
	has := func() (me, gold string, puts int) {
		f.mu.Lock()
		defer f.mu.Unlock()
		id := siteID(a.s.Site)
		return f.kept[id], f.gold[id], f.puts
	}
	check := func(what, me, gold string, puts int) {
		t.Helper()
		if m, g, p := has(); m != me || g != gold || p != puts {
			t.Fatalf("%s: the server has %q %q after %d writes, want %q %q after %d", what, m, g, p, me, gold, puts)
		}
	}
	save(who, one)
	if said, ok := a.goldOn(); ok || a.s.SiteGold {
		t.Fatal("on without the site", said)
	}
	a.connectSite()
	check("connected, the second switch off: no gold", who, "", 1)
	save(who, two)
	check("still off: a save changes nothing", who, "", 1)
	if a.view().SiteGold {
		t.Fatal("the window says it's on")
	}

	// on: sent at once, and the browser opens on it
	if said, ok := a.goldOn(); !ok || !a.view().SiteGold {
		t.Fatal(said)
	}
	check("on", who, two, 2)
	if opened != siteURL+"/ledger#app="+siteID(a.s.Site) {
		t.Fatal("opened", opened)
	}
	// more gold within the hour waits while you play, and goes when the game closes
	save(who, one)
	check("within the hour", who, two, 2)
	save(who, one)
	a.tellSite()
	check("and again", who, two, 2)
	inGame = false
	a.tellSite()
	check("the game closed", who, one, 3)
	a.tellSite()
	check("once", who, one, 3)
	inGame = true
	// the hour is over
	save(who, two)
	a.s.SiteSoon = time.Now().Add(-time.Second).UnixMilli()
	a.tellSite()
	check("the hour is over", who, two, 4)
	// a new level goes at once, with the gold
	save(who+";lv=20", one)
	check("a new level", who+";lv=20", one, 5)
	// and isn't held up by gold that comes after it
	f.setDown(true)
	save(who+";lv=21", one)
	f.setDown(false)
	a.s.SiteTry = 0
	save(who+";lv=21", two)
	check("a new level the server missed", who+";lv=21", two, 6)

	// off with the server away and uploads paused: still removed, as soon as it answers
	f.setDown(true)
	a.s.Paused = true
	if said := a.goldOff(); !strings.Contains(said, "once") || a.view().SiteGold {
		t.Fatal(said)
	}
	f.setDown(false)
	a.s.SiteTry = 0
	b := &app{s: loadState(), kick: make(chan bool, 1)} // (after a restart too)
	if !b.s.SiteUngold || b.s.SiteTry == 0 {
		t.Fatal("forgotten by the restart")
	}
	b.s.SiteTry = 0
	b.tellSite()
	if m, g, p := has(); m != who+";lv=21" || g != "" || p != 7 {
		t.Fatal("not removed", m, g, p)
	}
	a.s = b.s
	a.s.Paused = false
	save(who+";lv=21", one)
	check("off: later saves carry none", who+";lv=21", "", 7)

	// switched off while the gold was on its way: taken away again
	a.goldOn()
	check("on again", who+";lv=21", one, 8)
	a.s.SiteWant, a.s.SiteGoldWant, a.s.SiteGold = who+";lv=21", two, false
	a.tellSite()
	a.tellSite()
	check("crossed on the way", who+";lv=21", "", 10)

	// an addon from before it: on, and sent with the first save that has it
	os.WriteFile(saved, []byte("MarginScannerDB = {\n[\"sync\"] = \""+who+"\",\n}\n"), 0o644)
	if said, ok := a.goldOn(); !ok || !strings.Contains(said, "next") || !a.s.SiteGold {
		t.Fatal(said)
	}
	save(who, one)
	check("the first save with it", who, one, 11)
	// the first switch off takes everything, and the second one with it
	id := siteID(a.s.Site)
	a.dropSite()
	if _, there := f.kept[id]; there || a.s.SiteGold || a.view().SiteGold {
		t.Fatal("still there")
	}
	a.connectSite()
	if _, g, _ := has(); g != "" {
		t.Fatal("connected again: gold without being asked", g)
	}
	// the switch itself
	a.actGold(true)
	if v := a.view(); !v.SiteGold || v.Said["gold"].Bad || v.Doing["gold"] {
		t.Fatal("the switch", v.SiteGold, v.Said, v.Doing)
	}
	a.actGold(false)
	if v := a.view(); v.SiteGold || v.Said["gold"].Text != "Off. Removed from Margin" {
		t.Fatal("the switch off", v.SiteGold, v.Said)
	}
}
