package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const cdsFile = `MarginScannerDB = {
["gold"] = {
["acctId"] = "k3j9x0a1b2c3",
["cds"] = {
["Thornwick Vale-Forever"] = {
["mooncloth"] = {
["name"] = "Mooncloth",
["readyAt"] = 1800000000,
["icon"] = 132904,
},
["r:Transmute: Arcanite"] = {
["readyAt"] = 1800003600,
["name"] = "Transmute: Arcanite",
},
["transmute"] = "old",
["broken"] = { ["name"] = "No time" },
},
["Ep\195\169e \"Q\"-Forever"] = {
["salt"] = { ["name"] = "Salt Shaker", ["readyAt"] = 1799990000, ["icon"] = "Interface\\Icons\\INV_Egg_05" },
},
["Empty-Forever"] = {},
},
["ledger"] = { ["Thornwick Vale-Forever"] = { ["gold"] = 123456 } },
},
["cds"] = { ["Wrong place-Forever"] = { ["x"] = { ["name"] = "X", ["readyAt"] = 1 } } },
}
`

func TestReadCooldowns(t *testing.T) {
	c := readCooldowns(cdsFile)
	if len(c) != 2 {
		t.Fatalf("%d characters, want 2: %v", len(c), c)
	}
	th := c["Thornwick Vale-Forever"]
	if len(th) != 2 || th["mooncloth"] != (cooldown{"Mooncloth", 1800000000, "132904"}) || th["r:Transmute: Arcanite"].ReadyAt != 1800003600 {
		t.Errorf("%+v", th)
	}
	if e := c[`Epée "Q"-Forever`]["salt"]; e.Icon != `Interface\Icons\INV_Egg_05` || e.Name != "Salt Shaker" {
		t.Errorf("%+v", c)
	}
	if readCooldowns("nothing") != nil || len(readCooldowns(`MarginScannerDB = { ["gold"] = {} }`)) != 0 {
		t.Error("no cds")
	}
}

func TestAccountsLua(t *testing.T) {
	files := []string{"a", "b"}
	cds := map[string]map[string]map[string]cooldown{"b": readCooldowns(cdsFile)}
	got := accountsLua(files, cds, map[string]int64{"a": 10, "b": 20}, map[string]string{"b": readAccountID(cdsFile)})
	for _, want := range []string{
		"{ n = 1, saved = 10, cds = {\n  } },",
		`{ n = 2, id = "k3j9x0a1b2c3", saved = 20, cds = {`,
		`app = "` + appVersion + `", files = 2,`,
		`["Ep` + "\u00e9" + `e \"Q\"-Forever"] = {`,
		`["mooncloth"] = { name = "Mooncloth", readyAt = 1800000000, icon = 132904 },`,
		`icon = "Interface\\Icons\\INV_Egg_05" },`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "ledger") || strings.Contains(got, "123456") || strings.Contains(got, "Wrong place") {
		t.Error("more than cooldowns went in")
	}
	if accountsLua(files, cds, map[string]int64{"a": 10, "b": 20}, map[string]string{"b": readAccountID(cdsFile)}) != got {
		t.Error("the same cooldowns made another file")
	}
}

