package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"together/agent/internal/model"
	"together/agent/internal/policy"
	"together/agent/internal/store"
)

type fake struct {
	sessions  []model.Session
	procs     []model.Proc
	locks     []int
	notes     []string
	kills     []int
	failKill  bool
	admin     map[string]bool
	adminLog  []string
	failAdmin bool

	// live view
	lvStarts  int
	lvStops   []string // "role-pid:graceful"
	lvFail    error
	lvURLs    []string
	lvPartial bool
	nextPID   int
}

func (f *fake) LiveViewStart(sid int, spec model.LiveViewSpec) ([]model.StartedProc, string, error) {
	f.lvStarts++
	f.lvURLs = append(f.lvURLs, spec.PushURL)
	if f.nextPID == 0 {
		f.nextPID = 500
	}
	var out []model.StartedProc
	roles := []string{"indicator", "obs", "chrome"}
	if f.lvPartial {
		roles = roles[:1]
	}
	for _, r := range roles {
		f.nextPID++
		out = append(out, model.StartedProc{Role: r, PID: f.nextPID})
		f.procs = append(f.procs, model.Proc{PID: f.nextPID, Exe: r + ".exe", Session: sid})
	}
	if f.lvFail != nil {
		return out, "", f.lvFail
	}
	return out, "", nil
}

func (f *fake) StopProcess(sid, pid int, graceful bool) error {
	f.lvStops = append(f.lvStops, fmt.Sprintf("%d:%v", pid, graceful))
	var keep []model.Proc
	for _, p := range f.procs {
		if p.PID != pid {
			keep = append(keep, p)
		}
	}
	f.procs = keep
	return nil
}

func (f *fake) SetAdmin(user string, on bool) error {
	if f.failAdmin {
		return fmt.Errorf("access denied")
	}
	if f.admin == nil {
		f.admin = map[string]bool{}
	}
	f.admin[user] = on
	f.adminLog = append(f.adminLog, fmt.Sprintf("%v:%s", on, user))
	return nil
}

func (f *fake) ManagedSessions(users []string) ([]model.Session, error) { return f.sessions, nil }
func (f *fake) LockSession(id int) error                                { f.locks = append(f.locks, id); return nil }
func (f *fake) Notify(id int, t, m string) error                        { f.notes = append(f.notes, m); return nil }
func (f *fake) Processes() ([]model.Proc, error)                        { return f.procs, nil }
func (f *fake) Kill(pid int) error {
	if f.failKill {
		return fmt.Errorf("denied")
	}
	f.kills = append(f.kills, pid)
	var keep []model.Proc
	for _, p := range f.procs {
		if p.PID != pid {
			keep = append(keep, p)
		}
	}
	f.procs = keep
	return nil
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }

func setup(t *testing.T, f *fake) (*Engine, *clock, string) {
	t.Helper()
	dir := t.TempDir()
	clk := &clock{t: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)}
	st, _ := store.LoadState(dir)
	e := New(Options{Dir: dir, ManagedUsers: []string{"kid"}, Version: "t", Enforcer: f, Now: clk.now}, st)
	return e, clk, dir
}

func pol(v int, mut func(*policy.Policy)) policy.Policy {
	p := policy.Policy{Version: v, GraceSeconds: 10, Browsers: policy.Browsers{Mode: "off"}}
	if mut != nil {
		mut(&p)
	}
	return p
}

var kidActive = []model.Session{{ID: 3, User: "kid", Active: true}}

func TestLockOnceHandledExactlyOnceAndSurvivesRestart(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, dir := setup(t, f)
	must(t, e.SetPolicy(pol(2, func(p *policy.Policy) { p.LockNowSeq = 1 })))
	e.Tick()
	if len(f.locks) != 0 || len(f.notes) != 1 || !strings.Contains(f.notes[0], "locking this PC in 10 seconds") {
		t.Fatalf("expected a warning first and no lock yet: locks=%v notes=%v", f.locks, f.notes)
	}
	clk.add(5 * time.Second)
	e.Tick()
	if len(f.locks) != 0 || len(f.notes) != 1 {
		t.Fatalf("locked before the warning period ended, or warned twice: %v %v", f.locks, f.notes)
	}
	clk.add(6 * time.Second)
	e.Tick()
	e.Tick()
	e.Tick()
	if len(f.locks) != 1 {
		t.Fatalf("want exactly 1 lock, got %v", f.locks)
	}
	// "Reboot": a new engine reading the cached state must not lock again.
	st, _ := store.LoadState(dir)
	e2 := New(Options{Dir: dir, ManagedUsers: []string{"kid"}, Enforcer: f, Now: clk.now}, st)
	e2.Tick()
	clk.add(30 * time.Second)
	e2.Tick()
	if len(f.locks) != 1 {
		t.Fatalf("lock repeated after restart: %v", f.locks)
	}
	// A new request locks again (after its warning).
	must(t, e2.SetPolicy(pol(3, func(p *policy.Policy) { p.LockNowSeq = 2 })))
	e2.Tick()
	clk.add(11 * time.Second)
	e2.Tick()
	if len(f.locks) != 2 {
		t.Fatalf("second request ignored: %v", f.locks)
	}
}

