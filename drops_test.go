package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const dropsFile = `MarginScannerDB = {
["gold"] = {
["house"] = "1:113",
["drops"] = {
{
["t"] = 1800000000,
["id"] = 901,
["n"] = "Edgemaster's \"Old\" {Handguards}",
["q"] = 4,
["b"] = 1,
["v"] = 13512345,
}, -- [1]
{
["t"] = 1800000100, ["n"] = "Raid Epic", ["q"] = 4,
},
{
["t"] = 1799800000, ["n"] = "Ep\195\169e", ["q"] = 3, ["v"] = 4200,
},
{
["t"] = 1799000000, ["n"] = "Old Epic", ["q"] = 4,
},
{ ["q"] = 4, },
"not a drop",
},
["runs"] = {},
},
["ledger"] = { ["drops"] = { { ["t"] = 1800000000, ["n"] = "Wrong place" } } },
}
`

func TestDrops(t *testing.T) {
	d := readDrops(dropsFile)
	if len(d) != 4 {
		t.Fatalf("%d drops, want 4: %v", len(d), d)
	}
	now := time.Unix(1800000200, 0).UTC()
	rows := lootRows(map[string][]drop{"one": d, "two": {{At: 1800000150, Name: "Other account", Quality: 4}}}, now)
	var names []string
	for _, r := range rows {
		names = append(names, r.Name)
	}
	if got := strings.Join(names, "|"); got != `Other account|Raid Epic|Edgemaster's "Old" {Handguards}|Epée` {
		t.Error("newest first, 7 days, names as written:", got)
	}
	e := rows[2]
	if e.Price != "about 1,351g" || !e.BoE || e.When != time.Unix(1800000000, 0).UTC().Format("3:04 PM") {
		t.Errorf("%+v", e)
	}
	if rows[1].Price != "" || rows[1].BoE {
		t.Errorf("a soulbound epic has no price: %+v", rows[1])
	}
	if rows[3].Price != "about 42s" || rows[3].When != time.Unix(1799800000, 0).UTC().Format("01/02") {
		t.Errorf("an older one shows its date: %+v", rows[3])
	}
	for _, bad := range []string{"", "MarginScannerDB = {", "MarginScannerDB = { [\"gold\"] = { [\"drops\"] = {", "MarginScannerDB = {\n[\"gold\"] = 5,\n}"} {
		if n := len(readDrops(bad)); n != 0 {
			t.Errorf("%q: %d drops", bad, n)
		}
	}
	if len(lootRows(nil, now)) != 0 {
		t.Error("no files, no rows")
	}
}

func TestDropsStayHome(t *testing.T) {
	got, ok := trimFile(dropsFile)
	if !ok || !strings.Contains(got, `["runs"]`) {
		t.Fatal("not read")
	}
	for _, s := range []string{"drops", "Edgemaster", "Raid Epic"} {
		if strings.Contains(got, s) {
			t.Errorf("sent %q", s)
		}
	}
}

func TestDropsFromTheGame(t *testing.T) {
	t.Setenv("MARGIN_APP_DIR", t.TempDir())
	wow := t.TempDir()
	dir := filepath.Join(wow, "WTF", "Account", "ONE", "SavedVariables")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "MarginScanner.lua")
	write := func(name string) {
		s := strings.ReplaceAll(dropsFile, "1800000100", strconv.FormatInt(time.Now().Unix(), 10))
		if err := os.WriteFile(path, []byte(strings.ReplaceAll(s, "Raid Epic", name)), 0o644); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-time.Minute)
		_ = os.Chtimes(path, old, old)
	}
	write("First")
	a := &app{s: loadState(), kick: make(chan bool, 1)}
	a.s.Wow, a.s.Started, a.s.Uploads = wow, true, false
	a.loadDrops()
	if v := a.view(); len(v.Loot) != 1 || v.Loot[0].Name != "First" {
		t.Fatalf("at the start: %+v", v.Loot)
	}
	a.checkFile(path, false)
	write("Second")
	next := time.Now().Add(-10 * time.Second)
	_ = os.Chtimes(path, next, next)
	a.checkFile(path, false)
	if v := a.view(); len(v.Loot) != 1 || v.Loot[0].Name != "Second" {
		t.Fatalf("after a save, uploads off: %+v", v.Loot)
	}
	a.s.mu.Lock()
	a.s.save()
	a.s.mu.Unlock()
	if b, _ := os.ReadFile(filepath.Join(stateDir(), "state.json")); strings.Contains(string(b), "Second") {
		t.Error("state.json keeps game data")
	}
}
