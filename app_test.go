package main

import (
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A fake WoW folder with Margin Tools 1.9.5 and one account's saved file, and a fake margintools.app + upload
// service: nothing in these tests touches the real ones.
func fakeWow(t *testing.T) (wow, saved string) {
	wow = t.TempDir()
	addon := filepath.Join(wow, "Interface", "AddOns", "MarginScanner")
	os.MkdirAll(addon, 0o755)
	os.WriteFile(filepath.Join(addon, "MarginScanner.toc"), []byte("## Title: Margin Tools\n## Version: 1.9.5\n"), 0o644)
	os.WriteFile(filepath.Join(addon, "MarginItems.lua"), []byte("-- items\n"), 0o644)
	os.WriteFile(filepath.Join(addon, "Prices.lua"), []byte("-- the release's prices\n"), 0o644)
	sv := filepath.Join(wow, "WTF", "Account", "12345#1", "SavedVariables")
	os.MkdirAll(sv, 0o755)
	saved = filepath.Join(sv, "MarginScanner.lua")
	b, _ := os.ReadFile("testdata/tricky.lua")
	os.WriteFile(saved, b, 0o644)
	old := time.Now().Add(-time.Minute) // "the game finished writing it a minute ago"
	os.Chtimes(saved, old, old)
	return
}

func priceFile(date string, pad int) string {
	return "-- Margin Tools price file, made by Margin (margintools.app). Do not edit: each release replaces it.\n" +
		"MarginPrices = {\n  date = \"" + date + "\",\n  names = \"" + strings.Repeat("x", pad) + "\",\n}\n"
}

type fake struct {
	srv     *httptest.Server
	uploads atomic.Int32
	body    atomic.Value
	status  atomic.Int32
	prices  atomic.Value
	gets    atomic.Int32
	stamp   atomic.Value // addon-prices.txt ("" = the site has none)
	stamps  atomic.Int32
	europe  atomic.Value // eu/addon-prices.lua (its stamp is made from it)
	euGets  atomic.Int32
}

func newFake(t *testing.T) *fake {
	f := &fake{}
	f.status.Store(200)
	f.prices.Store(priceFile(time.Now().UTC().Format("2006-01-02"), 200*1024))
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/contributors.json":
			io.WriteString(w, `{"upload_url":"`+f.srv.URL+`/up/"}`)
		case r.URL.Path == "/up/upload" && r.Method == "POST":
			b, _ := io.ReadAll(r.Body)
			f.body.Store(string(b))
			f.uploads.Add(1)
			w.WriteHeader(int(f.status.Load()))
			if f.status.Load() == 200 {
				io.WriteString(w, `{"ok":true,"items":1203,"nodes":41,"runs":3}`)
			} else {
				io.WriteString(w, `{"ok":false,"error":"Nothing to send yet."}`)
			}
		case r.URL.Path == "/addon-prices.txt" && f.stamp.Load() != nil:
			f.stamps.Add(1)
			io.WriteString(w, f.stamp.Load().(string))
		case strings.HasPrefix(r.URL.Path, "/eu/addon-prices"):
			body, _ := f.europe.Load().(string)
			if f.euGets.Add(1); body == "" {
				http.NotFound(w, r)
			} else if strings.HasSuffix(r.URL.Path, ".txt") {
				io.WriteString(w, sumOf([]byte(body)))
			} else {
				io.WriteString(w, body)
			}
		case r.URL.Path == "/addon-prices.lua":
			f.gets.Add(1)
			body := f.prices.Load().(string)
			tag := fmt.Sprintf(`"%08x"`, crc32.ChecksumIEEE([]byte(body))) // each file its own tag, like the real site
			if r.Header.Get("If-None-Match") == tag {
				w.WriteHeader(304)
				return
			}
			w.Header().Set("ETag", tag)
			io.WriteString(w, body)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(f.srv.Close)
	siteURL, uploadBase = f.srv.URL, ""
	return f
}

func newApp(t *testing.T, wow string) *app {
	t.Setenv("MARGIN_APP_DIR", t.TempDir())
	a := &app{s: loadState(), kick: make(chan bool, 1)}
	a.s.Wow, a.s.Started = wow, true
	open := true
	gameOpen = &open
	t.Cleanup(func() { gameOpen = nil })
	return a
}

func TestUploadOncePerSave(t *testing.T) {
	f := newFake(t)
	wow, saved := fakeWow(t)
	a := newApp(t, wow)
	a.checkFile(saved, false)
	if f.uploads.Load() != 1 {
		t.Fatalf("uploads = %d, want 1", f.uploads.Load())
	}
	body := f.body.Load().(string)
	if strings.Contains(body, "Su Ln") || strings.Contains(body, "secret") || !strings.Contains(body, `["clear"] = 3151`) {
		t.Errorf("sent the wrong thing:\n%s", body)
	}
	if fs := a.s.Files[saved]; fs.What != "3 dungeon runs · 41 nodes · 1,203 prices" {
		t.Errorf("what = %q", fs.What)
	}
	a.checkFile(saved, false) // the same save: not again
	if f.uploads.Load() != 1 {
		t.Errorf("sent the same save twice")
	}
	// a newer save within the hour waits; "Send now" sends it
	now := time.Now().Add(-10 * time.Second)
	os.Chtimes(saved, now, now)
	a.checkFile(saved, false)
	if f.uploads.Load() != 1 {
		t.Errorf("a newer save went before the hour was up")
	}
	a.checkFile(saved, true)
	if f.uploads.Load() != 2 {
		t.Errorf("Send now didn't send")
	}
}

func TestUploadRules(t *testing.T) {
	f := newFake(t)
	wow, saved := fakeWow(t)
	a := newApp(t, wow)
	// a file still being written (changed under 3 seconds ago) waits
	os.Chtimes(saved, time.Now(), time.Now())
	a.checkFile(saved, false)
	if f.uploads.Load() != 0 {
		t.Errorf("sent a file the game was still writing")
	}
	old := time.Now().Add(-time.Minute)
	os.Chtimes(saved, old, old)
	// paused: nothing goes
	a.s.Paused = true
	a.checkFile(saved, false)
	if f.uploads.Load() != 0 {
		t.Errorf("sent while paused")
	}
	a.s.Paused = false
	// too soon (429): tried again in 10 minutes, not at once
	f.status.Store(429)
	a.checkFile(saved, false)
	a.checkFile(saved, false)
	if f.uploads.Load() != 1 {
		t.Errorf("uploads after a 429 = %d, want 1", f.uploads.Load())
	}
	if d := time.Until(time.UnixMilli(a.s.Files[saved].TryAt)); d < 9*time.Minute || d > 11*time.Minute {
		t.Errorf("retry in %v, want 10 minutes", d)
	}
	// nothing Margin can use (400): not again for this save
	f.status.Store(400)
	a.checkFile(saved, true)
	a.s.Files[saved].TryAt = 0
	a.checkFile(saved, false)
	if f.uploads.Load() != 2 {
		t.Errorf("uploads after a 400 = %d, want 2", f.uploads.Load())
	}
	// not a Margin file: nothing sent
	os.WriteFile(saved, []byte("SomethingElse = {}\n"), 0o644)
	newer := time.Now().Add(-30 * time.Second)
	os.Chtimes(saved, newer, newer)
	a.checkFile(saved, true)
	if f.uploads.Load() != 2 {
		t.Errorf("sent a file that isn't Margin's")
	}
}

func TestPrices(t *testing.T) {
	f := newFake(t)
	wow, _ := fakeWow(t)
	a := newApp(t, wow)
	out := filepath.Join(addonDir(wow), "Prices.lua")
	a.getPrices(false)
	if b, _ := os.ReadFile(out); !strings.HasPrefix(string(b), "-- Margin Tools price file") {
		t.Fatalf("Prices.lua not written")
	}
	if a.s.PricesFor != time.Now().UTC().Format("2006-01-02") || a.s.Problem != "" {
		t.Errorf("state: %q %q", a.s.PricesFor, a.s.Problem)
	}
	a.getPrices(false) // unchanged: a 304, nothing rewritten
	if f.gets.Load() != 2 {
		t.Errorf("gets = %d", f.gets.Load())
	}
	// a bad download never replaces good prices
	for _, bad := range []string{"<html>404</html>", priceFile("2020-01-01", 200*1024), priceFile(time.Now().Format("2006-01-02"), 10),
		strings.TrimSuffix(priceFile(time.Now().Format("2006-01-02"), 200*1024), "}\n")} {
		os.WriteFile(out, []byte("-- good\n"), 0o644)
		f.prices.Store(bad)
		a.getPrices(true)
		if b, _ := os.ReadFile(out); string(b) != "-- good\n" {
			t.Errorf("a bad file replaced the prices: %.40q", bad)
		}
		if a.s.Problem == "" {
			t.Errorf("no problem shown for %.40q", bad)
		}
	}
	if _, err := os.Stat(out + ".margin-new"); err == nil {
		t.Errorf("left a temporary file behind")
	}
	// Margin Tools 1.8 (no MarginItems.lua) doesn't get the 1.9 file
	os.Remove(filepath.Join(addonDir(wow), "MarginItems.lua"))
	os.WriteFile(out, []byte("-- 1.8\n"), 0o644)
	f.prices.Store(priceFile(time.Now().Format("2006-01-02"), 200*1024))
	a.getPrices(true)
	if b, _ := os.ReadFile(out); string(b) != "-- 1.8\n" {
		t.Errorf("wrote 1.9 prices into a 1.8 addon")
	}
}

// Europe (12/26/2026): a European game gets Europe's prices, in the addon's own file for them; every other game is as before.
func TestPricesEurope(t *testing.T) {
	f := newFake(t)
	wow, _ := fakeWow(t)
	a := newApp(t, wow)
	us, eu := filepath.Join(addonDir(wow), "Prices.lua"), filepath.Join(addonDir(wow), "PricesEU.lua")
	config := func(portal string) {
		os.WriteFile(filepath.Join(wow, "WTF", "Config.wtf"), []byte("SET locale \"enGB\"\r\nSET portal \""+portal+"\"\r\nSET realmName \"\"\r\n"), 0o644)
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	today := time.Now().UTC().Format("2006-01-02")
	theirs := strings.Replace(priceFile(today, 200*1024), "MarginPrices = {", "if not (MarginUI and MarginUI.region and "+onlyEurope+"\nMarginPrices = {", 1)
	f.europe.Store(theirs)
	ours := f.prices.Load().(string)
	f.stamp.Store(sumOf([]byte(ours)))

	config("EU") // an addon before 2.0.8 has nowhere to put them: the US ones, as before
	a.getPrices(false)
	if _, err := os.Stat(eu); err == nil || read(us) != ours || f.euGets.Load() != 0 {
		t.Fatalf("an older addon got Europe's prices")
	}
	os.WriteFile(us, []byte("-- the release's\n"), 0o644)
	os.WriteFile(eu, []byte("-- the release's, for Europe\n"), 0o644)
	if s := a.getPrices(false); !strings.HasPrefix(s, "Updated") || read(eu) != theirs || read(us) != "-- the release's\n" {
		t.Fatalf("a European game: %q", s)
	}
	n := f.euGets.Load()
	if s := a.getPrices(false); !strings.HasPrefix(s, "Already") || f.euGets.Load() != n+1 {
		t.Errorf("unchanged: %q, %d requests", s, f.euGets.Load()-n)
	}
	// never a file for the other side: the US one there, or Europe's without its line
	for _, bad := range []string{ours, "<html>404</html>"} {
		f.europe.Store(bad)
		if s := a.getPrices(true); !strings.HasPrefix(s, "Kept your prices") || read(eu) != theirs {
			t.Errorf("a wrong file: %q", s)
		}
	}
	f.europe.Store("")
	if a.getPrices(true); read(eu) != theirs || a.s.Problem == "" {
		t.Errorf("no file on the site: %q", a.s.Problem)
	}
	// moved to the US (or anywhere else): the US file, and Europe's is left as it is
	for _, portal := range []string{"US", "KR", ""} {
		os.WriteFile(us, []byte("-- old\n"), 0o644)
		config(portal)
		if s := a.getPrices(false); !strings.HasPrefix(s, "Updated") || read(us) != ours || read(eu) != theirs || a.s.Problem != "" {
			t.Errorf("portal %q: %q", portal, s)
		}
	}
	f.prices.Store(theirs)
	f.stamp.Store(sumOf([]byte(theirs)))
	if s := a.getPrices(true); !strings.HasPrefix(s, "Kept your prices") || read(us) != ours {
		t.Errorf("Europe's file at the US address: %q", s)
	}
	os.Remove(filepath.Join(wow, "WTF", "Config.wtf"))
	if dir, name := priceFiles(wow); dir != "" || name != "Prices.lua" {
		t.Errorf("no settings file: %q %q", dir, name)
	}
}

// The small stamp file (0.1.9): the prices are downloaded only when the addon has other ones.
func TestPriceStamp(t *testing.T) {
	f := newFake(t)
	wow, _ := fakeWow(t)
	a := newApp(t, wow)
	out := filepath.Join(addonDir(wow), "Prices.lua")
	put := func(body string) { f.prices.Store(body); f.stamp.Store(sumOf([]byte(body)) + "\n") }
	step := func(what, want string, gets int32) {
		t.Helper()
		before := f.gets.Load()
		if s := a.getPrices(false); !strings.HasPrefix(s, want) || f.gets.Load()-before != gets {
			t.Errorf("%s: %q, %d downloads (want %q, %d)", what, s, f.gets.Load()-before, want, gets)
		}
	}
	has := func(body string) {
		t.Helper()
		if b, _ := os.ReadFile(out); string(b) != body {
			t.Errorf("the addon has other prices: %.60q", b)
		}
	}
	today := time.Now().UTC().Format("2006-01-02")
	one, two := priceFile(today, 200*1024), priceFile(today, 201*1024)
	put(one)
	step("the first prices", "Updated", 1)
	has(one)
	notes := len(a.s.Log)
	step("unchanged", "Already", 0)
	a.s.PriceTag = `"another server's tag"`
	step("unchanged, whatever the tag says", "Already", 0)
	if len(a.s.Log) != notes {
		t.Errorf("unchanged prices were noted as an update")
	}
	put(two)
	step("new prices", "Updated", 1)
	has(two)
	os.WriteFile(out, []byte("-- an addon update's older prices\n"), 0o644)
	step("an addon update put older ones back", "Updated", 1)
	has(two)
	// the stamp is new, the prices behind it still the old ones (the site's servers change over one by one)
	f.stamp.Store(sumOf([]byte(one)))
	step("half changed over", "Already", 1)
	has(two)
	f.prices.Store(one)
	step("changed over", "Updated", 1)
	has(one)
	// no usable stamp: the old way, by the file's tag
	for _, s := range []string{"", "<html>sign in to the wifi</html>", strings.Repeat("g", 64)} {
		f.stamp.Store(s)
		step("a stamp that isn't one", "Already", 1)
	}
	has(one)
	f.stamp.Store(sumOf([]byte(two)))
	f.prices.Store("<html>404</html>")
	step("a stamp with a bad file", "Kept your prices", 1)
	has(one)
	f.srv.Close()
	step("no connection", "Couldn't reach Margin for prices. Trying again in 10 minutes.", 0)
	has(one)
}

func TestPricesDue(t *testing.T) {
	now, min := time.Now().UnixMilli(), int64(60000)
	for _, c := range []struct {
		next int64
		want bool
	}{{0, true}, {now, true}, {now + 1, false}, {now + 10*min, false}, {now + 25*min, true}, {now - min, true}} {
		if pricesDue(c.next, now) != c.want {
			t.Errorf("next in %d ms: %v", c.next-now, !c.want)
		}
	}
}

func TestFindsWow(t *testing.T) {
	wow, saved := fakeWow(t)
	if !isWow(wow) || isWow(t.TempDir()) {
		t.Error("isWow")
	}
	if fs := savedFiles(wow); len(fs) != 1 || fs[0] != saved {
		t.Errorf("savedFiles = %v", fs)
	}
	if addonVersion(wow) != "1.9.5" {
		t.Errorf("version %q", addonVersion(wow))
	}
}

// After an upload the tray redraws; a redraw that takes the state's lock must not hang the app (it did, 12/20/2026).
func TestNoHangOnRedraw(t *testing.T) {
	newFake(t)
	wow, saved := fakeWow(t)
	a := newApp(t, wow)
	a.listen(func() { _ = a.view() })
	done := make(chan bool)
	go func() { a.checkFile(saved, false); a.getPrices(true); done <- true }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("hung after an upload")
	}
}

// MARGIN_REAL_PRICES (optional): the site's real addon-prices.lua passes the app's checks.
func TestRealPriceFile(t *testing.T) {
	p := os.Getenv("MARGIN_REAL_PRICES")
	if p == "" {
		t.Skip("no MARGIN_REAL_PRICES")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := goodPrices(b); err != nil {
		t.Error(err)
	}
}

// Opening the app sends a save it hasn't sent, without waiting out the hour; not one it already sent, and not while paused.
func TestSendOnOpen(t *testing.T) {
	f := newFake(t)
	wow, saved := fakeWow(t)
	a := newApp(t, wow)
	a.checkFile(saved, false)
	newer := time.Now().Add(-20 * time.Second)
	os.Chtimes(saved, newer, newer)
	a.checkFile(saved, false)
	if f.uploads.Load() != 1 {
		t.Fatalf("a newer save went before the hour")
	}
	a.s.Paused = true
	a.onOpen()
	a.checkFile(saved, false)
	if f.uploads.Load() != 1 {
		t.Errorf("sent on open while paused")
	}
	a.s.Paused = false
	a.onOpen()
	a.checkFile(saved, false)
	if f.uploads.Load() != 2 {
		t.Errorf("opening didn't send the unsent save")
	}
	a.onOpen()
	a.checkFile(saved, false)
	if f.uploads.Load() != 2 {
		t.Errorf("opening sent the same save again")
	}
}

// Today: a line that repeats (Prices updated, twice an hour) shows once, at its latest time.
func TestTodayRepeatsOnce(t *testing.T) {
	newFake(t)
	wow, _ := fakeWow(t)
	a := newApp(t, wow)
	for _, s := range []string{"Sent your file: 2 prices", "Prices updated", "Prices updated", "The game saved your file", "Prices updated"} {
		a.s.note(s)
	}
	v := a.view()
	var texts []string
	for _, e := range v.Log {
		texts = append(texts, strings.SplitN(e.Text, "\t", 2)[1])
	}
	want := "Prices updated|The game saved your file|Sent your file: 2 prices"
	if strings.Join(texts, "|") != want {
		t.Errorf("today = %q, want %q", strings.Join(texts, "|"), want)
	}
}

// Get prices now and Send now answer every click: what happened, and red only when something failed.
func TestClickAnswers(t *testing.T) {
	f := newFake(t)
	wow, saved := fakeWow(t)
	a := newApp(t, wow)
	got := func(what string) said {
		a.act(what)
		return a.said[what]
	}
	if s := got("prices"); !strings.HasPrefix(s.Text, "Updated") || s.Bad {
		t.Errorf("first prices: %+v", s)
	}
	if s := got("prices"); s.Text != "Already up to date" || s.Bad {
		t.Errorf("unchanged prices: %+v", s)
	}
	f.prices.Store("<html>404</html>")
	a.s.PriceTag = ""
	if s := got("prices"); !s.Bad || !strings.Contains(s.Text, "Kept your prices") {
		t.Errorf("a bad price file: %+v", s)
	}
	if s := got("send"); s.Text != "Sent: 3 dungeon runs · 41 nodes · 1,203 prices" || s.Bad {
		t.Errorf("first send: %+v", s)
	}
	if s := got("send"); !strings.HasPrefix(s.Text, "Already sent at ") || s.Bad {
		t.Errorf("the same save again: %+v", s)
	}
	newer := time.Now().Add(-20 * time.Second)
	os.Chtimes(saved, newer, newer)
	f.status.Store(429)
	if s := got("send"); !strings.HasPrefix(s.Text, "Too soon for Margin. Sends itself at ") || s.Bad {
		t.Errorf("too soon: %+v", s)
	}
	f.status.Store(500)
	if s := got("send"); !s.Bad || !strings.Contains(s.Text, "(500)") {
		t.Errorf("a server error: %+v", s)
	}
	os.Remove(saved)
	if s := got("send"); s.Text != "No saved file yet: /reload in game first." {
		t.Errorf("no file: %+v", s)
	}
	if len(a.view().Said) == 0 {
		t.Errorf("the window doesn't get the answer")
	}
}

// 12/20/2026: the save as the game closes, and a save with a new dungeon run, go at once; others wait out the hour.
func TestSendAtOnce(t *testing.T) {
	f := newFake(t)
	wow, saved := fakeWow(t)
	a := newApp(t, wow)
	save := func(text string, ago time.Duration) {
		if text != "" {
			os.WriteFile(saved, []byte(text), 0o644)
		}
		at := time.Now().Add(-ago)
		os.Chtimes(saved, at, at)
	}
	base, _ := os.ReadFile("testdata/tricky.lua")
	a.checkFile(saved, false)
	if f.uploads.Load() != 1 {
		t.Fatal("first save not sent")
	}
	// an ordinary save (same runs) with the game open: waits for the hour
	save(strings.Replace(string(base), "1796720386", "1796720999", 1), 50*time.Second)
	a.checkFile(saved, false)
	if f.uploads.Load() != 1 {
		t.Errorf("an ordinary save went before the hour")
	}
	// the game closes: that save goes now (it was already read)
	*gameOpen = false
	a.checkFile(saved, false)
	if f.uploads.Load() != 2 {
		t.Errorf("the save as the game closed didn't go")
	}
	*gameOpen = true
	// a new dungeon run in a save: at once, game open or not
	save(strings.Replace(string(base), "3151", "2999", 1), 40*time.Second)
	a.checkFile(saved, false)
	if f.uploads.Load() != 3 {
		t.Errorf("a save with a new run waited")
	}
	// after a failed send, neither reason hurries it (no retry every 5 seconds)
	f.status.Store(429)
	save(strings.Replace(string(base), "3151", "2888", 1), 30*time.Second)
	a.checkFile(saved, false)
	*gameOpen = false
	for i := 0; i < 3; i++ {
		a.checkFile(saved, false)
	}
	if n := f.uploads.Load(); n != 4 {
		t.Errorf("after a 429: %d sends, want 4 (one try, then wait)", n)
	}
	// paused: nothing, closed game or not
	a.s.Paused, a.s.Files[saved].Wait, a.s.Files[saved].TryAt = true, 0, 0
	f.status.Store(200)
	a.checkFile(saved, false)
	if f.uploads.Load() != 4 {
		t.Errorf("sent while paused")
	}
}

// 12/21/2026: a save's line never shows the account folder; several accounts are told apart as 1 and 2.
func TestSavedLine(t *testing.T) {
	newFake(t)
	wow, saved := fakeWow(t)
	a := newApp(t, wow)
	a.checkFile(saved, false)
	if got := a.s.Log[0].Text; got != "The game saved your file" {
		t.Errorf("one account: %q", got)
	}
	second := filepath.Join(wow, "WTF", "Account", "99999#1", "SavedVariables", "MarginScanner.lua")
	os.MkdirAll(filepath.Dir(second), 0o755)
	b, _ := os.ReadFile(saved)
	os.WriteFile(second, b, 0o644)
	all := savedFiles(wow)
	if one, two := savedLine(saved, all), savedLine(second, all); one != "The game saved your file (account 1)" || two != "The game saved your file (account 2)" {
		t.Errorf("two accounts: %q, %q", one, two)
	}
	if got := savedLine("elsewhere", all); got != "The game saved your file" {
		t.Errorf("a file not in the list: %q", got)
	}
}

// Lines stored by 0.1.5 and older lose the number when the app starts; other lines stay as they are.
func TestOldLinesCleaned(t *testing.T) {
	t.Setenv("MARGIN_APP_DIR", t.TempDir())
	s := loadState()
	for _, l := range []string{"The game saved your file (12345#1)", "The game saved your file (OLD NAME)", "The game saved your file (account 2)",
		"The game saved your file", "Sent your file: 2 prices", "Nothing new to send yet (Nothing to send)"} {
		s.note(l)
	}
	s.save()
	var got []string
	for _, e := range loadState().Log {
		got = append(got, e.Text)
	}
	want := "The game saved your file|The game saved your file|The game saved your file (account 2)|The game saved your file|Sent your file: 2 prices|Nothing new to send yet (Nothing to send)"
	if strings.Join(got, "|") != want {
		t.Errorf("got %q", got)
	}
}
