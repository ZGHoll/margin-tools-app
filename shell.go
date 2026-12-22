package main

// Opening a link and choosing a folder with Windows' own calls (12/20/2026). The first version ran a hidden
// PowerShell command and rundll32 for these, and antivirus reads both as malware habits: Chrome's download check
// flagged the app.

import (
	"net/url"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// bugURL: where the site's own "Report a bug or suggest an idea" goes, with this app's version filled in and nothing else.
func bugURL() string {
	return "https://github.com/ZGHoll/Margin/issues/new?title=" + url.QueryEscape("Windows app "+appVersion+": ")
}

// openLink opens an address in the browser (tests replace it).
var openLink = func(url string) {
	verb, _ := windows.UTF16PtrFromString("open")
	u, _ := windows.UTF16PtrFromString(url)
	_ = windows.ShellExecute(0, verb, u, nil, nil, windows.SW_SHOWNORMAL)
}

var (
	shell32         = syscall.NewLazyDLL("shell32.dll")
	browseForFolder = shell32.NewProc("SHBrowseForFolderW")
	pathFromIDList  = shell32.NewProc("SHGetPathFromIDListW")
	ole32           = syscall.NewLazyDLL("ole32.dll")
	coTaskMemFree   = ole32.NewProc("CoTaskMemFree")
)

type browseInfo struct {
	owner       uintptr
	root        uintptr
	displayName *uint16
	title       *uint16
	flags       uint32
	callback    uintptr
	lParam      uintptr
	image       int32
}

// pickFolder: Windows' folder picker, on a thread of its own (it needs COM set up for it).
func pickFolder() string {
	done := make(chan string)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED) == nil {
			defer windows.CoUninitialize()
		}
		name := make([]uint16, windows.MAX_PATH)
		title, _ := windows.UTF16PtrFromString("Choose your World of Warcraft: Forever folder (_forever_)")
		bi := browseInfo{displayName: &name[0], title: title, flags: 0x1 | 0x40} // only folders, the newer dialog
		pidl, _, _ := browseForFolder.Call(uintptr(unsafe.Pointer(&bi)))
		if pidl == 0 {
			done <- ""
			return
		}
		defer coTaskMemFree.Call(pidl)
		path := make([]uint16, 32768)
		if ok, _, _ := pathFromIDList.Call(pidl, uintptr(unsafe.Pointer(&path[0]))); ok == 0 {
			done <- ""
			return
		}
		done <- filepath.Clean(windows.UTF16ToString(path))
	}()
	return <-done
}
