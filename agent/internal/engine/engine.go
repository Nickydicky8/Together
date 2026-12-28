// Package engine decides, from the cached policy alone, what to enforce right now.
// It never needs the network: the server only changes the policy it holds.
package engine

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"together/agent/internal/browsers"
	"together/agent/internal/model"
	"together/agent/internal/policy"
	"together/agent/internal/store"
)

// Enforcer is the OS boundary. Windows has a real one; other platforms get a dry-run.
type Enforcer interface {
	ManagedSessions(users []string) ([]model.Session, error)
	LockSession(id int) error
	Notify(id int, title, msg string) error
	Processes() ([]model.Proc, error)
	Kill(pid int) error
	// SetAdmin adds/removes an account from the local Administrators group. Must be idempotent.
	SetAdmin(user string, on bool) error
	// LiveViewStart launches the badge, OBS and the stream window in the user's session. It returns what it
	// started (even when it fails part-way) and a short note for the status line.
	LiveViewStart(sessionID int, spec model.LiveViewSpec) ([]model.StartedProc, string, error)
	// StopProcess ends a program started for a live view. graceful asks it to close itself first.
	StopProcess(sessionID, pid int, graceful bool) error
}

type Options struct {
	Dir          string
	ManagedUsers []string
	Version      string
	Enforcer     Enforcer
	Now          func() time.Time
	Logf         func(format string, args ...any)

	// Live view (see liveview.go). Off unless LiveViewAllowed.
	LiveViewAllowed bool
	ObsPath         string
	ChromePath      string
	VDOBase         string
	SelfExe         string
}

type Engine struct {
	opt Options

	mu           sync.Mutex
	state        store.State
	events       []model.Event
	firstSeen    map[int]time.Time // pid -> when we first noticed it
	notified     map[int]time.Time // session -> last warning shown
	lastRelock   map[int]time.Time
	lockDue      map[int]time.Time // session -> when a warned lock will happen
	lockNowOpen  bool              // a "lock now" is waiting out its warning period
	lockNowCount int
	online       bool
	lastSync     *time.Time
	lastRecovery bool
	lastMsg      string
	adminFailAt  time.Time
	lv           liveView
}

func New(opt Options, st store.State) *Engine {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Logf == nil {
		opt.Logf = func(string, ...any) {}
	}
	return &Engine{opt: opt, state: st, firstSeen: map[int]time.Time{}, notified: map[int]time.Time{}, lastRelock: map[int]time.Time{}, lockDue: map[int]time.Time{}}
}

func (e *Engine) event(kind, detail string) {
	e.opt.Logf("%s: %s", kind, detail)
	e.events = append(e.events, model.Event{Ts: e.opt.Now().UTC().Format(time.RFC3339), Kind: kind, Detail: detail})
	if len(e.events) > 100 {
		e.events = e.events[len(e.events)-100:]
	}
}

// SetPolicy installs a policy received from the server. Invalid policies are rejected whole.
func (e *Engine) SetPolicy(p policy.Policy) error {
	if err := p.Validate(); err != nil {
		e.mu.Lock()
		e.event("policy_rejected", err.Error())
		e.mu.Unlock()
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	old := e.state.Policy
	if old.Version == p.Version {
		return nil // the server bumps the version on every change
	}
	e.state.Policy = p
	if err := store.SaveState(e.opt.Dir, e.state); err != nil {
		e.opt.Logf("cannot save state: %v", err)
		return err
	}
	e.event("policy_applied", fmt.Sprintf("version %d", p.Version))
	return nil
}

func (e *Engine) MarkSync(ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.online = ok
	if ok {
		t := e.opt.Now()
		e.lastSync = &t
	}
}

func (e *Engine) SetMessage(m string) { e.mu.Lock(); e.lastMsg = m; e.mu.Unlock() }

// Snapshot is what the agent reports to the server on each sync.
type Snapshot struct {
	AppliedVersion int
	HandledLockSeq int
	Recovery       bool
	AdminGranted   bool
	LiveViewState  string
	Events         []model.Event
}

func (e *Engine) Snapshot() Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	return Snapshot{
		AppliedVersion: e.state.Policy.Version,
		HandledLockSeq: e.state.HandledLockSeq,
		Recovery:       e.lastRecovery,
		AdminGranted:   len(e.state.AdminGranted) > 0,
		LiveViewState:  e.lv.state,
		Events:         append([]model.Event(nil), e.events...),
	}
}

