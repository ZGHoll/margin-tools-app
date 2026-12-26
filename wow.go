package main

// Finding World of Warcraft: Forever and Margin's files in it. Only Margin's own saved file and its addon folder are
// ever read or written, and one line of WTF\Config.wtf read: the region it plays in (prices.go).

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// Places to look, most likely first. The Battle.net install path is in the registry; Forever lives in _forever_.
func wowCandidates() []string {
	var out []string
	for _, key := range []string{`SOFTWARE\WOW6432Node\Blizzard Entertainment\World of Warcraft`, `SOFTWARE\Blizzard Entertainment\World of Warcraft`} {
		if k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE); err == nil {
			if p, _, err := k.GetStringValue("InstallPath"); err == nil && p != "" {
				root := filepath.Clean(p)
				// InstallPath points at a flavour folder (_retail_, _classic_...): Forever sits beside it
				out = append(out, filepath.Join(filepath.Dir(root), "_forever_"), filepath.Join(root, "_forever_"))
			}
			k.Close()
		}
	}
	for _, d := range []string{"C", "D", "E", "F"} {
		out = append(out, d+`:\World of Warcraft\_forever_`, d+`:\Program Files (x86)\World of Warcraft\_forever_`,
			d+`:\Program Files\World of Warcraft\_forever_`, d+`:\Games\World of Warcraft\_forever_`)
	}
	return out
}

// isWow: a Forever folder has Interface\AddOns or WTF in it.
func isWow(dir string) bool {
	for _, sub := range []string{`Interface\AddOns`, "WTF"} {
		if st, err := os.Stat(filepath.Join(dir, sub)); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

func findWow() string {
	for _, c := range wowCandidates() {
		if isWow(c) {
			return c
		}
	}
	return ""
}

// savedFiles: MarginScanner.lua for each WoW account on this PC.
func savedFiles(wow string) []string {
	m, _ := filepath.Glob(filepath.Join(wow, "WTF", "Account", "*", "SavedVariables", "MarginScanner.lua"))
	return m
}

func addonDir(wow string) string { return filepath.Join(wow, "Interface", "AddOns", "MarginScanner") }

// addonVersion reads "## Version:" from the addon's .toc ("" when Margin Tools isn't installed).
func addonVersion(wow string) string {
	b, err := os.ReadFile(filepath.Join(addonDir(wow), "MarginScanner.toc"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "## Version:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "## Version:"))
		}
	}
	return ""
}

// readsExtras: 1.9's addon (MarginItems.lua) reads the full price file the site publishes.
func readsExtras(wow string) bool {
	_, err := os.Stat(filepath.Join(addonDir(wow), "MarginItems.lua"))
	return err == nil
}

// savedLine: the activity line for a save. Several accounts are told apart as 1, 2... in the folders' own order;
// their real names (numbers, for WoW) mean nothing to anyone and are never written down.
func savedLine(path string, all []string) string {
	if len(all) > 1 {
		for i, f := range all { // (savedFiles comes sorted)
			if strings.EqualFold(f, path) {
				return fmt.Sprintf("%s (account %d)", savedText, i+1)
			}
		}
	}
	return savedText
}

const savedText = "The game saved your file"

var plainAccount = regexp.MustCompile(`^ \(account \d+\)$`)

// cleanLine: lines written before 0.1.6 have the account folder's name in them; it's dropped.
func cleanLine(text string) string {
	if rest, ok := strings.CutPrefix(text, savedText); ok && !plainAccount.MatchString(rest) {
		return savedText
	}
	return text
}
