package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"together/agent/internal/model"
	"together/agent/internal/policy"
	"together/agent/internal/store"
)

func lvSetup(t *testing.T, f *fake, allowed bool) (*Engine, *clock, string) {
	t.Helper()
	dir := t.TempDir()
	clk := &clock{t: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)}
	st, _ := store.LoadState(dir)
	e := New(Options{Dir: dir, ManagedUsers: []string{"kid"}, Version: "t", Enforcer: f, Now: clk.now,
		LiveViewAllowed: allowed, SelfExe: `C:\x\together-agent.exe`}, st)
	return e, clk, dir
}

func lvPol(v int, clk *clock, d time.Duration, id string) policy.Policy {
	until := clk.t.Add(d)
	return pol(v, func(p *policy.Policy) {
		p.LiveView = policy.LiveView{Until: &until, StreamID: id, Password: "pw12345678"}
	})
}

func hasEvent(e *Engine, kind string) bool {
	for _, ev := range e.Snapshot().Events {
		if ev.Kind == kind {
			return true
		}
	}
	return false
}

func TestLiveViewRefusedUnlessAllowedOnThisPC(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, _ := lvSetup(t, f, false)
	must(t, e.SetPolicy(lvPol(2, clk, 30*time.Minute, "tgabc12345")))
	e.Tick()
	e.Tick()
	if f.lvStarts != 0 {
		t.Fatal("started a live view on a PC that did not allow it")
	}
	if e.Snapshot().LiveViewState != "not allowed on this PC" || !hasEvent(e, "live_view_refused") {
		t.Fatalf("not reported: %q", e.Snapshot().LiveViewState)
	}
}

func TestLiveViewStartsOnceThenStopsAtTimeLimit(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, dir := lvSetup(t, f, true)
	must(t, e.SetPolicy(lvPol(2, clk, 30*time.Minute, "tgabc12345")))
	e.Tick()
	e.Tick()
	e.Tick()
	if f.lvStarts != 1 {
		t.Fatalf("want exactly one start, got %d", f.lvStarts)
	}
	u := f.lvURLs[0]
	for _, want := range []string{"https://vdo.ninja/?", "push=tgabc12345", "password=pw12345678", "videodevice=OBS", "audiodevice=0", "autostart"} {
		if !strings.Contains(u, want) {
			t.Errorf("push url %q lacks %q", u, want)
		}
	}
	if e.Snapshot().LiveViewState != "on" || !hasEvent(e, "live_view_started") {
		t.Fatalf("state %q", e.Snapshot().LiveViewState)
	}
	if _, err := os.Stat(filepath.Join(dir, "liveview.beat")); err != nil {
		t.Fatal("heartbeat for the on-screen badge was not written")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "status.json"))
	if !strings.Contains(string(b), `"live_view": "on"`) {
		t.Fatalf("the person cannot see it in status.json: %s", b)
	}
	clk.add(31 * time.Minute)
	e.Tick()
	if len(f.lvStops) != 3 || e.Snapshot().LiveViewState != "" || !hasEvent(e, "live_view_stopped") {
		t.Fatalf("not stopped at the limit: stops=%v state=%q", f.lvStops, e.Snapshot().LiveViewState)
	}
	// OBS is closed gently, the rest at once.
	graceful := 0
	for _, s := range f.lvStops {
		if strings.HasSuffix(s, ":true") {
			graceful++
		}
	}
	if graceful != 1 {
		t.Fatalf("only OBS should be closed gracefully: %v", f.lvStops)
	}
	e.Tick()
	if f.lvStarts != 1 {
		t.Fatal("restarted after the time limit")
	}
}

func TestLiveViewStopsWhenControllerEndsIt(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, _ := lvSetup(t, f, true)
	must(t, e.SetPolicy(lvPol(2, clk, time.Hour, "tgabc12345")))
	e.Tick()
	must(t, e.SetPolicy(pol(3, nil)))
	e.Tick()
	if len(f.lvStops) != 3 || len(f.procs) != 0 {
		t.Fatalf("still running after being ended: %v %v", f.lvStops, f.procs)
	}
}

func TestLiveViewPausedByRecoveryMode(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, dir := lvSetup(t, f, true)
	must(t, e.SetPolicy(lvPol(2, clk, 2*time.Hour, "tgabc12345")))
	e.Tick()
	must(t, store.SetRecovery(dir, clk.t.Add(30*time.Minute)))
	e.Tick()
	if len(f.lvStops) != 3 {
		t.Fatalf("recovery mode must stop the live view: %v", f.lvStops)
	}
	e.Tick()
	if f.lvStarts != 1 {
		t.Fatal("started during recovery mode")
	}
}

