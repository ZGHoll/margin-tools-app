package main

// Fresh prices for the addon: the hourly update publishes margintools.app/addon-prices.lua, the same file as the
// addon's Prices.lua (made by addon/prices_lua.py). The app checks it every 30 minutes (an unchanged file costs
// one small "not modified" reply) and puts a newer one in the addon folder; the game reads it on the next /reload.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const priceEvery = 30 * time.Minute

var priceDate = regexp.MustCompile(`(?m)^  date = "(\d{4}-\d{2}-\d{2})",$`)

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
	req, _ := http.NewRequest("GET", fmt.Sprintf("%s/addon-prices.lua?t=%d", siteURL, time.Now().Unix()/60), nil)
	req.Header.Set("User-Agent", userAgent)
	if tag != "" {
		req.Header.Set("If-None-Match", tag) // (Get prices now too: an unchanged file isn't downloaded again)
	}
	resp, err := client.Do(req)
	if err != nil {
		return a.problem("Couldn't reach Margin for prices. Trying again in 30 minutes.")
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
		return a.problem("The price download stopped part way. Trying again in 30 minutes.")
	}
	date, err := goodPrices(b)
	if err != nil {
		return a.problem("Kept your prices: " + err.Error() + ".")
	}
	if err := writeFile(filepath.Join(addonDir(wow), "Prices.lua"), b); err != nil {
		return a.problem("Couldn't write Prices.lua in the addon folder: " + err.Error())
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
