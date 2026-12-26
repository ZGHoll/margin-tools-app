package main

// Fresh prices for the addon: the hourly update publishes margintools.app/addon-prices.lua, the same file as the
// addon's Prices.lua (made by addon/prices_lua.py), and beside it addon-prices.txt, that file's SHA-256 (64 letters).
// The app reads the small one every 10 minutes and downloads the prices (about 2 MB) only when the addon has others;
// the game reads them on the next /reload. Europe has its own auction houses and its own two files, under eu/: a European
// game gets those, as the addon's PricesEU.lua.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const priceEvery = 10 * time.Minute

var priceDate = regexp.MustCompile(`(?m)^  date = "(\d{4}-\d{2}-\d{2})",$`)

var priceSum = regexp.MustCompile(`^[0-9a-f]{64}$`)

// pricesDue: the wait is over, or the clock was set back or an older version left a longer one.
func pricesDue(next, now int64) bool { return now >= next || next-now > priceEvery.Milliseconds() }

func sumOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

var portalEU = regexp.MustCompile(`(?mi)^[ \t]*SET[ \t]+portal[ \t]+"EU"`)

// The line at the top of Europe's file that leaves it alone in any other game (addon/prices_lua.py writes it).
const onlyEurope = `MarginUI.region() == "eu") then return end`

// priceFiles: where this game's prices are on the site, and the addon's file they go in. European with an addon that
// has a file for it (Margin Tools 2.0.8); the game's own settings say where it plays (WTF\Config.wtf, "portal").
func priceFiles(wow string) (dir, name string) {
	if b, err := os.ReadFile(filepath.Join(wow, "WTF", "Config.wtf")); err == nil && portalEU.Match(b) {
		if _, err := os.Stat(filepath.Join(addonDir(wow), "PricesEU.lua")); err == nil {
			return "/eu", "PricesEU.lua"
		}
	}
	return "", "Prices.lua"
}

// priceStamp reads the site's addon-prices.txt: "" when there's none (or it isn't one), an error with no connection.
func priceStamp(dir string) (string, error) {
	req, _ := http.NewRequest("GET", fmt.Sprintf("%s%s/addon-prices.txt?t=%d", siteURL, dir, time.Now().Unix()/60), nil)
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 200))
	if s := strings.TrimSpace(string(b)); err == nil && resp.StatusCode == 200 && priceSum.MatchString(s) {
		return s, nil
	}
	return "", nil
}

// goodPrices: the whole file arrived and it's the addon's price file, not an error page or half a download.
func goodPrices(b []byte) (string, error) {
	t := string(b)
	if !strings.HasPrefix(t, "-- Margin Tools price file") || !strings.Contains(t, "\nMarginPrices = {\n") || !strings.HasSuffix(t, "\n}\n") {
		return "", fmt.Errorf("not a whole price file")
	}
	m := priceDate.FindStringSubmatch(t)
	if m == nil {
		return "", fmt.Errorf("no date in the price file")
	}
	d, err := time.Parse("2006-01-02", m[1])
	if err != nil || time.Since(d) > 3*24*time.Hour {
		return "", fmt.Errorf("the price file is from %s", m[1])
	}
	if len(b) < 100*1024 {
		return "", fmt.Errorf("the price file is too small")
	}
	return m[1], nil
}

// writeFile replaces a file all at once (a half-written Prices.lua would break the addon at the next /reload).
func writeFile(path string, b []byte) error {
	tmp := path + ".margin-new"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// getPrices fetches the price file and writes it when it's new. force: "Get prices now" (ignores the saved ETag).
// getPrices returns what happened, in a few words, for the window (empty when it didn't try).
func (a *app) getPrices(force bool) string {
	a.s.mu.Lock()
	wow, tag, on := a.s.Wow, a.s.PriceTag, a.s.Prices
	a.s.NextPrice = time.Now().Add(priceEvery).UnixMilli()
	a.s.mu.Unlock()
	if wow == "" || (!on && !force) {
		return ""
	}
	if addonVersion(wow) == "" {
		return a.problem("Margin Tools isn't installed in this WoW folder.")
	}
	if !readsExtras(wow) {
		return a.problem("Margin Tools 1.9 or newer is needed for hourly prices. Update the addon.")
	}
	a.busy(true)
	defer a.busy(false)
	noAnswer := fmt.Sprintf("Couldn't reach Margin for prices. Trying again in %d minutes.", int(priceEvery.Minutes()))
	dir, name := priceFiles(wow)
	out, have := filepath.Join(addonDir(wow), name), ""
	if b, err := os.ReadFile(out); err == nil {
		have = sumOf(b) // what the addon has now: an addon update may have put older prices back
	}
	stamp, err := priceStamp(dir)
	if err != nil {
		return a.problem(noAnswer)
	}
	if stamp != "" && stamp == have {
		a.ok()
		return "Already up to date"
	}
	if stamp != "" {
		tag = "" // the site has other prices than the addon: get them, whatever was downloaded last
	}
	req, _ := http.NewRequest("GET", fmt.Sprintf("%s%s/addon-prices.lua?t=%d", siteURL, dir, time.Now().Unix()/60), nil)
	req.Header.Set("User-Agent", userAgent)
	if tag != "" {
		req.Header.Set("If-None-Match", tag) // (Get prices now too: an unchanged file isn't downloaded again)
	}
	resp, err := client.Do(req)
	if err != nil {
		return a.problem(noAnswer)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified || (tag != "" && resp.Header.Get("ETag") == tag) {
		a.ok()
		return "Already up to date"
	}
	if resp.StatusCode != 200 {
		return a.problem(fmt.Sprintf("Margin's price file isn't available right now (%d).", resp.StatusCode))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return a.problem(fmt.Sprintf("The price download stopped part way. Trying again in %d minutes.", int(priceEvery.Minutes())))
	}
	date, err := goodPrices(b)
	if err == nil && (dir != "") != bytes.Contains(b[:min(len(b), 2000)], []byte(onlyEurope)) {
		err = fmt.Errorf("the price file is for another region")
	}
	if err != nil {
		return a.problem("Kept your prices: " + err.Error() + ".")
	}
	if sumOf(b) == have { // (the new file isn't on every one of the site's servers yet, or there's no stamp)
		a.s.mu.Lock()
		a.s.PriceTag = resp.Header.Get("ETag")
		a.s.save()
		a.s.mu.Unlock()
		a.ok()
		return "Already up to date"
	}
	if err := writeFile(out, b); err != nil {
		return a.problem("Couldn't write " + name + " in the addon folder: " + err.Error())
	}
	a.s.mu.Lock()
	a.s.PricesAt, a.s.PricesFor, a.s.PriceTag, a.s.Problem = time.Now().UnixMilli(), date, resp.Header.Get("ETag"), ""
	a.s.note("Prices updated")
	a.s.save()
	a.s.mu.Unlock()
	a.changed()
	return "Updated · /reload in game to use them"
}

func (a *app) problem(p string) string {
	a.s.mu.Lock()
	a.s.Problem = p
	a.s.save()
	a.s.mu.Unlock()
	a.changed()
	return p
}

func (a *app) ok() {
	a.s.mu.Lock()
	a.s.Problem = ""
	a.s.mu.Unlock()
	a.changed()
}
