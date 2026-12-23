package main

// Update, one click (Zach, 12/23/2026). When Margin starts and a newer version is out, its window asks once: Update or
// Later. Nothing is downloaded before that click. Then, in order, and any failure leaves the version you have:
//  1. the zip comes from this project's own GitHub releases, an address written here, never one from a file;
//  2. its SHA-256 has to be the one margintools.app/app.json gives for that version;
//  3. the running .exe is renamed (Windows allows that) and the new one takes its name, so shortcuts and Start with
//     Windows carry on working;
//  4. the new one is started and has to say it's running. If it doesn't, it's taken away and the old one put back.
// The old .exe stays beside it as MarginTools-previous.exe until the new one has run for a minute.

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"fyne.io/systray"
	"golang.org/x/sys/windows"
)

var downloadBase = "https://github.com/ZGHoll/margin-tools-app/releases/download/" // (tests point this at a fake server)

const (
	zipMax      = 60 << 20
	exeMax      = 120 << 20
	exeInZip    = "MarginTools/MarginTools.exe"
	updatedFlag = "--updated"
	aliveEvent  = "MarginToolsApp.Updated"
	aliveWait   = 45 * time.Second
)

var shaForm = regexp.MustCompile(`^[0-9a-f]{64}$`)

// updating: where an update is. Stage "" (none), "get" (downloading) or "swap" (closing and opening again).
type updating struct {
	Stage string
	Pct   int
	Error string
}

// ask shows the prompt in the window.
func (a *app) ask(on bool) {
	a.mu.Lock()
	a.asking = on && a.newer != nil && a.newer.SHA != ""
	if a.upd.Stage == "" {
		a.upd.Error = ""
	}
	a.mu.Unlock()
	a.changed()
}

// offerUpdate: once per start, after the first answer from margintools.app. Started with Windows, Margin sits by the
// clock: its window opens for this once per version, and never while the game is running.
func (a *app) offerUpdate(open func()) {
	a.mu.Lock()
	n := a.newer
	a.mu.Unlock()
	a.s.mu.Lock()
	started, before := a.s.Started, a.s.Prompted
	a.s.mu.Unlock()
	if n == nil || n.SHA == "" || !started {
		return
	}
	a.ask(true)
	if before == n.Version || gameRunning() {
		return
	}
	a.s.mu.Lock()
	a.s.Prompted = n.Version
	a.s.save()
	a.s.mu.Unlock()
	open()
}

func (a *app) setUpdate(u updating) {
	a.mu.Lock()
	a.upd = u
	a.mu.Unlock()
	a.changed()
}

// runUpdate: the click on Update.
func (a *app) runUpdate() {
	defer stopped()
	a.mu.Lock()
	n := a.newer
	if n == nil || n.SHA == "" || a.upd.Stage != "" {
		a.mu.Unlock()
		return
	}
	a.asking, a.upd = true, updating{Stage: "get"}
	a.mu.Unlock()
	a.changed()
	fail := func(why string) { a.setUpdate(updating{Error: why + " You still have version " + appVersion + "."}) }

	b, err := downloadZip(*n, func(pct int) { a.setUpdate(updating{Stage: "get", Pct: pct}) })
	if errors.Is(err, errWrongFile) {
		fail("The download wasn't the file Margin expected, so it wasn't used.")
		return
	} else if err != nil {
		fail("Couldn't download it.")
		return
	}
	bin, err := exeFrom(b)
	if err != nil {
		fail("The download wasn't the file Margin expected, so it wasn't used.")
		return
	}
	a.setUpdate(updating{Stage: "swap", Pct: 100})
	exe, err := os.Executable()
	if err != nil {
		fail("Couldn't find Margin's own file.")
		return
	}
	undo, err := swapExe(exe, bin)
	if err != nil {
		fail("Couldn't write to the folder Margin is in.")
		return
	}
	if err := startNew(exe, aliveWait); err != nil {
		if undo() != nil {
			fail("The new version didn't start. The old one is beside it as MarginTools-previous.exe.")
			return
		}
		fail("The new version didn't start, so the old one was put back.")
		return
	}
	for i := 0; i < 100 && a.isBusy(); i++ { // a send or a price file under way finishes first
		time.Sleep(200 * time.Millisecond)
	}
	closeWindow()
	systray.Quit()
	os.Exit(0)
}

var errWrongFile = errors.New("not the file app.json describes")

