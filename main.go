// Margin Tools app: a tray icon that keeps the Margin Tools addon's prices fresh (a check every 10 minutes) and sends
// Margin's saved file when the game saves it, as the site's auto sync does. One small window, built when opened and
// gone when closed. Windows only for now. See app/README.md.
package main

import (
	"embed"
	"os"
	"strings"
	"sync"
	"time"

	"fyne.io/systray"
	"golang.org/x/sys/windows"
)

const appVersion = "0.2.3"

//go:embed assets/*.ico ui.html
var files embed.FS

type app struct {
	s        *state
	mu       sync.Mutex
	working  int
	onChange []func()
	kick     chan bool // a "look now" for the watcher (true: send now)
	doing    map[string]bool
	said     map[string]said                           // (also "site": connect.go)
	drops    map[string][]drop                         // each saved file's big drops (drops.go)
	cds      map[string]map[string]map[string]cooldown // each saved file's cooldowns (cooldowns.go)
	cdSaved  map[string]int64                          // when each saved file was written
	cdIDs    map[string]string                         // each saved file's own id (readAccountID)
	cdsRead  bool                                      // every file has been read once
	newer    *newer                                    // a newer version of the app, when there is one (update.go)
	asking   bool                                      // the update prompt shows (selfupdate.go)
	upd      updating
}

// said: the answer to a click on Get prices now or Send now, shown under its button for a few seconds.
type said struct {
	Text string
	At   time.Time
	Bad  bool
}

// act runs Get prices now or Send now in the background (never on the window's thread) and keeps what happened.
func (a *app) act(what string) {
	defer stopped()
	a.mu.Lock()
	if a.doing == nil {
		a.doing, a.said = map[string]bool{}, map[string]said{}
	}
	if a.doing[what] {
		a.mu.Unlock()
		return // already under way: a second click waits for the first
	}
	a.doing[what] = true
	delete(a.said, what)
	a.mu.Unlock()
	a.changed()
	var text string
	if what == "prices" {
		text = a.getPrices(true)
		if text == "" {
			text = "Choose your WoW folder first."
		}
	} else {
		text = a.sendAll()
	}
	a.s.mu.Lock()
	bad := a.s.Problem != "" && strings.Contains(text, a.s.Problem)
	a.s.mu.Unlock()
	if strings.HasPrefix(text, "Couldn't") || strings.HasPrefix(text, "Margin couldn't") || strings.HasPrefix(text, "Kept") {
		bad = true
	}
	a.mu.Lock()
	a.doing[what] = false
	a.said[what] = said{Text: text, At: time.Now(), Bad: bad}
	a.mu.Unlock()
	a.changed()
	go func() { time.Sleep(8 * time.Second); a.changed() }() // (the answer goes after 8 seconds)
}

func (a *app) busy(on bool) {
	a.mu.Lock()
	if on {
		a.working++
	} else if a.working > 0 {
		a.working--
	}
	a.mu.Unlock()
	a.changed()
}

func (a *app) isBusy() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.working > 0 }

// changed tells the tray and an open window to redraw.
func (a *app) changed() {
	a.mu.Lock()
	fs := append([]func(){}, a.onChange...)
	a.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

// listen adds a redraw; the returned func takes it away again (a closed window).
func (a *app) listen(f func()) func() {
	a.mu.Lock()
	a.onChange = append(a.onChange, f)
	n := len(a.onChange) - 1
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		if n < len(a.onChange) {
			a.onChange[n] = func() {}
		}
		a.mu.Unlock()
	}
}

// watch: every 5 seconds look at each account's saved file (a stat, no reading unless it changed); prices on their
// own clock. Nothing else runs in the background.
func (a *app) watch() {
	defer stopped()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		force := false
		select {
		case <-tick.C:
		case force = <-a.kick:
		}
		a.s.mu.Lock()
		wow, started, next := a.s.Wow, a.s.Started, a.s.NextPrice
		a.s.mu.Unlock()
		if !started || wow == "" {
			continue
		}
		for _, f := range savedFiles(wow) {
			a.checkFile(f, force)
		}
		a.shareCooldowns(wow)
		a.tellSite()
		if pricesDue(next, time.Now().UnixMilli()) {
			a.getPrices(false)
		}
	}
}

func main() {
	defer stopped()
	libLog.install()
	// One copy at a time: a second start opens the first one's window instead.
	name, _ := windows.UTF16PtrFromString("MarginToolsApp.Running")
	showName, _ := windows.UTF16PtrFromString("MarginToolsApp.Show")
	updated, wait := len(os.Args) > 1 && os.Args[1] == updatedFlag, time.Duration(0)
	if updated { // the old version started this one: tell it so, then wait for it to close
		sayAlive()
		wait = time.Minute
	}
	m, ok := onlyCopy(name, wait)
	if !ok {
		if ev, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, showName); err == nil {
			windows.SetEvent(ev)
			windows.CloseHandle(ev)
		} else {
			msgBox("Margin Tools is already running. Click its icon by the clock to open it.", false)
		}
		return
	}
	defer windows.CloseHandle(m)
	show, _ := windows.CreateEvent(nil, 0, 0, showName)

	a := &app{s: loadState(), kick: make(chan bool, 1)}
	a.s.mu.Lock()
	if a.s.Wow == "" || !isWow(a.s.Wow) {
		a.s.Wow = findWow()
	}
	first := !a.s.Started
	if updated {
		a.s.note("Updated to version " + appVersion)
		a.s.save()
	}
	a.s.mu.Unlock()

	go func() { // the second copy's "show yourself"
		for {
			if _, err := windows.WaitForSingleObject(show, windows.INFINITE); err != nil {
				return
			}
			openWindow(a)
		}
	}()
	go a.loadDrops()
	a.onOpen() // an unsent save goes now, not after the hour
	go a.watch()
	go a.watchUpdate()
	go tidyUpdate(time.Minute)
	systray.Run(func() {
		defer stopped()
		setupTray(a)
		hidden := len(os.Args) > 1 && os.Args[1] == "--tray" // started with Windows: just the icon
		if first || !hidden {
			openWindow(a)
		}
		go func() {
			a.s.mu.Lock()
			ok := a.s.Started
			a.s.mu.Unlock()
			if ok {
				a.getPrices(false)
			}
		}()
	}, func() {})
}
