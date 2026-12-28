// Package policy is the desired state sent by the server.
package policy

import (
	"errors"
	"fmt"
	"regexp"
	"time"

	"together/agent/internal/browsers"
)

type Lock struct {
	Hold  bool       `json:"hold"`
	Until *time.Time `json:"until"`
}

type Browsers struct {
	Mode    string   `json:"mode"` // "off" | "allow_only"
	Allowed []string `json:"allowed"`
}

// AdminWindow temporarily lets the managed account act as an administrator (set by the controller).
type AdminWindow struct {
	Until *time.Time `json:"until"`
}

// LiveView lets the controller watch what the PC's OBS virtual camera shows, for a limited time.
// The stream id and password are random and new for every start.
type LiveView struct {
	Until    *time.Time `json:"until"`
	StreamID string     `json:"stream_id"`
	Password string     `json:"password"`
}

type Policy struct {
	Version      int         `json:"version"`
	AdminWindow  AdminWindow `json:"admin_window"`
	LiveView     LiveView    `json:"live_view"`
	Lock         Lock        `json:"lock"`
	LockNowSeq   int         `json:"lock_now_seq"`
	Browsers     Browsers    `json:"browsers"`
	GraceSeconds int         `json:"grace_seconds"`
}

// LockHeld reports whether sessions must be kept locked at time now.
func (p Policy) LockHeld(now time.Time) bool {
	if !p.Lock.Hold {
		return false
	}
	return p.Lock.Until == nil || now.Before(*p.Lock.Until)
}

// AdminWindowOpen reports whether the managed accounts should currently hold administrator rights.
func (p Policy) AdminWindowOpen(now time.Time) bool {
	return p.AdminWindow.Until != nil && now.Before(*p.AdminWindow.Until)
}

// LiveViewOpen reports whether a live view should currently be running.
func (p Policy) LiveViewOpen(now time.Time) bool {
	lv := p.LiveView
	return lv.Until != nil && now.Before(*lv.Until) && lv.StreamID != "" && lv.Password != ""
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9]{6,64}$`)

// BlockedExes lists executables that must not run, or nil if browser restriction is off.
func (p Policy) BlockedExes() []string {
	if p.Browsers.Mode != "allow_only" {
		return nil
	}
	return browsers.BlockedExes(p.Browsers.Allowed)
}

// Validate rejects policies this agent does not understand rather than half-applying them.
func (p Policy) Validate() error {
	if p.Version < 0 || p.LockNowSeq < 0 {
		return errors.New("negative version or sequence")
	}
	if p.GraceSeconds < 0 || p.GraceSeconds > 600 {
		return fmt.Errorf("grace_seconds %d out of range", p.GraceSeconds)
	}
	// These go into a web address and a command line, so only plain letters and digits are accepted.
	if p.LiveView.StreamID != "" && !idPattern.MatchString(p.LiveView.StreamID) {
		return errors.New("live_view stream_id has unexpected characters")
	}
	if p.LiveView.Password != "" && !idPattern.MatchString(p.LiveView.Password) {
		return errors.New("live_view password has unexpected characters")
	}
	switch p.Browsers.Mode {
	case "off":
	case "allow_only":
		if len(p.Browsers.Allowed) == 0 {
			return errors.New("allow_only with no allowed browsers")
		}
	default:
		return fmt.Errorf("unknown browser mode %q", p.Browsers.Mode)
	}
	for _, k := range p.Browsers.Allowed {
		if !browsers.Known(k) {
			return fmt.Errorf("unknown browser %q", k)
		}
	}
	return nil
}
