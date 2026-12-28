//go:build !windows

package enforce

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	"together/agent/internal/model"
)

// DryRun is used on non-Windows systems (development, CI, the end-to-end test).
// It pretends the first managed user has an active session, reads fake processes
// from $TOGETHER_DRYRUN_PROCS ("pid exe session" per line) and appends every
// action it would take to $TOGETHER_DRYRUN_LOG.
type DryRun struct {
	mu     sync.Mutex
	users  []string
	killed map[int]bool
	lv     map[int]string // pid -> exe, for programs "started" for a live view
	nextID int
}

func NewPlatform(users []string) *DryRun {
	return &DryRun{users: users, killed: map[int]bool{}, lv: map[int]string{}, nextID: 9000}
}

// FindTools reports where OBS and Chrome are (never, in dry-run).
func FindTools(obsCfg, chromeCfg string) (string, string) { return obsCfg, chromeCfg }

func (d *DryRun) LiveViewStart(sessionID int, spec model.LiveViewSpec) ([]model.StartedProc, string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []model.StartedProc
	for _, r := range []struct{ role, exe string }{{"indicator", "together-agent.exe"}, {"obs", "obs64.exe"}, {"chrome", "chrome.exe"}} {
		d.nextID++
		d.lv[d.nextID] = r.exe
		out = append(out, model.StartedProc{Role: r.role, PID: d.nextID})
	}
	d.log("LIVEVIEW start session=%d url=%s", sessionID, spec.PushURL)
	return out, "", nil
}

func (d *DryRun) StopProcess(sessionID, pid int, graceful bool) error {
	d.mu.Lock()
	delete(d.lv, pid)
	d.mu.Unlock()
	d.log("LIVEVIEW stop pid=%d graceful=%v", pid, graceful)
	return nil
}

func (d *DryRun) log(format string, a ...any) {
	if p := os.Getenv("TOGETHER_DRYRUN_LOG"); p != "" {
		if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			fmt.Fprintf(f, format+"\n", a...)
			f.Close()
		}
	}
}

func (d *DryRun) ManagedSessions(users []string) ([]model.Session, error) {
	if len(users) == 0 {
		return nil, nil
	}
	return []model.Session{{ID: 1, User: users[0], Active: true}}, nil
}
func (d *DryRun) LockSession(id int) error { d.log("LOCK %d", id); return nil }
func (d *DryRun) Notify(id int, title, msg string) error {
	d.log("NOTIFY %d %s", id, strings.SplitN(msg, "\n", 2)[0])
	return nil
}
func (d *DryRun) SetAdmin(user string, on bool) error {
	sign := "-"
	if on {
		sign = "+"
	}
	d.log("ADMIN %s%s", sign, user)
	return nil
}
func (d *DryRun) Kill(pid int) error {
	d.mu.Lock()
	d.killed[pid] = true
	d.mu.Unlock()
	d.log("KILL %d", pid)
	return nil
}
func (d *DryRun) Processes() ([]model.Proc, error) {
	var out []model.Proc
	d.mu.Lock()
	for pid, exe := range d.lv {
		out = append(out, model.Proc{PID: pid, Exe: exe, Session: 1})
	}
	d.mu.Unlock()
	p := os.Getenv("TOGETHER_DRYRUN_PROCS")
	if p == "" {
		return out, nil
	}
	f, err := os.Open(p)
	if err != nil {
		return out, nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) != 3 {
			continue
		}
		pid, _ := strconv.Atoi(parts[0])
		sid, _ := strconv.Atoi(parts[2])
		d.mu.Lock()
		dead := d.killed[pid]
		d.mu.Unlock()
		if !dead {
			out = append(out, model.Proc{PID: pid, Exe: strings.ToLower(parts[1]), Session: sid})
		}
	}
	return out, nil
}