// DropEvents removes the first n events after the server accepted them.
func (e *Engine) DropEvents(n int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if n > len(e.events) {
		n = len(e.events)
	}
	e.events = e.events[n:]
}

func (e *Engine) Policy() policy.Policy { e.mu.Lock(); defer e.mu.Unlock(); return e.state.Policy }

// Tick enforces the cached policy once. Safe to call every couple of seconds.
func (e *Engine) Tick() {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.opt.Now()
	pol := e.state.Policy

	until := store.RecoveryUntil(e.opt.Dir)
	recovering := now.Before(until)
	if recovering != e.lastRecovery {
		if recovering {
			e.event("recovery_mode", "enforcement paused until "+until.UTC().Format(time.RFC3339))
		} else {
			e.event("recovery_ended", "enforcement resumed")
		}
		e.lastRecovery = recovering
	}
	defer e.writeStatus(now, until, recovering)
	if recovering {
		e.enforceLiveView(now, pol, nil, true)
		return
	}

	sessions, err := e.opt.Enforcer.ManagedSessions(e.opt.ManagedUsers)
	if err != nil {
		e.opt.Logf("cannot list sessions: %v", err)
		return
	}
	e.enforceAdminWindow(now, pol, sessions)
	e.enforceLiveView(now, pol, sessions, false)

	// Sessions that went away during a warning period no longer wait for a lock.
	for id := range e.lockDue {
		gone := true
		for _, s := range sessions {
			if s.ID == id && s.Active {
				gone = false
			}
		}
		if gone {
			delete(e.lockDue, id)
		}
	}
	grace := time.Duration(pol.GraceSeconds) * time.Second
	if grace <= 0 {
		grace = 10 * time.Second
	}

	// One-time lock: handled exactly once per sequence number, even across reboots. The person gets a short
	// warning first so the screen doesn't just vanish; nothing is closed by a lock.
	if pol.LockNowSeq > e.state.HandledLockSeq {
		e.state.HandledLockSeq = pol.LockNowSeq
		if err := store.SaveState(e.opt.Dir, e.state); err != nil {
			e.opt.Logf("cannot record lock sequence, skipping lock to avoid a loop: %v", err)
		} else {
			e.lockNowOpen, e.lockNowCount = true, 0
		}
	}
	if e.lockNowOpen {
		active := 0
		for _, s := range sessions {
			if !s.Active {
				continue
			}
			active++
			if e.lockOrWarn(now, grace, s, true) {
				e.lockNowCount++
			}
		}
		if len(e.lockDue) == 0 { // nothing left waiting
			e.lockNowOpen = false
			e.event("lock_now", fmt.Sprintf("locked %d session(s)", e.lockNowCount))
		}
	}

	// Held lock: re-lock whenever a managed session is on screen. The first lock of a hold is warned like
	// "lock now"; if the person signs straight back in, later re-locks are immediate.
	if pol.LockHeld(now) && !e.lockNowOpen {
		for _, s := range sessions {
			if !s.Active {
				continue
			}
			warn := now.Sub(e.lastRelock[s.ID]) > 5*time.Minute
			if e.lockOrWarn(now, grace, s, warn) && now.Sub(e.lastRelock[s.ID]) > time.Minute {
				e.event("held_lock", fmt.Sprintf("kept %s locked", s.User))
			}
		}
	}

	e.enforceBrowsers(now, pol, sessions)
}

