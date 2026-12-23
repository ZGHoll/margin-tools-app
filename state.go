package main

// What the app remembers between runs, in %APPDATA%\Margin Tools\state.json. No names, no game data: settings,
// file times and the short activity list.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type fileState struct {
	Read   int64  `json:"read"`   // the save (file time, unix ms) last looked at
	Sent   int64  `json:"sent"`   // the save last sent
	TryAt  int64  `json:"tryAt"`  // no send before this (unix ms)
	SentAt int64  `json:"sentAt"` // when it was last sent
	What   string `json:"what"`   // what that upload carried ("3 dungeon runs · 41 nodes")
	Runs   string `json:"runs"`   // a fingerprint of the dungeon runs last sent (a new one goes at once)
	Wait   int64  `json:"wait"`   // after a failed send: nothing before this, whatever the reason to hurry
}

type event struct {
	At   int64  `json:"at"`
	Text string `json:"text"`
}

type state struct {
	mu        sync.Mutex
	Started   bool                  `json:"started"`   // first run done
	Wow       string                `json:"wow"`       // the Forever folder
	Prices    bool                  `json:"prices"`    // get prices every hour
	Uploads   bool                  `json:"uploads"`   // send the file when the game saves it
	Paused    bool                  `json:"paused"`    // uploads paused from the tray
	PricesAt  int64                 `json:"pricesAt"`  // when Prices.lua was last written (unix ms)
	PricesFor string                `json:"pricesFor"` // the price file's "updated" stamp
	PriceTag  string                `json:"priceTag"`  // the server's ETag, to skip unchanged files
	NextPrice int64                 `json:"nextPrice"`
	Files     map[string]*fileState `json:"files"`
	Log       []event               `json:"log"`
	Prompted  string                `json:"prompted"` // the newest version its window opened for by itself
	Problem   string                `json:"problem"`  // the last thing that went wrong, until it works again
}

func stateDir() string {
	if d := os.Getenv("MARGIN_APP_DIR"); d != "" { // tests keep their state out of the real one
		return d
	}
	d, err := os.UserConfigDir()
	if err != nil {
		d = os.TempDir()
	}
	return filepath.Join(d, "Margin Tools")
}

func loadState() *state {
	s := &state{Prices: true, Uploads: true, Files: map[string]*fileState{}}
	if b, err := os.ReadFile(filepath.Join(stateDir(), "state.json")); err == nil {
		_ = json.Unmarshal(b, s)
	}
	for i := range s.Log {
		s.Log[i].Text = cleanLine(s.Log[i].Text)
	}
	if s.Files == nil {
		s.Files = map[string]*fileState{}
	}
	return s
}

// save: call with s.mu held.
func (s *state) save() {
	_ = os.MkdirAll(stateDir(), 0o755)
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp := filepath.Join(stateDir(), "state.json.tmp")
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, filepath.Join(stateDir(), "state.json"))
	}
}

// note adds a line to today's activity (kept to the last 30). Call with s.mu held.
func (s *state) note(text string) {
	s.Log = append(s.Log, event{At: time.Now().UnixMilli(), Text: text})
	if len(s.Log) > 30 {
		s.Log = s.Log[len(s.Log)-30:]
	}
}

func (s *state) file(path string) *fileState {
	f := s.Files[path]
	if f == nil {
		f = &fileState{}
		s.Files[path] = f
	}
	return f
}