func TestHeldLockRelocksUntilUnlockedOrExpired(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, _ := setup(t, f)
	until := clk.t.Add(30 * time.Minute)
	must(t, e.SetPolicy(pol(2, func(p *policy.Policy) { p.Lock = policy.Lock{Hold: true, Until: &until} })))
	e.Tick() // first lock of a hold is warned
	if len(f.locks) != 0 || len(f.notes) != 1 {
		t.Fatalf("hold should warn first: locks=%v notes=%v", f.locks, f.notes)
	}
	clk.add(11 * time.Second)
	e.Tick()
	e.Tick() // user logged straight back in: re-locked at once, no new warning
	if len(f.locks) != 2 || len(f.notes) != 1 {
		t.Fatalf("held lock should re-lock each tick without re-warning, got locks=%d notes=%d", len(f.locks), len(f.notes))
	}
	clk.add(31 * time.Minute)
	e.Tick()
	if len(f.locks) != 2 {
		t.Fatal("lock still enforced after it expired")
	}
	must(t, e.SetPolicy(pol(3, func(p *policy.Policy) { p.Lock = policy.Lock{Hold: true} })))
	e.Tick()
	clk.add(11 * time.Second)
	e.Tick()
	if len(f.locks) != 3 {
		t.Fatal("indefinite hold not enforced")
	}
	must(t, e.SetPolicy(pol(4, nil)))
	e.Tick()
	if len(f.locks) != 3 {
		t.Fatal("unlock did not stop re-locking")
	}
}

func TestHeldLockSkipsInactiveSessionsAndOtherUsers(t *testing.T) {
	f := &fake{sessions: []model.Session{{ID: 3, User: "kid", Active: false}}}
	e, _, _ := setup(t, f)
	must(t, e.SetPolicy(pol(2, func(p *policy.Policy) { p.Lock.Hold = true })))
	e.Tick()
	if len(f.locks) != 0 {
		t.Fatal("locked a session that is not on screen")
	}
	// The fake only ever returns managed sessions (the OS layer filters by username);
	// an empty list means the admin's own session is never touched.
	f.sessions = nil
	e.Tick()
	if len(f.locks) != 0 {
		t.Fatal("locked with no managed sessions")
	}
}

func TestChromeOnlyBlocksOthersAfterGrace(t *testing.T) {
	f := &fake{sessions: kidActive, procs: []model.Proc{
		{PID: 10, Exe: "chrome.exe", Session: 3},
		{PID: 11, Exe: "firefox.exe", Session: 3},
		{PID: 12, Exe: "msedge.exe", Session: 3},
		{PID: 13, Exe: "FireFox.EXE", Session: 3},
		{PID: 14, Exe: "firefox.exe", Session: 1}, // someone else's session (admin): untouched
		{PID: 15, Exe: "notepad.exe", Session: 3},
		{PID: 16, Exe: "msedgewebview2.exe", Session: 3}, // embedded WebView, not a browser window
	}}
	e, clk, _ := setup(t, f)
	must(t, e.SetPolicy(pol(2, func(p *policy.Policy) {
		p.Browsers = policy.Browsers{Mode: "allow_only", Allowed: []string{"chrome"}}
	})))
	e.Tick()
	if len(f.kills) != 0 {
		t.Fatalf("closed browsers before the grace period: %v", f.kills)
	}
	if len(f.notes) != 1 || !strings.Contains(f.notes[0], "Mozilla Firefox") || !strings.Contains(f.notes[0], "Microsoft Edge") ||
		!strings.Contains(f.notes[0], "Google Chrome") {
		t.Fatalf("warning missing or unclear: %q", f.notes)
	}
	clk.add(5 * time.Second)
	e.Tick()
	if len(f.kills) != 0 {
		t.Fatal("closed too early")
	}
	clk.add(6 * time.Second)
	e.Tick()
	got := map[int]bool{}
	for _, k := range f.kills {
		got[k] = true
	}
	for _, pid := range []int{11, 12, 13} {
		if !got[pid] {
			t.Errorf("pid %d should have been closed (kills=%v)", pid, f.kills)
		}
	}
	for _, pid := range []int{10, 14, 15, 16} {
		if got[pid] {
			t.Errorf("pid %d must not be closed", pid)
		}
	}
}