// enforceAdminWindow adds the managed accounts to Administrators while the controller's window is open
// and takes them out again afterwards. What we added is recorded on disk first, so a crash or reboot
// in the middle can never leave an account elevated: the next start finishes the removal.
// Note: Windows keeps an already-signed-in session's elevated token until sign-out, so the person is
// asked to sign out at both ends.
func (e *Engine) enforceAdminWindow(now time.Time, pol policy.Policy, sessions []model.Session) {
	want := pol.AdminWindowOpen(now)
	have := map[string]bool{}
	for _, u := range e.state.AdminGranted {
		have[u] = true
	}
	notifyAll := func(msg string) {
		for _, s := range sessions {
			if s.Active {
				_ = e.opt.Enforcer.Notify(s.ID, "Together", msg)
			}
		}
	}
	if want {
		changed := false
		for _, u := range e.opt.ManagedUsers {
			if have[u] {
				continue
			}
			e.state.AdminGranted = append(e.state.AdminGranted, u)
			if err := store.SaveState(e.opt.Dir, e.state); err != nil {
				e.opt.Logf("cannot record admin grant, not granting: %v", err)
				e.state.AdminGranted = e.state.AdminGranted[:len(e.state.AdminGranted)-1]
				return
			}
			if err := e.opt.Enforcer.SetAdmin(u, true); err != nil {
				e.state.AdminGranted = e.state.AdminGranted[:len(e.state.AdminGranted)-1]
				_ = store.SaveState(e.opt.Dir, e.state)
				if now.Sub(e.adminFailAt) > time.Minute {
					e.adminFailAt = now
					e.event("admin_window_failed", fmt.Sprintf("%s: %v", u, err))
				}
				continue
			}
			changed = true
		}
		if changed {
			e.event("admin_window_opened", strings.Join(e.state.AdminGranted, ", "))
			until := "until " + pol.AdminWindow.Until.Local().Format("3:04 PM")
			if pol.AdminWindow.Until.After(now.AddDate(1, 0, 0)) {
				until = "until your administrator turns it off"
			}
			notifyAll("Your administrator opened an admin window for you " + until +
				".\n\nSign out and back in to use administrator rights.")
		}
		return
	}
	if len(e.state.AdminGranted) == 0 {
		return
	}
	var left []string
	for _, u := range e.state.AdminGranted {
		if err := e.opt.Enforcer.SetAdmin(u, false); err != nil {
			e.opt.Logf("cannot remove admin rights from %s (will retry): %v", u, err)
			left = append(left, u)
		}
	}
	removed := len(left) != len(e.state.AdminGranted)
	e.state.AdminGranted = left
	if err := store.SaveState(e.opt.Dir, e.state); err != nil {
		e.opt.Logf("cannot save state: %v", err)
	}
	if removed {
		e.event("admin_window_closed", "administrator rights removed")
		notifyAll("The admin window has ended.\n\nPlease save your work, then sign out and back in to return to normal access.")
	}
}

// lockOrWarn locks the session, or with warn set first tells the person it is coming and waits out the grace
// period. It reports whether the session was locked by this call.
func (e *Engine) lockOrWarn(now time.Time, grace time.Duration, s model.Session, warn bool) bool {
	if warn {
		due, pending := e.lockDue[s.ID]
		if !pending {
			e.lockDue[s.ID] = now.Add(grace)
			_ = e.opt.Enforcer.Notify(s.ID, "Together", fmt.Sprintf(
				"Your administrator is locking this PC in %d seconds.\n\nSave your work. Nothing will be closed.", int(grace.Seconds())))
			return false
		}
		if now.Before(due) {
			return false
		}
	}
	delete(e.lockDue, s.ID)
	if err := e.opt.Enforcer.LockSession(s.ID); err != nil {
		e.opt.Logf("lock failed for session %d: %v", s.ID, err)
		return false
	}
	e.lastRelock[s.ID] = now
	return true
}

