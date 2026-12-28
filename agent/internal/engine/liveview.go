package engine

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"together/agent/internal/model"
	"together/agent/internal/policy"
	"together/agent/internal/store"
)

// Live view: while the controller has one open, the agent starts three things in the managed person's session:
//   1. an always-on-top red "LIVE VIEW" badge in the corner of the screen (if it cannot start, nothing else does),
//   2. OBS with its Virtual Camera (what they already use to compose the picture),
//   3. a Chrome window publishing that virtual camera to VDO.Ninja under a random one-time id and password.
// It stops at the time limit, when the controller stops it, in recovery mode, or if the person closes the badge or
// the Chrome window (which is their right: it is not restarted until the controller starts a new one).
// It only works if an administrator at this PC allowed it when enrolling (--allow-live-view).

const (
	lvRetryEvery = 60 * time.Second
	lvDefaultVDO = "https://vdo.ninja"
)

type liveView struct {
	procs     []model.StartedProc
	session   int
	streamID  string // which start we are running, so a new start gets a clean slate
	retryAt   time.Time
	deadFor   string // stream id the person shut down on this PC; not restarted
	state     string
	lastErr   string
	lastErrAt time.Time
}

func (e *Engine) pushURL(pol policy.Policy) string {
	base := strings.TrimRight(e.opt.VDOBase, "/")
	if base == "" {
		base = lvDefaultVDO
	}
	q := url.Values{}
	q.Set("push", pol.LiveView.StreamID)
	q.Set("password", pol.LiveView.Password)
	// OBS Virtual Camera as the camera, no microphone, start without a click, hide the page's own controls.
	return base + "/?" + q.Encode() + "&videodevice=OBS&audiodevice=0&webcam&autostart&cleanoutput"
}

// enforceLiveView is called every tick (also in recovery mode, where it only shuts things down).
func (e *Engine) enforceLiveView(now time.Time, pol policy.Policy, sessions []model.Session, paused bool) {
	lv := &e.lv
	want := !paused && pol.LiveViewOpen(now)

	// After a crash or restart, stop whatever an earlier run left behind.
	if len(lv.procs) == 0 && len(e.state.LiveViewProcs) > 0 {
		lv.procs = e.state.LiveViewProcs
		e.stopLiveView("cleaning up after a restart")
	}

	if !want {
		if len(lv.procs) > 0 {
			why := "time is up or the controller stopped it"
			if paused {
				why = "recovery mode"
			}
			e.stopLiveView(why)
		}
		lv.state, lv.deadFor, lv.streamID = "", "", ""
		return
	}
	if lv.streamID != pol.LiveView.StreamID { // a new start
		lv.streamID, lv.retryAt, lv.lastErr = pol.LiveView.StreamID, time.Time{}, ""
	}
	if !e.opt.LiveViewAllowed {
		if lv.state != "not allowed on this PC" {
			e.event("live_view_refused", "not enabled on this PC (enroll with --allow-live-view)")
		}
		lv.state = "not allowed on this PC"
		return
	}
	if lv.deadFor == pol.LiveView.StreamID {
		lv.state = "stopped on this PC"
		return
	}

	var sess *model.Session
	for i := range sessions {
		if sessions[i].Active {
			sess = &sessions[i]
			break
		}
	}
	if sess == nil { // nobody on the screen: nothing to show, and the badge would be gone too
		if len(lv.procs) > 0 {
			e.stopLiveView("no one is signed in on screen")
		}
		lv.state = "waiting for someone to be signed in"
		return
	}

	if len(lv.procs) > 0 {
		if lv.session != sess.ID || !e.liveViewAlive() {
			e.stopLiveView("the badge or the stream window was closed on the PC")
			lv.deadFor = pol.LiveView.StreamID
			lv.state = "stopped on this PC"
			return
		}
		_ = store.WriteBeat(e.opt.Dir, now)
		lv.state = "on"
		return
	}

	if now.Before(lv.retryAt) {
		return
	}
	for _, x := range pol.BlockedExes() {
		if x == "chrome.exe" {
			lv.state = "failed: Chrome is not allowed by the browser rules"
			lv.retryAt = now.Add(lvRetryEvery)
			return
		}
	}
	lv.state = "starting"
	_ = store.WriteBeat(e.opt.Dir, now)
	procs, note, err := e.opt.Enforcer.LiveViewStart(sess.ID, model.LiveViewSpec{
		PushURL: e.pushURL(pol), ObsPath: e.opt.ObsPath, ChromePath: e.opt.ChromePath,
		SelfExe: e.opt.SelfExe, BeatPath: store.BeatPath(e.opt.Dir), Label: "LIVE VIEW  -  Together",
	})
	if len(procs) > 0 { // remember even partial starts so they get stopped
		lv.procs, lv.session = procs, sess.ID
		e.state.LiveViewProcs = procs
		_ = store.SaveState(e.opt.Dir, e.state)
	}
	if err != nil {
		if len(procs) > 0 {
			e.stopLiveView("start failed")
		}
		lv.state = "failed: " + err.Error()
		lv.retryAt = now.Add(lvRetryEvery)
		if lv.lastErr != err.Error() || now.Sub(lv.lastErrAt) > 10*time.Minute {
			e.event("live_view_failed", err.Error())
			lv.lastErr, lv.lastErrAt = err.Error(), now
		}
		return
	}
	lv.state = "on"
	if note != "" {
		lv.state = "on (" + note + ")"
	}
	e.event("live_view_started", fmt.Sprintf("until %s", pol.LiveView.Until.UTC().Format(time.RFC3339)))
}

// liveViewAlive reports whether the badge and the stream window are both still running.
func (e *Engine) liveViewAlive() bool {
	procs, err := e.opt.Enforcer.Processes()
	if err != nil {
		return true // cannot tell; do not tear down on a hiccup
	}
	alive := map[int]bool{}
	for _, p := range procs {
		alive[p.PID] = true
	}
	for _, sp := range e.lv.procs {
		if (sp.Role == "indicator" || sp.Role == "chrome") && !alive[sp.PID] {
			return false
		}
	}
	return true
}

// stopLiveView stops everything started for the live view: OBS politely (so it does not complain at its next start),
// the rest at once.
func (e *Engine) stopLiveView(why string) {
	lv := &e.lv
	if len(lv.procs) == 0 {
		return
	}
	for _, role := range []string{"chrome", "obs", "indicator"} {
		for _, sp := range lv.procs {
			if sp.Role == role {
				if err := e.opt.Enforcer.StopProcess(lv.session, sp.PID, role == "obs"); err != nil {
					e.opt.Logf("live view: cannot stop %s (pid %d): %v", role, sp.PID, err)
				}
			}
		}
	}
	lv.procs = nil
	e.state.LiveViewProcs = nil
	_ = store.SaveState(e.opt.Dir, e.state)
	e.event("live_view_stopped", why)
}
