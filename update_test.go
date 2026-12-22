package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewerThan(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.1.10", "0.1.9", true}, {"0.1.9", "0.1.10", false}, {"0.1.6", "0.1.6", false}, {"0.2", "0.1.99", true}, {"0.2", "0.2.0", false},
		{"1", "0.9.9", true}, {"0.1.6.1", "0.1.6", true}, {"", "0.1", false}, {"v0.2.0", "0.1", false}, {"0.2-beta", "0.1", false},
		{"0..2", "0.1", false}, {"-1.0", "0.1", false}, {"9999999999999999999999", "0.1", false}, {"0.2\n", "0.1", false}} {
		if got := newerThan(c.a, c.b); got != c.want {
			t.Errorf("newerThan(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestUpdateLink(t *testing.T) {
	for _, s := range []string{"https://margintools.app/app.html", "https://drive.google.com/file/d/x/view?usp=sharing", "https://github.com/a/b/releases"} {
		if updateLink(s) != s {
			t.Errorf("refused %s", s)
		}
	}
	for _, s := range []string{"", "http://margintools.app/", "https://www.margintools.app/", "https://margintools.app.evil.com/", "https://evil.com/margintools.app",
		"https://github.com@evil.com/", "https://me:pw@github.com/", "https://github.com:8443/", `https://github.com\@evil.com/`, "file:///C:/x.exe",
		"javascript:alert(1)", "//github.com/x", "https://raw.github.com/x", `C:\x.exe`, "https://github.com/\nx"} {
		if got := updateLink(s); got != "" {
			t.Errorf("accepted %q as %q", s, got)
		}
	}
}

func TestUpdateNotice(t *testing.T) {
	body, status := "", 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/app.json" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	defer srv.Close()
	was, open := siteURL, openLink
	opened := ""
	openLink = func(s string) { opened = s }
	siteURL = srv.URL
	defer func() { siteURL, openLink = was, open }()
	wow, _ := fakeWow(t)
	a := newApp(t, wow)
	good := `{"version":"99.0.1","url":"https://github.com/a/b","note":"one\nline"}`

	body = good
	if err := a.checkUpdate(); err != nil {
		t.Fatal(err)
	}
	if v := a.view(); v.Newer != "99.0.1" || !v.NewerLink || v.NewerNote != "one line" {
		t.Errorf("newer: %+v", v)
	}
	a.do("update", "https://evil.com/") // the page can't choose the address
	if opened != "https://github.com/a/b" {
		t.Errorf("opened %q", opened)
	}
	body, opened = `{"version":"99.0.1","url":"https://evil.com/x.exe"}`, ""
	a.checkUpdate()
	a.do("update", "")
	if v := a.view(); v.Newer != "99.0.1" || v.NewerLink || opened != "" {
		t.Errorf("a wrong address: %+v opened %q", v, opened)
	}
	// each of these takes the notice away again, without a word anywhere
	for name, c := range map[string]struct {
		status int
		body   string
	}{"missing": {404, good}, "server error": {500, good}, "not JSON": {200, "<html>"}, "wrong types": {200, `{"version":2}`}, "empty": {200, ""},
		"null": {200, "null"}, "same": {200, `{"version":"` + appVersion + `"}`}, "older": {200, `{"version":"0.1.5"}`},
		"too big": {200, good + strings.Repeat(" ", updateMax)}} {
		body, status = good, 200
		a.checkUpdate()
		body, status = c.body, c.status
		a.checkUpdate()
		if v := a.view(); v.Newer != "" || v.NewerLink || v.Problem != "" || len(v.Log) != 0 {
			t.Errorf("%s: %+v", name, v)
		}
	}
	srv.Close()
	if a.checkUpdate() == nil {
		t.Error("no connection isn't tried again sooner")
	}
	if v := a.view(); v.Newer != "" || v.Problem != "" || len(v.Log) != 0 {
		t.Errorf("no connection: %+v", v)
	}
	if n := readUpdate([]byte(`{"version":"99.1","note":"` + strings.Repeat("é", 300) + `"}`)); n == nil || len([]rune(n.Note)) != 100 {
		t.Errorf("a long note isn't cut: %+v", n)
	}
}

// Report a bug opens Margin's own page with the version, whatever the window asks for.
func TestReportBug(t *testing.T) {
	was, opened := openLink, ""
	openLink = func(s string) { opened = s }
	defer func() { openLink = was }()
	a := newApp(t, t.TempDir())
	a.do("bug", "https://evil.com/")
	if want := "https://github.com/ZGHoll/Margin/issues/new?title=Windows+app+" + appVersion + "%3A+"; opened != want {
		t.Errorf("opened %q, want %q", opened, want)
	}
}
