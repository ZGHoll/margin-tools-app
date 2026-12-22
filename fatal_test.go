package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// catchBoxes: message boxes and exits are written down, never shown or done.
func catchBoxes(t *testing.T, answer bool) (boxes *[]string, exits *[]int, links *[]string) {
	boxes, exits, links = &[]string{}, &[]int{}, &[]string{}
	b, e, o := msgBox, exit, openLink
	msgBox = func(s string, ask bool) bool { *boxes = append(*boxes, s); return ask && answer }
	exit = func(c int) { *exits = append(*exits, c) }
	openLink = func(s string) { *links = append(*links, s) }
	t.Cleanup(func() { msgBox, exit, openLink = b, e, o })
	return
}

func TestWebviewMissing(t *testing.T) {
	a := newApp(t, t.TempDir())
	boxes, exits, links := catchBoxes(t, true)
	a.windowFailed(true, "")
	if len(*boxes) != 1 || !strings.Contains((*boxes)[0], "WebView2") || !strings.Contains((*boxes)[0], "keep running") {
		t.Errorf("boxes: %q", *boxes)
	}
	if len(*links) != 1 || (*links)[0] != webviewPage || len(*exits) != 0 {
		t.Errorf("links %q exits %v", *links, *exits)
	}
	a.s.Started = false // first run: nothing to keep running
	a.windowFailed(true, "")
	if strings.Contains((*boxes)[1], "keep running") || len(*exits) != 1 {
		t.Errorf("first run: %q exits %v", (*boxes)[1], *exits)
	}
}

func TestWindowRefused(t *testing.T) {
	a := newApp(t, t.TempDir())
	boxes, exits, links := catchBoxes(t, true)
	a.windowFailed(false, "Creating environment failed with ffffffff80070005")
	if len(*boxes) != 1 || !strings.Contains((*boxes)[0], "Error code: 80070005") || len(*links) != 0 || len(*exits) != 0 {
		t.Errorf("boxes %q links %q exits %v", *boxes, *links, *exits)
	}
	a.windowFailed(false, "")
	if strings.Contains((*boxes)[1], "Error code") {
		t.Errorf("a code from nowhere: %q", (*boxes)[1])
	}
}

func TestStopped(t *testing.T) {
	boxes, exits, _ := catchBoxes(t, false)
	func() { defer stopped() }()
	if len(*boxes) != 0 {
		t.Error("a box without a crash")
	}
	func() { defer stopped(); panic("boom") }()
	if len(*boxes) != 1 || !strings.Contains((*boxes)[0], "boom") || len(*exits) != 1 || (*exits)[0] != 2 {
		t.Errorf("boxes %q exits %v", *boxes, *exits)
	}
}

func TestLibraryLog(t *testing.T) {
	boxes, exits, _ := catchBoxes(t, false)
	flags := log.Flags()
	libLog.install()
	t.Cleanup(func() { log.SetOutput(os.Stderr); log.SetFlags(flags) })
	log.Printf("Unsolicited response received on idle HTTP channel")
	log.Printf("systray error: unable to set tooltip: x")
	if len(*boxes) != 0 || len(*exits) != 0 {
		t.Errorf("a box for ordinary log lines: %q", *boxes)
	}
	log.Printf("systray error: unable to init instance: x")
	if len(*boxes) != 1 || len(*exits) != 1 {
		t.Errorf("no tray: boxes %q exits %v", *boxes, *exits)
	}
}

// WebView2 is never started on a folder it can't use: the next one is taken, or a box says so.
func TestWindowFolder(t *testing.T) {
	a := newApp(t, t.TempDir())
	good, blocked := filepath.Join(t.TempDir(), "new", "WebView2"), filepath.Join(t.TempDir(), "WebView2")
	os.WriteFile(blocked, []byte("a file where the folder should be"), 0o644)
	if got := windowFolder([]string{blocked, good}); got != good {
		t.Errorf("took %q", got)
	}
	half := t.TempDir() // the folder is fine, the one inside it isn't
	os.WriteFile(filepath.Join(half, "EBWebView"), nil, 0o644)
	if got := windowFolder([]string{blocked, half}); got != "" {
		t.Errorf("took %q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(good, "margin-check-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	boxes, exits, _ := catchBoxes(t, false)
	a.windowNoFolder()
	a.s.Started = false
	a.windowNoFolder()
	if len(*boxes) != 2 || !strings.Contains((*boxes)[0], stateDir()) || len(*exits) != 1 {
		t.Errorf("boxes %q exits %v", *boxes, *exits)
	}
}
