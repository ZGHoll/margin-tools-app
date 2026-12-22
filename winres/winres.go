// Package winres makes the Windows resources every build carries: Margin's logo as the exe's icon, and the version
// details Explorer shows. `go run ./winres/make` writes them as rsrc_windows_*.syso beside main.go, where a plain
// `go build` picks up the one for its processor by itself. Not part of the app: only that command and a test use it.
package winres

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

// What Explorer's Details tab says.
var details = [][2]string{
	{"CompanyName", "Suln"},
	{"FileDescription", "Margin Tools companion app"},
	{"FileVersion", ""}, // (the version, filled in)
	{"InternalName", "MarginTools"},
	{"OriginalFilename", "MarginTools.exe"},
	{"ProductName", "Margin Tools"},
	{"ProductVersion", ""},
}

// Machines: each processor's COFF number and its "address inside the image" relocation.
var Machines = map[string][2]uint16{"amd64": {0x8664, 3}, "arm64": {0xAA64, 2}, "386": {0x014C, 7}}

// File: the resource file's name for a processor.
func File(arch string) string { return "rsrc_windows_" + arch + ".syso" }

// iconID is the number the WebView2 library loads its window's icon by, so the window has the logo from the start.
const iconID = 32512

type resource struct {
	kind, id uint32
	data     []byte
}

// Build makes one processor's .syso from an .ico file and a version such as "0.1.6".
func Build(arch, version string, ico []byte) ([]byte, error) {
	m, ok := Machines[arch]
	if !ok {
		return nil, fmt.Errorf("unknown processor %q", arch)
	}
	res, err := icons(ico)
	if err != nil {
		return nil, err
	}
	v, err := versionInfo(version)
	if err != nil {
		return nil, err
	}
	section, relocs := tree(append(res, resource{16, 1, v})) // RT_VERSION
	le := binary.LittleEndian
	var b bytes.Buffer
	w := func(x ...any) {
		for _, y := range x {
			binary.Write(&b, le, y)
		}
	}
	const head = 20 + 40
	relocAt := head + len(section)
	symAt := relocAt + 10*len(relocs)
	w(m[0], uint16(1), uint32(0), uint32(symAt), uint32(1), uint16(0), uint16(0)) // file header: 1 section, 1 symbol
	w([]byte(".rsrc\x00\x00\x00"), uint32(0), uint32(0), uint32(len(section)), uint32(head), uint32(relocAt), uint32(0),
		uint16(len(relocs)), uint16(0), uint32(0x40000040)) // initialised data, readable
	b.Write(section)
	for _, r := range relocs {
		w(r, uint32(0), m[1])
	}
	w([]byte(".rsrc\x00\x00\x00"), uint32(0), int16(1), uint16(0), uint8(3), uint8(0)) // the section's own symbol
	w(uint32(4))                                                                       // no long names
	return b.Bytes(), nil
}

// icons: each picture in the .ico, and the group that lists them.
func icons(ico []byte) ([]resource, error) {
	le := binary.LittleEndian
	if len(ico) < 6 || le.Uint16(ico[2:]) != 1 {
		return nil, fmt.Errorf("not an .ico file")
	}
	n := int(le.Uint16(ico[4:]))
	if n == 0 || len(ico) < 6+16*n {
		return nil, fmt.Errorf("the .ico is cut short")
	}
	group := append([]byte{}, ico[:6]...)
	var out []resource
	for i := 0; i < n; i++ {
		e := ico[6+16*i : 22+16*i]
		size, at := uint64(le.Uint32(e[8:])), uint64(le.Uint32(e[12:]))
		if at+size > uint64(len(ico)) {
			return nil, fmt.Errorf("the .ico is cut short")
		}
		out = append(out, resource{3, uint32(i + 1), ico[at : at+size]}) // RT_ICON
		group = le.AppendUint16(append(group, e[:12]...), uint16(i+1))
	}
	return append(out, resource{14, iconID, group}), nil // RT_GROUP_ICON
}

