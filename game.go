package main

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// gameOpen: set by tests in place of looking at the running programs.
var gameOpen *bool

// gameRunning: is World of Warcraft open? (Wow.exe, WowClassic.exe and the like.)
func gameRunning() bool {
	if gameOpen != nil {
		return *gameOpen
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return true // can't tell: act as if it's open (the hourly limit holds)
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		name := strings.ToLower(windows.UTF16ToString(e.ExeFile[:]))
		if strings.HasPrefix(name, "wow") && strings.HasSuffix(name, ".exe") {
			return true
		}
	}
	return false
}
