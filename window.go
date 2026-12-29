package main

// The window: one WebView2 page (ui.html), made on its own thread when opened and destroyed when closed, so nothing
// draws while it's shut. The page asks for the state with mtState() and acts with mtDo(action, value).

import (
	"encoding/json"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

var (
	winMu  sync.Mutex
	win    webview2.WebView
	making bool // the window is being made: another click waits for it
)

type view struct {
	First     bool             `json:"first"`
	Wow       string           `json:"wow"`
	WowFound  bool             `json:"wowFound"`
	Addon     string           `json:"addon"`
	Accounts  int              `json:"accounts"`
	Prices    bool             `json:"prices"`
	Uploads   bool             `json:"uploads"`
	Paused    bool             `json:"paused"`
	Startup   bool             `json:"startup"`
	Site      bool             `json:"site"`     // margintools.app is kept up to date
	SiteLink  string           `json:"siteLink"` // connects another browser
	SiteGold  bool             `json:"siteGold"` // with what the auction house earned and cost you
	PricesAt  string           `json:"pricesAt"`
	PricesFor string           `json:"pricesFor"`
	NextPrice int              `json:"nextPrice"` // minutes
	SentAt    string           `json:"sentAt"`
	What      string           `json:"what"`
	Problem   string           `json:"problem"`
	Busy      bool             `json:"busy"`
	Doing     map[string]bool  `json:"doing"`
	Said      map[string]said2 `json:"said"`
	Log       []event          `json:"log"`
	Loot      []dropRow        `json:"loot"` // your big drops, the last 7 days
	Version   string           `json:"version"`
	Newer     string           `json:"newer"`     // a newer version that's out, or ""
	NewerNote string           `json:"newerNote"` // a short line about it
	NewerLink bool             `json:"newerLink"` // it has a page to open
	OneClick  bool             `json:"oneClick"`  // Margin can update itself to it
	Asking    bool             `json:"asking"`    // the update prompt shows
	UpdStage  string           `json:"updStage"`
	UpdPct    int              `json:"updPct"`
	UpdError  string           `json:"updError"`
}

func (a *app) view() view {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	v := view{First: !a.s.Started, Wow: a.s.Wow, Prices: a.s.Prices, Uploads: a.s.Uploads, Paused: a.s.Paused,
		PricesAt: "", PricesFor: a.s.PricesFor, Problem: a.s.Problem, Version: appVersion}
	v.WowFound = a.s.Wow != "" && isWow(a.s.Wow)
	if v.WowFound {
		v.Addon = addonVersion(a.s.Wow)
		v.Accounts = len(savedFiles(a.s.Wow))
	}
	if a.s.PricesAt > 0 {
		v.PricesAt = clockText(a.s.PricesAt)
	}
	if v.Site = a.s.Site != ""; v.Site {
		v.SiteLink = siteLink(a.s.Site)
		v.SiteGold = a.s.SiteGold
	}
	if n := (a.s.NextPrice - time.Now().UnixMilli()) / 60000; n > 0 {
		v.NextPrice = int(n)
	}
	var last *fileState
	for _, f := range a.s.Files {
		if last == nil || f.SentAt > last.SentAt {
			last = f
		}
	}
	if last != nil && last.SentAt > 0 {
		v.SentAt, v.What = clockText(last.SentAt), last.What
	}
	// today's lines, newest first
	y, mo, d := time.Now().Date()
	seen := map[string]bool{} // a repeat (Prices updated, twice an hour) shows once, at its latest time
	for i := len(a.s.Log) - 1; i >= 0 && len(v.Log) < 4; i-- {
		t := time.UnixMilli(a.s.Log[i].At)
		if seen[a.s.Log[i].Text] {
			continue
		}
		seen[a.s.Log[i].Text] = true
		if ty, tm, td := t.Date(); ty == y && tm == mo && td == d {
			v.Log = append(v.Log, event{At: a.s.Log[i].At, Text: t.Format("3:04 PM") + "\t" + a.s.Log[i].Text})
		}
	}
	a.mu.Lock()
	v.Busy = a.working > 0
	if a.newer != nil {
		v.Newer, v.NewerNote, v.NewerLink = a.newer.Version, a.newer.Note, a.newer.URL != ""
		v.OneClick = a.newer.SHA != ""
	}
	v.Asking = (a.asking && v.OneClick) || a.upd.Stage != "" || a.upd.Error != ""
	v.UpdStage, v.UpdPct, v.UpdError = a.upd.Stage, a.upd.Pct, a.upd.Error
	v.Loot = lootRows(a.drops, time.Now())
	v.Doing, v.Said = map[string]bool{}, map[string]said2{}
	for k, d := range a.doing {
		v.Doing[k] = d
	}
	for k, x := range a.said {
		if time.Since(x.At) < 8*time.Second {
			v.Said[k] = said2{Text: x.Text, Bad: x.Bad}
		}
	}
	a.mu.Unlock()
	v.Startup = startsWithWindows()
	return v
}

func (a *app) do(action string, value string) (view, error) {
	switch action {
	case "start":
		a.s.mu.Lock()
		a.s.Started = true
		a.s.note("Margin Tools started")
		a.s.save()
		a.s.mu.Unlock()
		go a.getPrices(true)
		a.sendNow()
	case "prices", "uploads":
		on := value == "on"
		a.s.mu.Lock()
		if action == "prices" {
			a.s.Prices = on
		} else {
			a.s.Uploads = on
			if on {
				a.s.Paused = false
			}
		}
		a.s.save()
		a.s.mu.Unlock()
	case "startup":
		if err := setStartWithWindows(value == "on"); err != nil {
			a.problem("Couldn't change Start with Windows: " + err.Error())
		}
	case "connect":
		go a.actSite(value == "on")
	case "siteGold":
		go a.actGold(value == "on")
	case "getPrices":
		go a.act("prices")
	case "send":
		go a.act("send")
	case "site":
		openLink(siteURL + value)
	case "bug":
		openLink(discordURL())
	case "ask":
		a.ask(true)
	case "later":
		a.ask(false)
	case "getIt":
		a.openUpdate()
	case "update":
		a.mu.Lock()
		one := a.newer != nil && a.newer.SHA != ""
		a.mu.Unlock()
		if one {
			go a.runUpdate()
		} else {
			a.openUpdate()
		}
	case "folder":
		if dir := pickFolder(); dir != "" {
			if !isWow(dir) && isWow(filepath.Join(dir, "_forever_")) {
				dir = filepath.Join(dir, "_forever_")
			}
			if isWow(dir) {
				a.s.mu.Lock()
				a.s.Wow, a.s.PriceTag = dir, ""
				a.s.save()
				a.s.mu.Unlock()
				go a.loadDrops()
			} else {
				a.problem("That folder isn't World of Warcraft: Forever (it needs Interface and WTF in it).")
			}
		}
	case "close":
		go closeWindow()
	}
	a.changed()
	return a.view(), nil
}

func openWindow(a *app) {
	winMu.Lock()
	if win != nil {
		w := win
		winMu.Unlock()
		w.Dispatch(func() { bringToFront(w) })
		return
	}
	if making {
		winMu.Unlock()
		return
	}
	making = true
	winMu.Unlock()
	go func() {
		runtime.LockOSThread() // (never unlocked: the thread ends with this, and Windows clears its windows away)
		defer stopped()
		begun := time.Now()
		libLog.take()
		var w webview2.WebView
		made := false
		defer func() { // the WebView2 library gives up by panicking (see libraryLog)
			r := recover()
			defer func() { // (after any message box, so clicks meanwhile don't start another window)
				winMu.Lock()
				if !made {
					making = false
				} else if win == w { // (not a newer window's)
					win = nil
				}
				winMu.Unlock()
			}()
			if r == nil {
				return
			}
			why, given := r.(windowFailure)
			if !given && made {
				panic(r) // the window had opened: an ordinary crash, for stopped()
			}
			// Closed by hand before it was ready: nothing to say, unless it had been stuck.
			if !given && !hideOwnWindow() && time.Since(begun) < 5*time.Second {
				return
			}
			if !given {
				why = windowFailure(libLog.take())
			}
			hideOwnWindow()
			a.windowFailed(false, string(why))
		}()
		if v, err := webviewloader.GetInstalledVersion(); err == nil && v == "" {
			a.windowFailed(true, "")
			return
		}
		data := windowFolder(windowFolders())
		if data == "" {
			a.windowNoFolder()
			return
		}
		slow := time.AfterFunc(time.Minute, func() { // Windows never answered: say so rather than leave it blank
			a.windowStuck()
		})
		defer slow.Stop()
		w = webview2.NewWithOptions(webview2.WebViewOptions{AutoFocus: true, DataPath: data,
			WindowOptions: webview2.WindowOptions{Title: "Margin Tools", Width: 430, Height: 692, Center: true}})
		slow.Stop()
		if w == nil {
			hideOwnWindow()
			a.windowFailed(false, libLog.take())
			return
		}
		winMu.Lock()
		win, making, made = w, false, true
		winMu.Unlock()
		setWindowIcon(w)
		// Fixed size (12/20/2026): the page is laid out to fit 414 x 625 exactly, and a narrower or shorter window put
		// Settings under the footer. Scaled for displays above 100%.
		scale := 1.0
		if dpi, _, _ := getDpiForWindow.Call(uintptr(w.Window())); dpi > 96 {
			scale = float64(dpi) / 96
		}
		w.SetSize(int(414*scale+0.5), int(653*scale+0.5), webview2.HintFixed)
		_ = w.Bind("mtState", func() view { return a.view() })
		_ = w.Bind("mtDo", func(action, value string) (view, error) { return a.do(action, value) })
		page, _ := files.ReadFile("ui.html")
		w.SetHtml(string(page))
		redraw := func() {
			winMu.Lock()
			cur := win
			winMu.Unlock()
			if cur != w {
				return
			}
			b, _ := json.Marshal(a.view())
			w.Dispatch(func() { w.Eval("window.mtDraw && mtDraw(" + string(b) + ")") })
		}
		stop := a.listen(redraw)
		w.Run()
		stop()
		winMu.Lock()
		win = nil
		winMu.Unlock()
		w.Destroy()
	}()
}

func closeWindow() {
	winMu.Lock()
	w := win
	winMu.Unlock()
	if w != nil {
		w.Terminate()
	}
}

var (
	user32          = syscall.NewLazyDLL("user32.dll")
	setForeground   = user32.NewProc("SetForegroundWindow")
	showWindow      = user32.NewProc("ShowWindow")
	sendMessage     = user32.NewProc("SendMessageW")
	findWindowEx    = user32.NewProc("FindWindowExW")
	createIconRes   = user32.NewProc("CreateIconFromResourceEx")
	getDpiForWindow = user32.NewProc("GetDpiForWindow")
)

// hideOwnWindow hides a half-made window left on this thread; false when there is none.
func hideOwnWindow() (found bool) {
	class, _ := windows.UTF16PtrFromString("webview") // (go-webview2's window class)
	var h uintptr
	for {
		h, _, _ = findWindowEx.Call(0, h, uintptr(unsafe.Pointer(class)), 0)
		if h == 0 {
			return
		}
		if tid, _ := windows.GetWindowThreadProcessId(windows.HWND(h), nil); tid == windows.GetCurrentThreadId() {
			found = true
			showWindow.Call(h, 0) // SW_HIDE
		}
	}
}

func bringToFront(w webview2.WebView) {
	h := uintptr(w.Window())
	showWindow.Call(h, 9) // SW_RESTORE
	setForeground.Call(h)
}

// setWindowIcon: the window's title bar and taskbar icon, from the app's own .ico (the 32 and 16 px images).
func setWindowIcon(w webview2.WebView) {
	b := icon("app")
	if len(b) < 6 {
		return
	}
	n := int(b[4]) | int(b[5])<<8
	for i := 0; i < n; i++ {
		e := b[6+16*i:]
		size := int(e[0])
		if size == 0 {
			size = 256
		}
		bytes := int(e[8]) | int(e[9])<<8 | int(e[10])<<16 | int(e[11])<<24
		off := int(e[12]) | int(e[13])<<8 | int(e[14])<<16 | int(e[15])<<24
		if off+bytes > len(b) || (size != 32 && size != 16) {
			continue
		}
		img := b[off : off+bytes]
		h, _, _ := createIconRes.Call(uintptr(unsafe.Pointer(&img[0])), uintptr(bytes), 1, 0x00030000, uintptr(size), uintptr(size), 0)
		if h != 0 {
			which := uintptr(1) // ICON_BIG
			if size == 16 {
				which = 0
			}
			sendMessage.Call(uintptr(w.Window()), 0x0080, which, h) // WM_SETICON
		}
	}
}

type said2 struct {
	Text string `json:"text"`
	Bad  bool   `json:"bad"`
}