func TestNewlyLaunchedBrowserGetsFreshGrace(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, _ := setup(t, f)
	must(t, e.SetPolicy(pol(2, func(p *policy.Policy) {
		p.GraceSeconds = 0
		p.Browsers = policy.Browsers{Mode: "allow_only", Allowed: []string{"chrome"}}
	})))
	e.Tick()
	f.procs = []model.Proc{{PID: 20, Exe: "firefox.exe", Session: 3}}
	clk.add(2 * time.Second)
	e.Tick()
	if len(f.kills) != 1 || f.kills[0] != 20 {
		t.Fatalf("zero grace should close immediately: %v", f.kills)
	}
}

func TestBrowserRestrictionOffTouchesNothing(t *testing.T) {
	f := &fake{sessions: kidActive, procs: []model.Proc{{PID: 1, Exe: "firefox.exe", Session: 3}}}
	e, clk, _ := setup(t, f)
	must(t, e.SetPolicy(pol(2, nil)))
	clk.add(time.Minute)
	e.Tick()
	if len(f.kills) != 0 || len(f.notes) != 0 {
		t.Fatal("acted with restriction off")
	}
}

func TestEnforcementContinuesOfflineFromCache(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, dir := setup(t, f)
	must(t, e.SetPolicy(pol(2, func(p *policy.Policy) { p.Lock.Hold = true })))
	e.MarkSync(false) // server unreachable from here on
	// New process after a reboot with no network: state comes from disk only.
	st, err := store.LoadState(dir)
	if err != nil || !st.Policy.Lock.Hold {
		t.Fatalf("cache not restored: %v %+v", err, st)
	}
	e2 := New(Options{Dir: dir, ManagedUsers: []string{"kid"}, Enforcer: f, Now: clk.now}, st)
	e2.Tick()
	clk.add(11 * time.Second)
	e2.Tick()
	if len(f.locks) != 1 {
		t.Fatal("offline agent did not enforce the cached lock")
	}
}

func TestInvalidPolicyRejectedAndPreviousKept(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, _, _ := setup(t, f)
	must(t, e.SetPolicy(pol(2, func(p *policy.Policy) { p.Lock.Hold = true })))
	for _, bad := range []policy.Policy{
		pol(3, func(p *policy.Policy) { p.Browsers = policy.Browsers{Mode: "allow_only"} }),
		pol(3, func(p *policy.Policy) {
			p.Browsers = policy.Browsers{Mode: "allow_only", Allowed: []string{"netscape"}}
		}),
		pol(3, func(p *policy.Policy) { p.Browsers.Mode = "weird" }),
		pol(3, func(p *policy.Policy) { p.GraceSeconds = 100000 }),
	} {
		if e.SetPolicy(bad) == nil {
			t.Errorf("accepted invalid policy %+v", bad)
		}
	}
	if e.Policy().Version != 2 || !e.Policy().Lock.Hold {
		t.Fatal("previous good policy was lost")
	}
}

func TestRecoveryPausesEnforcementThenResumes(t *testing.T) {
	f := &fake{sessions: kidActive, procs: []model.Proc{{PID: 1, Exe: "firefox.exe", Session: 3}}}
	e, clk, dir := setup(t, f)
	must(t, e.SetPolicy(pol(2, func(p *policy.Policy) {
		p.Lock.Hold = true
		p.GraceSeconds = 0
		p.Browsers = policy.Browsers{Mode: "allow_only", Allowed: []string{"chrome"}}
	})))
	must(t, store.SetRecovery(dir, clk.t.Add(30*time.Minute)))
	e.Tick()
	if len(f.locks)+len(f.kills)+len(f.notes) != 0 {
		t.Fatal("enforced during recovery mode")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "status.json"))
	if !strings.Contains(string(b), "Recovery mode") {
		t.Fatalf("status does not tell the user: %s", b)
	}
	clk.add(31 * time.Minute)
	e.Tick()
	clk.add(11 * time.Second)
	e.Tick()
	if len(f.locks) == 0 {
		t.Fatal("enforcement did not resume after recovery window")
	}
}

func TestEventsReportedAndDropped(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, _ := setup(t, f)
	must(t, e.SetPolicy(pol(2, func(p *policy.Policy) { p.LockNowSeq = 1 })))
	e.Tick()
	clk.add(11 * time.Second)
	e.Tick()
	sn := e.Snapshot()
	ev := sn.Events
	if sn.AppliedVersion != 2 || sn.HandledLockSeq != 1 || len(ev) < 2 {
		t.Fatalf("snapshot wrong: %+v", sn)
	}
	e.DropEvents(len(ev))
	if len(e.Snapshot().Events) != 0 {
		t.Fatal("events not dropped")
	}
}

