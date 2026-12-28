// Package model holds small types shared between packages.
package model

type Session struct {
	ID     int
	User   string // Windows account name, no domain
	Active bool   // currently on the screen, i.e. something to lock
}

type Proc struct {
	PID     int
	Exe     string // lower-case base name, e.g. "firefox.exe"
	Session int
}

type Event struct {
	Ts     string `json:"ts"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

// LiveViewSpec says what to start in the managed user's session for a live view.
type LiveViewSpec struct {
	PushURL    string // VDO.Ninja publisher link (contains the one-time stream id and password)
	ObsPath    string // obs64.exe; "" = not used
	ChromePath string
	SelfExe    string // this program, run with the "indicator" subcommand
	BeatPath   string // heartbeat file; the indicator closes itself if it goes stale
	Label      string // text shown in the on-screen indicator
}

// StartedProc is a process the agent started for a live view (and so must stop again).
type StartedProc struct {
	Role string `json:"role"` // "indicator" | "obs" | "chrome"
	PID  int    `json:"pid"`
}