// tree lays the resources out as Windows wants them: folders by kind, number and language, then the data. They must
// come sorted by kind and number. relocs: where the data's addresses are, for the linker to fill in.
func tree(res []resource) (out []byte, relocs []uint32) {
	const english = 0x0409
	le := binary.LittleEndian
	var kinds []uint32
	count := map[uint32]int{}
	for _, r := range res {
		if count[r.kind] == 0 {
			kinds = append(kinds, r.kind)
		}
		count[r.kind]++
	}
	dir := func(n int) {
		out = append(out, make([]byte, 14)...)
		out = le.AppendUint16(out, uint16(n))
	}
	entry := func(id uint32, at int, folder bool) {
		v := uint32(at)
		if folder {
			v |= 1 << 31
		}
		out = le.AppendUint32(le.AppendUint32(out, id), v)
	}
	ids := 16 + 8*len(kinds)                  // the second level starts here
	langs := ids + 16*len(kinds) + 8*len(res) // the third
	infos := langs + 24*len(res)              // the data's descriptions
	data := infos + 16*len(res)
	dir(len(kinds))
	at := ids
	for _, k := range kinds {
		entry(k, at, true)
		at += 16 + 8*count[k]
	}
	i := 0
	for _, k := range kinds {
		dir(count[k])
		for j := 0; j < count[k]; j++ {
			entry(res[i].id, langs+24*i, true)
			i++
		}
	}
	for i := range res {
		dir(1)
		entry(english, infos+16*i, false)
	}
	at = (data + 7) &^ 7
	for _, r := range res {
		relocs = append(relocs, uint32(len(out)))
		out = le.AppendUint32(le.AppendUint32(out, uint32(at)), uint32(len(r.data)))
		out = append(out, make([]byte, 8)...)
		at = (at + len(r.data) + 7) &^ 7
	}
	for _, r := range res {
		out = append(out, make([]byte, (8-len(out)%8)%8)...)
		out = append(out, r.data...)
	}
	return append(out, make([]byte, (8-len(out)%8)%8)...), relocs
}

// versionInfo: Windows' VERSIONINFO, in US English.
func versionInfo(version string) ([]byte, error) {
	parts := strings.Split(version, ".")
	if len(parts) > 4 {
		return nil, fmt.Errorf("version %q", version)
	}
	var n [4]uint32
	for i, p := range parts {
		x, err := strconv.ParseUint(p, 10, 16)
		if err != nil {
			return nil, fmt.Errorf("version %q", version)
		}
		n[i] = uint32(x)
	}
	le := binary.LittleEndian
	var fixed []byte
	for _, x := range []uint32{0xFEEF04BD, 0x10000, n[0]<<16 | n[1], n[2]<<16 | n[3], n[0]<<16 | n[1], n[2]<<16 | n[3], 0x3F, 0,
		0x40004, 1, 0, 0, 0} { // (Windows NT, an app)
		fixed = le.AppendUint32(fixed, x)
	}
	var table [][]byte
	for _, d := range details {
		text := d[1]
		if text == "" {
			text = version
		}
		table = append(table, block(d[0], wide(text), true))
	}
	return block("VS_VERSION_INFO", fixed, false,
		block("StringFileInfo", nil, true, block("040904B0", nil, true, table...)),
		block("VarFileInfo", nil, true, block("Translation", []byte{0x09, 0x04, 0xB0, 0x04}, false))), nil
}

func wide(s string) (out []byte) {
	for _, u := range append(utf16.Encode([]rune(s)), 0) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return
}

// block: one named piece of a VERSIONINFO, with the pieces inside it, each starting on a multiple of 4.
func block(name string, value []byte, text bool, inside ...[]byte) []byte {
	pad := func(b []byte) []byte { return append(b, make([]byte, (4-len(b)%4)%4)...) }
	b := pad(append(make([]byte, 6), wide(name)...))
	b = append(b, value...)
	for _, x := range inside {
		b = append(pad(b), x...)
	}
	le := binary.LittleEndian
	le.PutUint16(b, uint16(len(b)))
	if text {
		le.PutUint16(b[2:], uint16(len(value)/2)) // (text is counted in letters)
		le.PutUint16(b[4:], 1)
	} else {
		le.PutUint16(b[2:], uint16(len(value)))
	}
	return b
}