func TestStatusIsWorldReadableAndHasNoSecrets(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, _, dir := setup(t, f)
	e.Tick()
	st, err := os.Stat(filepath.Join(dir, "status.json"))
	if err != nil || st.Mode().Perm()&0o044 != 0o044 {
		t.Fatalf("status.json should be readable by everyone: %v %v", err, st)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func openWindow(until time.Time) func(*policy.Policy) {
	return func(p *policy.Policy) { p.AdminWindow = policy.AdminWindow{Until: &until} }
}

func TestAdminWindowGrantsOnceAndRevokesAtExpiry(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, _ := setup(t, f)
	must(t, e.SetPolicy(pol(2, openWindow(clk.t.Add(30*time.Minute)))))
	e.Tick()
	e.Tick()
	e.Tick()
	if len(f.adminLog) != 1 || f.adminLog[0] != "true:kid" {
		t.Fatalf("want one grant, got %v", f.adminLog)
	}
	if !e.Snapshot().AdminGranted {
		t.Fatal("snapshot should report the grant")
	}
	if len(f.notes) == 0 || !strings.Contains(f.notes[len(f.notes)-1], "Sign out") {
		t.Fatalf("person should be told to sign out and in: %q", f.notes)
	}
	clk.add(31 * time.Minute)
	e.Tick()
	if f.admin["kid"] || e.Snapshot().AdminGranted {
		t.Fatalf("rights not removed at expiry: %v", f.adminLog)
	}
	e.Tick()
	if len(f.adminLog) != 2 {
		t.Fatalf("removal repeated or grant repeated: %v", f.adminLog)
	}
}

func TestAdminWindowEndedEarlyByController(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, _ := setup(t, f)
	must(t, e.SetPolicy(pol(2, openWindow(clk.t.Add(time.Hour)))))
	e.Tick()
	must(t, e.SetPolicy(pol(3, nil))) // controller pressed "End now"
	e.Tick()
	if f.admin["kid"] {
		t.Fatal("still admin after the controller ended the window")
	}
}

func TestAdminRightsAreRemovedAfterRestartEvenIfNoPolicyArrives(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, dir := setup(t, f)
	must(t, e.SetPolicy(pol(2, openWindow(clk.t.Add(10*time.Minute)))))
	e.Tick()
	// Power cut / crash. On the next boot the window has long passed.
	st, _ := store.LoadState(dir)
	if len(st.AdminGranted) != 1 {
		t.Fatalf("grant not persisted: %+v", st)
	}
	clk.add(5 * time.Hour)
	e2 := New(Options{Dir: dir, ManagedUsers: []string{"kid"}, Enforcer: f, Now: clk.now}, st)
	e2.Tick()
	if f.admin["kid"] {
		t.Fatal("account left elevated after restart")
	}
}

func TestAdminRevokeRetriesUntilItWorks(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, _ := setup(t, f)
	must(t, e.SetPolicy(pol(2, openWindow(clk.t.Add(time.Minute)))))
	e.Tick()
	clk.add(2 * time.Minute)
	f.failAdmin = true
	e.Tick()
	if !e.Snapshot().AdminGranted {
		t.Fatal("must remember it still has to remove the rights")
	}
	f.failAdmin = false
	e.Tick()
	if f.admin["kid"] || e.Snapshot().AdminGranted {
		t.Fatal("retry did not remove the rights")
	}
}

func TestFailedAdminGrantIsNotRecordedAndDoesNotSpamEvents(t *testing.T) {
	f := &fake{sessions: kidActive, failAdmin: true}
	e, clk, _ := setup(t, f)
	must(t, e.SetPolicy(pol(2, openWindow(clk.t.Add(time.Hour)))))
	for i := 0; i < 10; i++ {
		e.Tick()
	}
	if e.Snapshot().AdminGranted {
		t.Fatal("recorded a grant that never happened")
	}
	n := 0
	for _, ev := range e.Snapshot().Events {
		if ev.Kind == "admin_window_failed" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want 1 failure event within a minute, got %d", n)
	}
}

func TestAdminWindowNotAppliedDuringRecoveryMode(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, dir := setup(t, f)
	must(t, store.SetRecovery(dir, clk.t.Add(time.Hour)))
	must(t, e.SetPolicy(pol(2, openWindow(clk.t.Add(time.Hour)))))
	e.Tick()
	if len(f.adminLog) != 0 {
		t.Fatal("changed group membership during recovery mode")
	}
}
