package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"testing"

	"margintools/app/winres"
)

const remake = "run `go run ./winres/make` in app/ and commit the .syso files"

// Every build carries the logo and version details: the .syso for each processor is there.
func TestResourcesThere(t *testing.T) {
	for arch := range winres.Machines {
		if _, err := os.Stat(winres.File(arch)); err != nil {
			t.Errorf("%v: %s", err, remake)
		}
	}
}

// Their version is appVersion.
func TestResourceVersion(t *testing.T) {
	for arch := range winres.Machines {
		b, err := os.ReadFile(winres.File(arch))
		if err != nil {
			t.Error(err)
			continue
		}
		i := bytes.Index(b, []byte{0xBD, 0x04, 0xEF, 0xFE}) // VS_FIXEDFILEINFO
		if i < 0 {
			t.Errorf("%s has no version", arch)
			continue
		}
		hi, lo := binary.LittleEndian.Uint32(b[i+8:]), binary.LittleEndian.Uint32(b[i+12:])
		got := fmt.Sprintf("%d.%d.%d.%d", hi>>16, hi&0xFFFF, lo>>16, lo&0xFFFF)
		if newerThan(got, appVersion) || newerThan(appVersion, got) {
			t.Errorf("%s says version %s, the app %s: %s", arch, got, appVersion, remake)
		}
	}
}

// And nothing else in them is out of date (the icon, the words).
func TestResourcesFresh(t *testing.T) {
	for arch := range winres.Machines {
		want, err := winres.Build(arch, appVersion, icon("app"))
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(winres.File(arch)); !bytes.Equal(got, want) {
			t.Errorf("%s is out of date: %s", winres.File(arch), remake)
		}
	}
}
