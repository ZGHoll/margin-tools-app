package main

// When the app or its window can't start, say so in a plain Windows message box (12/21/2026: a tester got a failure
// with no reason). The app has no console, so without this a failure is silent. What can't be caught here: anything
// that stops the exe before its own code runs (SmartScreen, Smart App Control, 32-bit Windows, an antivirus).

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

const webviewPage = "https://developer.microsoft.com/microsoft-edge/webview2/consumer/"

// tests replace these: they never show a box or end the program
var (
	msgBox = windowsBox
	exit   = os.Exit
)

// windowsBox shows a message box and waits for it; ask adds Yes and No and tells which was clicked. On a thread of
// its own: a window that is closing down on the caller's thread would close the box with it.
func windowsBox(text string, ask bool) (yes bool) {
	done := make(chan bool)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		t, _ := windows.UTF16PtrFromString(strings.ReplaceAll(text, "\x00", ""))
		title, _ := windows.UTF16PtrFromString("Margin Tools")
		flags := uint32(windows.MB_ICONWARNING | windows.MB_SETFOREGROUND)
		if ask {
			flags |= windows.MB_YESNO
		}
		r, _ := windows.MessageBox(0, t, title, flags)
		done <- r == 6 // IDYES
	}()
	return <-done
}

// windowFailure: why the window couldn't be made, as the WebView2 library tells it.
type windowFailure string

var hexCode = regexp.MustCompile(`\b[0-9a-fA-F]{8,16}\b`)

// windowProblem: the words for a window that couldn't be made.
func windowProblem(why string, started bool) string {
	s := "Margin Tools couldn't open its window.\n\nRestart your PC and try again. If it still doesn't open, " +
		"repair or reinstall Microsoft Edge WebView2 Runtime: Windows Settings > Apps > Installed apps."
	if code := hexCode.FindString(why); code != "" {
		s += "\n\nError code: " + strings.ToUpper(code[len(code)-8:])
	}
	return s + stillRunning(started)
}

func stillRunning(started bool) string {
	if started {
		return "\n\nPrices and uploads keep running from the icon by the clock."
	}
	return ""
}

const webviewMissing = "Margin Tools needs Microsoft Edge WebView2 Runtime to show its window, and this PC doesn't have it. " +
	"It's free, from Microsoft."

// windowFailed shows the box. Before the first Start there is nothing for the app to do without its window, so it
// ends (opening it again after the fix starts fresh); after that the tray keeps going.
func (a *app) windowFailed(missing bool, why string) {
	a.s.mu.Lock()
	started := a.s.Started
	a.s.mu.Unlock()
	if missing {
		if msgBox(webviewMissing+"\n\nInstall it, then open Margin Tools again."+stillRunning(started)+
			"\n\nOpen Microsoft's download page now?", true) {
			openLink(webviewPage)
		}
	} else {
		msgBox(windowProblem(why, started), false)
	}
	if !started {
		exit(1)
	}
}

// windowStuck: a minute without a window. It may still come, so the app only ends when it hasn't by the time the box
// is answered.
func (a *app) windowStuck() {
	a.s.mu.Lock()
	started := a.s.Started
	a.s.mu.Unlock()
	msgBox(windowProblem("", started), false)
	winMu.Lock()
	still := making
	winMu.Unlock()
	if still && !started {
		exit(1)
	}
}

// windowFolders: where the window's own browser files can go, best first (never beside the exe).
func windowFolders() []string {
	out := []string{filepath.Join(stateDir(), "WebView2")}
	if os.Getenv("MARGIN_APP_DIR") == "" { // (tests stay in their own folder)
		if d, err := os.UserCacheDir(); err == nil { // %LOCALAPPDATA%
			out = append(out, filepath.Join(d, "Margin Tools", "WebView2"))
		}
	}
	return out
}

// windowFolder: the first of these the app can really write in, or "". Checked before WebView2 starts: with a folder it
// can't use, Edge puts up its own error box ("can't read and write to its data directory") and the window hangs.
func windowFolder(dirs []string) string {
	for _, d := range dirs {
		if canWrite(d) && canWrite(filepath.Join(d, "EBWebView")) { // (EBWebView: the folder WebView2 makes in it)
			return d
		}
	}
	return ""
}

func canWrite(dir string) bool {
	if os.MkdirAll(dir, 0o755) != nil {
		return false
	}
	f, err := os.CreateTemp(dir, "margin-check-*")
	if err != nil {
		return false
	}
	_, werr := f.WriteString("ok") // (a full disk fails here)
	cerr := f.Close()
	os.Remove(f.Name())
	if werr != nil || cerr != nil {
		return false
	}
	_, err = os.ReadDir(dir)
	return err == nil
}

func (a *app) windowNoFolder() {
	a.s.mu.Lock()
	started := a.s.Started
	a.s.mu.Unlock()
	msgBox("Margin Tools can't save files in its own folder, so its window can't open:\n"+stateDir()+
		"\n\nCheck that the disk isn't full and that your antivirus isn't blocking the folder, then open Margin Tools again."+
		stillRunning(started), false)
	if !started {
		exit(1)
	}
}

// stopped, deferred: a crash says so before the program ends.
func stopped() {
	if r := recover(); r != nil {
		msgBox(crashText(r), false)
		exit(2)
	}
}

func crashText(r any) string {
	return fmt.Sprintf("Margin Tools ran into a problem and has to close. Open it again to carry on.\n\nIf it keeps happening, "+
		"send this to Margin on Discord (margintools.app/discord):\n%.200s", fmt.Sprint(r))
}

const noTray = "Margin Tools couldn't put its icon by the clock, so it has to close.\n\nOpen it again in a moment. " +
	"If that doesn't help, restart your PC."

// libraryLog listens to what the window and tray libraries log. The WebView2 library ends the program with log.Fatal
// when Windows refuses the window; here that becomes a windowFailure panic, which openWindow turns into a message.
type libraryLog struct {
	mu   sync.Mutex
	last string // the last thing the window library said, for the error code
}

var libLog = &libraryLog{}

func (l *libraryLog) install() { log.SetFlags(0); log.SetOutput(io.Writer(l)) }

func (l *libraryLog) Write(b []byte) (int, error) {
	text := strings.TrimSpace(string(b))
	if strings.HasPrefix(text, "systray error: unable to init instance") || strings.HasPrefix(text, "systray error: unable to create menu") {
		msgBox(noTray, false)
		exit(1)
		return len(b), nil
	}
	fatal, window := calledFrom()
	if window {
		l.mu.Lock()
		l.last = text
		l.mu.Unlock()
	}
	if fatal && window {
		panic(windowFailure(text))
	}
	if fatal {
		msgBox(crashText(text), false) // (log.Fatal ends the program after this)
	}
	return len(b), nil
}

func (l *libraryLog) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.last
	l.last = ""
	return s
}

// calledFrom: is this line from log.Fatal, and from the WebView2 library?
func calledFrom() (fatal, window bool) {
	pc := make([]uintptr, 32)
	frames := runtime.CallersFrames(pc[:runtime.Callers(3, pc)])
	for {
		f, more := frames.Next()
		if strings.HasPrefix(f.Function, "log.Fatal") {
			fatal = true
		}
		if strings.Contains(f.Function, "jchv/go-webview2") {
			window = true
		}
		if !more {
			return
		}
	}
}