// Two accounts: Accounts.lua appears in the addon folder with the second account's characters, and isn't rewritten
// while nothing changed. One account left: only that one is in it.
func TestShareCooldowns(t *testing.T) {
	wow, saved := fakeWow(t)
	other := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(saved))), "ZZZ", "SavedVariables", "MarginScanner.lua")
	os.MkdirAll(filepath.Dir(other), 0o755)
	os.WriteFile(other, []byte(cdsFile), 0o644)
	a := newApp(t, wow)
	out := filepath.Join(addonDir(wow), "Accounts.lua")
	a.shareCooldowns(wow)
	if _, err := os.Stat(out); err == nil {
		t.Fatal("written before the files were read")
	}
	a.loadDrops()
	b, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(b), "Thornwick Vale-Forever") || !strings.Contains(string(b), "n = 2,") {
		t.Fatalf("%v\n%s", err, b)
	}
	os.WriteFile(out, []byte("-- changed by hand"), 0o644)
	a.shareCooldowns(wow)
	if b2, _ := os.ReadFile(out); string(b2) != string(b) {
		t.Error("an update that took it away wasn't put right")
	}
	os.RemoveAll(filepath.Dir(filepath.Dir(other)))
	a.loadDrops()
	if b3, _ := os.ReadFile(out); strings.Contains(string(b3), "Thornwick") || !strings.Contains(string(b3), "files = 1,") {
		t.Errorf("one account left:\n%s", b3)
	}
	// a file that couldn't be read at the start is read the next time round
	a.mu.Lock()
	a.cds, a.cdSaved, a.cdIDs = nil, nil, nil
	a.mu.Unlock()
	os.WriteFile(saved, []byte(cdsFile), 0o644)
	a.shareCooldowns(wow)
	if b4, _ := os.ReadFile(out); !strings.Contains(string(b4), "Thornwick") {
		t.Errorf("not read again:\n%s", b4)
	}
}

// Before Start is clicked the app only looks: nothing is written into the addon's folder (12/26/2026).
func TestNoCooldownsBeforeStart(t *testing.T) {
	wow, saved := fakeWow(t)
	os.WriteFile(saved, []byte(cdsFile), 0o644)
	a := newApp(t, wow)
	a.s.Started = false
	a.loadDrops()
	out := filepath.Join(addonDir(wow), "Accounts.lua")
	if _, err := os.Stat(out); err == nil {
		t.Fatal("written before Start")
	}
	a.s.Started = true
	a.shareCooldowns(wow)
	if b, _ := os.ReadFile(out); !strings.Contains(string(b), "Thornwick") {
		t.Errorf("not written after Start:\n%s", b)
	}
}

// "Couldn't write Accounts.lua" goes away once the file is right, whoever got it there.
func TestCooldownProblemClears(t *testing.T) {
	wow, saved := fakeWow(t)
	os.WriteFile(saved, []byte(cdsFile), 0o644)
	a := newApp(t, wow)
	a.loadDrops()
	a.s.Problem = "Couldn't write Accounts.lua in the addon folder: in use"
	a.shareCooldowns(wow)
	if a.s.Problem != "" {
		t.Errorf("still says %q", a.s.Problem)
	}
	a.s.Problem = "Couldn't reach Margin to send your file. Trying again in 10 minutes."
	a.shareCooldowns(wow)
	if a.s.Problem == "" {
		t.Error("took another problem away")
	}
}

// The cooldowns are written before the file goes up: a slow upload mustn't hold them back.
func TestCooldownsBeforeUpload(t *testing.T) {
	f := newFake(t)
	wow, saved := fakeWow(t)
	a := newApp(t, wow)
	a.loadDrops()
	b, _ := os.ReadFile(saved)
	text := strings.Replace(string(b), `["gold"] = {`, `["gold"] = {
["cds"] = { ["Thornwick-"] = { ["mooncloth"] = { ["name"] = "Mooncloth", ["readyAt"] = 1800000000 } } },`, 1)
	if !strings.Contains(text, "Thornwick-") {
		t.Fatal("the test file has no gold table")
	}
	os.WriteFile(saved, []byte(text), 0o644)
	old := time.Now().Add(-time.Minute)
	os.Chtimes(saved, old, old)
	a.checkFile(saved, false)
	if f.uploads.Load() != 1 {
		t.Fatalf("uploads = %d", f.uploads.Load())
	}
	if got, _ := os.ReadFile(filepath.Join(addonDir(wow), "Accounts.lua")); !strings.Contains(string(got), "Thornwick-") {
		t.Errorf("not written with the save itself:\n%s", got)
	}
}
