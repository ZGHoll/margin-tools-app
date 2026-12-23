package main

import (
	"os"
	"time"

	"fyne.io/systray"
	"golang.org/x/sys/windows/registry"
)

func icon(name string) []byte { b, _ := files.ReadFile("assets/" + name + ".ico"); return b }

func clockText(ms int64) string {
	if ms == 0 {
		return "not yet"
	}
	t := time.UnixMilli(ms)
	if time.Since(t) > 20*time.Hour {
		return t.Format("01/02/2006 3:04 PM")
	}
	return t.Format("3:04 PM")
}

func setupTray(a *app) {
	systray.SetIcon(icon("ok"))
	systray.SetTooltip("Margin Tools")
	head := systray.AddMenuItem("Margin Tools", "")
	head.Disable()
	open := systray.AddMenuItem("Open Margin Tools", "")
	getP := systray.AddMenuItem("Get prices now", "")
	send := systray.AddMenuItem("Send my file now", "")
	systray.AddSeparator()
	site := systray.AddMenuItem("Open margintools.app", "")
	bug := systray.AddMenuItem("Report a bug", "")
	pause := systray.AddMenuItemCheckbox("Pause uploads", "Until you turn them back on", false)
	systray.AddSeparator()
	quit := systray.AddMenuItem("Quit", "")
	systray.SetOnTapped(func() { openWindow(a) })

	draw := func() {
		a.s.mu.Lock()
		paused, problem, at := a.s.Paused || !a.s.Uploads, a.s.Problem, a.s.PricesAt
		a.s.mu.Unlock()
		state := "ok"
		switch {
		case problem != "":
			state = "problem"
		case a.isBusy():
			state = "busy"
		case paused:
			state = "paused"
		}
		systray.SetIcon(icon(state))
		up := "Uploads on"
		if paused {
			up = "Uploads paused"
		}
		head.SetTitle("Prices " + clockText(at) + " · " + up)
		tip := "Margin Tools · prices " + clockText(at)
		if problem != "" {
			tip = "Margin Tools: " + problem
		}
		if len(tip) > 120 {
			tip = tip[:120]
		}
		systray.SetTooltip(tip)
		if a.s.Paused {
			pause.Check()
		} else {
			pause.Uncheck()
		}
	}
	a.listen(draw)
	draw()

	go func() {
		for {
			select {
			case <-open.ClickedCh:
				openWindow(a)
			case <-getP.ClickedCh:
				go a.act("prices")
			case <-send.ClickedCh:
				go a.act("send")
			case <-site.ClickedCh:
				openLink(siteURL)
			case <-bug.ClickedCh:
				openLink(discordURL())
			case <-pause.ClickedCh:
				a.s.mu.Lock()
				a.s.Paused = !a.s.Paused
				if a.s.Paused {
					a.s.note("Uploads paused")
				} else {
					a.s.note("Uploads back on")
				}
				a.s.save()
				a.s.mu.Unlock()
				a.changed()
			case <-quit.ClickedCh:
				closeWindow()
				systray.Quit()
				os.Exit(0)
			}
		}
	}()
}

func (a *app) sendNow() {
	select {
	case a.kick <- true:
	default:
	}
}

// Start with Windows: the usual per-user Run entry, starting in the tray.
const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func startsWithWindows() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue("Margin Tools")
	return err == nil
}

func setStartWithWindows(on bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		err = k.DeleteValue("Margin Tools")
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue("Margin Tools", `"`+exe+`" --tray`)
}
