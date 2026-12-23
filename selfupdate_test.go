package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func zipOf(name, body string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create(name)
	_, _ = w.Write([]byte(body))
	z.Close()
	return b.Bytes()
}

func shaOf(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestDownloadZip(t *testing.T) {
	good := zipOf(exeInZip, "MZ new")
	body, status, to := good, 200, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v9.0/MarginTools.zip" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		if to != "" {
			http.Redirect(w, r, to, 302)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	was := downloadBase
	downloadBase = srv.URL + "/"
	defer func() { downloadBase = was }()
	n := newer{Version: "9.0", SHA: shaOf(good)}
	got, err := downloadZip(n, func(int) {})
	if err != nil || !bytes.Equal(got, good) {
		t.Fatal(err)
	}
	if bin, err := exeFrom(got); err != nil || string(bin) != "MZ new" {
		t.Errorf("%q %v", bin, err)
	}
	body = append(append([]byte{}, good...), 0)
	if _, err := downloadZip(n, func(int) {}); err != errWrongFile {
		t.Error("a changed file was accepted:", err)
	}
	body, status = good, 404
	if _, err := downloadZip(n, func(int) {}); err == nil {
		t.Error("a missing file was accepted")
	}
	status = 200
	for _, to = range []string{"https://evil.com/MarginTools.zip", "http://github.com/x", "https://evilgithubusercontent.com/x", "https://github.com.evil.com/x"} {
		if _, err := downloadZip(n, func(int) {}); err == nil {
			t.Error("followed", to)
		}
	}
	to = ""
	for _, bad := range []newer{{Version: "9.0"}, {Version: "../x", SHA: n.SHA}, {Version: "9.0", SHA: "abc"}} {
		if _, err := downloadZip(bad, func(int) {}); err != errWrongFile {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestExeFrom(t *testing.T) {
	for name, b := range map[string][]byte{"not a zip": []byte("x"), "no exe": zipOf("MarginTools/other.exe", "MZ"), "elsewhere": zipOf("../MarginTools/MarginTools.exe", "MZ"),
		"not a program": zipOf(exeInZip, "<html>")} {
		if _, err := exeFrom(b); err == nil {
			t.Error("accepted:", name)
		}
	}
}

func TestSwapExe(t *testing.T) {
	dir := t.TempDir()
	exe, read := filepath.Join(dir, "Margin.exe"), func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	_ = os.WriteFile(exe, []byte("old"), 0o755)
	_ = os.WriteFile(previousExe(exe), []byte("older"), 0o755)
	undo, err := swapExe(exe, []byte("new"))
	if err != nil || read(exe) != "new" || read(previousExe(exe)) != "old" {
		t.Fatal(err, read(exe), read(previousExe(exe)))
	}
	if err := undo(); err != nil || read(exe) != "old" {
		t.Error(err, read(exe))
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("files left behind: %v", left)
	}
	if _, err := swapExe(filepath.Join(dir, "gone", "Margin.exe"), []byte("new")); err == nil {
		t.Error("no folder, no error")
	}
}

// The prompt: once per start, the window by itself once per version, never over the game or the first screen.
func TestOfferUpdate(t *testing.T) {
	sha := strings.Repeat("a", 64)
	playing := false
	a := newApp(t, t.TempDir())
	gameOpen = &playing
	a.s.Started = true
	opened := 0
	offer := func() bool { a.asking = false; a.offerUpdate(func() { opened++ }); return a.view().Asking }
	if offer() || opened != 0 {
		t.Error("nothing newer, but it asked")
	}
	a.newer = readUpdate([]byte(`{"version":"99.0","url":"https://margintools.app/client"}`))
	if offer() || a.view().OneClick {
		t.Error("asked without a fingerprint to check")
	}
	a.newer = readUpdate([]byte(`{"version":"99.0","url":"https://margintools.app/client","sha256":"` + strings.ToUpper(sha) + `"}`))
	a.s.Started = false
	if offer() || opened != 0 {
		t.Error("asked over the first screen")
	}
	a.s.Started, playing = true, true
	if !offer() || opened != 0 {
		t.Error("the game is running: ask in the window, don't open it")
	}
	playing = false
	if !offer() || opened != 1 {
		t.Error("the window opens for a new version", opened)
	}
	a.do("later", "")
	if v := a.view(); v.Asking || !v.OneClick {
		t.Errorf("Later: %+v", v)
	}
	a.do("ask", "")
	if !a.view().Asking {
		t.Error("the link in the footer asks again")
	}
	if !offer() || opened != 1 {
		t.Error("the same version opened the window twice", opened)
	}
	a.newer.Version = "99.1"
	if offer(); opened != 2 {
		t.Error("the next version opens it again", opened)
	}
}