func (e *Engine) enforceBrowsers(now time.Time, pol policy.Policy, sessions []model.Session) {
	blocked := pol.BlockedExes()
	if len(blocked) == 0 || len(sessions) == 0 {
		e.firstSeen = map[int]time.Time{}
		return
	}
	bset := make(map[string]bool, len(blocked))
	for _, b := range blocked {
		bset[b] = true
	}
	managed := map[int]bool{}
	for _, s := range sessions {
		managed[s.ID] = true
	}
	procs, err := e.opt.Enforcer.Processes()
	if err != nil {
		e.opt.Logf("cannot list processes: %v", err)
		return
	}
	grace := time.Duration(pol.GraceSeconds) * time.Second
	alive := map[int]bool{}
	offenders := map[int]map[string]bool{} // session -> browser labels
	var due []model.Proc
	for _, p := range procs {
		if !managed[p.Session] || !bset[strings.ToLower(p.Exe)] {
			continue
		}
		alive[p.PID] = true
		first, seen := e.firstSeen[p.PID]
		if !seen {
			first = now
			e.firstSeen[p.PID] = now
		}
		if offenders[p.Session] == nil {
			offenders[p.Session] = map[string]bool{}
		}
		offenders[p.Session][browsers.LabelForExe(p.Exe)] = true
		if now.Sub(first) >= grace {
			due = append(due, p)
		}
	}
	for pid := range e.firstSeen {
		if !alive[pid] {
			delete(e.firstSeen, pid)
		}
	}

	// Warn once a minute per session, before closing anything.
	for sid, labels := range offenders {
		if now.Sub(e.notified[sid]) < time.Minute {
			continue
		}
		var names []string
		for l := range labels {
			names = append(names, l)
		}
		sort.Strings(names)
		msg := fmt.Sprintf("%s isn't allowed on this computer. Allowed browsers: %s.", strings.Join(names, ", "), browsers.AllowedLabels(pol.Browsers.Allowed))
		if grace > 0 {
			msg += fmt.Sprintf("\n\nIt will close in %d seconds. Please save your work.", int(grace.Seconds()))
		}
		msg += "\n\nThis rule was set by your administrator."
		if err := e.opt.Enforcer.Notify(sid, "Together", msg); err != nil {
			e.opt.Logf("notify failed: %v", err)
		}
		e.notified[sid] = now
	}

	closed := map[string]int{}
	for _, p := range due {
		if err := e.opt.Enforcer.Kill(p.PID); err != nil {
			e.opt.Logf("cannot close %s (pid %d): %v", p.Exe, p.PID, err)
			continue
		}
		closed[strings.ToLower(p.Exe)]++
		delete(e.firstSeen, p.PID)
	}
	if len(closed) > 0 {
		var parts []string
		for exe, n := range closed {
			parts = append(parts, fmt.Sprintf("%s x%d", exe, n))
		}
		sort.Strings(parts)
		e.event("browser_blocked", strings.Join(parts, ", "))
	}
}

func (e *Engine) writeStatus(now, recUntil time.Time, recovering bool) {
	st := store.Status{
		AgentVersion:   e.opt.Version,
		ServerOnline:   e.online,
		LastSync:       e.lastSync,
		PolicyVersion:  e.state.Policy.Version,
		LockHeld:       e.state.Policy.LockHeld(now),
		BrowserMode:    e.state.Policy.Browsers.Mode,
		AllowedBrowser: e.state.Policy.Browsers.Allowed,
		ManagedUsers:   e.opt.ManagedUsers,
		Message:        e.lastMsg,
		LiveView:       e.lv.state,
	}
	if recovering {
		st.RecoveryUntil = &recUntil
		st.Message = "Recovery mode: enforcement is paused until " + recUntil.Local().Format(time.RFC1123)
	}
	if err := store.WriteStatus(e.opt.Dir, st); err != nil {
		e.opt.Logf("cannot write status: %v", err)
	}
}