// downloadZip: this version's zip, whole and checked, or an error.
func downloadZip(n newer, progress func(int)) ([]byte, error) {
	if !versionForm.MatchString(n.Version) || !shaForm.MatchString(n.SHA) {
		return nil, errWrongFile
	}
	c := &http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		h := strings.ToLower(r.URL.Host)
		if len(via) > 5 || r.URL.Scheme != "https" || (h != "github.com" && !strings.HasSuffix(h, ".githubusercontent.com")) {
			return errWrongFile
		}
		return nil
	}}
	req, err := http.NewRequest("GET", downloadBase+"v"+n.Version+"/MarginTools.zip", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	var out bytes.Buffer
	buf, last := make([]byte, 64<<10), 0
	for {
		k, err := resp.Body.Read(buf)
		out.Write(buf[:k])
		if out.Len() > zipMax {
			return nil, errWrongFile
		}
		if resp.ContentLength > 0 {
			if pct := int(int64(out.Len()) * 100 / resp.ContentLength); pct >= last+4 && pct <= 100 {
				last = pct
				progress(pct)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256(out.Bytes())
	if hex.EncodeToString(sum[:]) != n.SHA {
		return nil, errWrongFile
	}
	return out.Bytes(), nil
}

func exeFrom(b []byte) ([]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	for _, f := range z.File {
		if strings.ReplaceAll(f.Name, `\`, "/") != exeInZip {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		bin, err := io.ReadAll(io.LimitReader(r, exeMax+1))
		if err != nil {
			return nil, err
		}
		if len(bin) > exeMax || !bytes.HasPrefix(bin, []byte("MZ")) {
			return nil, errWrongFile
		}
		return bin, nil
	}
	return nil, errWrongFile
}

func previousExe(exe string) string {
	if strings.HasSuffix(strings.ToLower(exe), ".exe") {
		exe = exe[:len(exe)-4]
	}
	return exe + "-previous.exe"
}

// swapExe puts bin in exe's place. The returned func puts the old one back.
func swapExe(exe string, bin []byte) (undo func() error, err error) {
	fresh, old := exe+".new", previousExe(exe)
	if err := os.WriteFile(fresh, bin, 0o755); err != nil {
		os.Remove(fresh)
		return nil, err
	}
	if err := os.Remove(old); err != nil && !os.IsNotExist(err) {
		os.Remove(fresh)
		return nil, err
	}
	if err := os.Rename(exe, old); err != nil {
		os.Remove(fresh)
		return nil, err
	}
	back := func() error {
		var err error
		for i := 0; i < 20; i++ { // (a program that just ended, or antivirus, can hold the file a moment longer)
			if err = os.Rename(old, exe); err == nil { // replaces the new one
				return nil
			}
			time.Sleep(250 * time.Millisecond)
		}
		return err
	}
	if err := os.Rename(fresh, exe); err != nil {
		os.Remove(fresh)
		if e := back(); e != nil {
			return nil, e
		}
		return nil, err
	}
	return back, nil
}

// startNew starts exe and waits for it to say it's running (sayAlive). It's stopped again if it doesn't.
func startNew(exe string, wait time.Duration) error {
	name, _ := windows.UTF16PtrFromString(aliveEvent)
	ev, err := windows.CreateEvent(nil, 1, 0, name)
	if ev == 0 {
		return err
	}
	defer windows.CloseHandle(ev)
	windows.ResetEvent(ev) // (one left from an earlier try)
	cmd := exec.Command(exe, updatedFlag)
	if err := cmd.Start(); err != nil {
		return err
	}
	gone := make(chan struct{})
	go func() { _ = cmd.Wait(); close(gone) }()
	end := time.Now().Add(wait)
	for time.Now().Before(end) {
		if s, _ := windows.WaitForSingleObject(ev, 100); s == windows.WAIT_OBJECT_0 {
			return nil
		}
		select {
		case <-gone:
			return errors.New("it closed again")
		default:
		}
	}
	_ = cmd.Process.Kill()
	<-gone
	return errors.New("it never answered")
}

// sayAlive: the new version, just started by the old one, says it's running.
func sayAlive() {
	name, _ := windows.UTF16PtrFromString(aliveEvent)
	if ev, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name); err == nil {
		windows.SetEvent(ev)
		windows.CloseHandle(ev)
	}
}

// onlyCopy takes the one-copy-at-a-time mutex. After an update the old version may need a moment to close: wait for it.
func onlyCopy(name *uint16, wait time.Duration) (windows.Handle, bool) {
	end := time.Now().Add(wait)
	for {
		m, err := windows.CreateMutex(nil, false, name)
		if err != windows.ERROR_ALREADY_EXISTS && err != windows.ERROR_ACCESS_DENIED { // (denied: it runs as administrator)
			return m, true
		}
		if m != 0 {
			windows.CloseHandle(m)
		}
		if !time.Now().Before(end) {
			return 0, false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// tidyUpdate removes what an update left, once this version has run for a minute.
func tidyUpdate(after time.Duration) {
	time.Sleep(after)
	if exe, err := os.Executable(); err == nil {
		os.Remove(previousExe(exe))
		os.Remove(exe + ".new")
	}
}