func TestLiveViewClosedOnThePCIsRespectedUntilANewStart(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, _ := lvSetup(t, f, true)
	must(t, e.SetPolicy(lvPol(2, clk, time.Hour, "tgabc12345")))
	e.Tick()
	// the person closes the stream window
	var keep []model.Proc
	for _, p := range f.procs {
		if p.Exe != "chrome.exe" {
			keep = append(keep, p)
		}
	}
	f.procs = keep
	e.Tick()
	if len(f.procs) != 0 || e.Snapshot().LiveViewState != "stopped on this PC" {
		t.Fatalf("not stopped: %v %q", f.procs, e.Snapshot().LiveViewState)
	}
	clk.add(5 * time.Minute)
	e.Tick()
	e.Tick()
	if f.lvStarts != 1 {
		t.Fatal("restarted something the person closed")
	}
	must(t, e.SetPolicy(lvPol(3, clk, time.Hour, "tgzzz99999"))) // controller starts a new one
	e.Tick()
	if f.lvStarts != 2 {
		t.Fatalf("a new start was not honoured: %d", f.lvStarts)
	}
}

func TestLiveViewFailureStopsPartialStartAndRetriesSlowly(t *testing.T) {
	f := &fake{sessions: kidActive, lvFail: errString("OBS not found"), lvPartial: true}
	e, clk, _ := lvSetup(t, f, true)
	must(t, e.SetPolicy(lvPol(2, clk, time.Hour, "tgabc12345")))
	e.Tick()
	if f.lvStarts != 1 || len(f.procs) != 0 {
		t.Fatalf("partial start left running: %v", f.procs)
	}
	if !strings.HasPrefix(e.Snapshot().LiveViewState, "failed: OBS not found") {
		t.Fatalf("state %q", e.Snapshot().LiveViewState)
	}
	for i := 0; i < 5; i++ {
		e.Tick()
	}
	if f.lvStarts != 1 {
		t.Fatal("retried every tick")
	}
	f.lvFail = nil
	f.lvPartial = false
	clk.add(61 * time.Second)
	e.Tick()
	if f.lvStarts != 2 || e.Snapshot().LiveViewState != "on" {
		t.Fatalf("did not retry: %d %q", f.lvStarts, e.Snapshot().LiveViewState)
	}
	n := 0
	for _, ev := range e.Snapshot().Events {
		if ev.Kind == "live_view_failed" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("failure reported %d times", n)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestLiveViewWaitsForSignedInPerson(t *testing.T) {
	f := &fake{}
	e, clk, _ := lvSetup(t, f, true)
	must(t, e.SetPolicy(lvPol(2, clk, time.Hour, "tgabc12345")))
	e.Tick()
	if f.lvStarts != 0 || e.Snapshot().LiveViewState != "waiting for someone to be signed in" {
		t.Fatalf("%d %q", f.lvStarts, e.Snapshot().LiveViewState)
	}
	f.sessions = kidActive
	e.Tick()
	if f.lvStarts != 1 {
		t.Fatal("did not start once someone signed in")
	}
	f.sessions = nil // locked / signed out
	e.Tick()
	if len(f.lvStops) != 3 {
		t.Fatalf("kept streaming with nobody on screen: %v", f.lvStops)
	}
}

func TestLiveViewNeverStartsWhenChromeIsBlocked(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, _ := lvSetup(t, f, true)
	until := clk.t.Add(time.Hour)
	must(t, e.SetPolicy(pol(2, func(p *policy.Policy) {
		p.Browsers = policy.Browsers{Mode: "allow_only", Allowed: []string{"firefox"}}
		p.LiveView = policy.LiveView{Until: &until, StreamID: "tgabc12345", Password: "pw12345678"}
	})))
	e.Tick()
	if f.lvStarts != 0 || !strings.Contains(e.Snapshot().LiveViewState, "Chrome") {
		t.Fatalf("%d %q", f.lvStarts, e.Snapshot().LiveViewState)
	}
}

func TestLiveViewLeftoversStoppedAfterRestart(t *testing.T) {
	f := &fake{sessions: kidActive}
	e, clk, dir := lvSetup(t, f, true)
	must(t, e.SetPolicy(lvPol(2, clk, time.Hour, "tgabc12345")))
	e.Tick()
	// the agent dies and starts again after the live view should be over
	clk.add(2 * time.Hour)
	st, _ := store.LoadState(dir)
	if len(st.LiveViewProcs) != 3 {
		t.Fatalf("running programs were not recorded on disk: %v", st.LiveViewProcs)
	}
	e2 := New(Options{Dir: dir, ManagedUsers: []string{"kid"}, Enforcer: f, Now: clk.now, LiveViewAllowed: true}, st)
	e2.Tick()
	if len(f.lvStops) != 3 || len(f.procs) != 0 {
		t.Fatalf("left a live view running: %v %v", f.lvStops, f.procs)
	}
}

func TestPolicyRejectsOddLiveViewIds(t *testing.T) {
	until := time.Now().Add(time.Hour)
	for _, bad := range []string{"a b", "x&y", "a\"b", "", "tg;calc"} {
		p := pol(2, func(p *policy.Policy) {
			p.LiveView = policy.LiveView{Until: &until, StreamID: bad, Password: "pw12345678"}
		})
		if bad != "" && p.Validate() == nil {
			t.Errorf("accepted stream id %q", bad)
		}
	}
	p := pol(2, func(p *policy.Policy) {
		p.LiveView = policy.LiveView{Until: &until, StreamID: "tgabc12345", Password: "a;b"}
	})
	if p.Validate() == nil {
		t.Error("accepted a password with odd characters")
	}
}
