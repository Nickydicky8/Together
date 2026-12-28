// Package store persists the agent's config, last-known policy and status on disk.
package store

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"together/agent/internal/model"
	"together/agent/internal/policy"
)

type Config struct {
	ServerURL       string   `json:"server_url"`
	Token           string   `json:"token"`
	DeviceID        int      `json:"device_id"`
	ManagedUsers    []string `json:"managed_users"`
	RecoverySalt    string   `json:"recovery_salt"`
	RecoveryHash    string   `json:"recovery_hash"`
	InsecureHTTP    bool     `json:"insecure_http"`
	SyncIntervalSec int      `json:"sync_interval_sec"`
	// Live view is off unless someone at this PC (an administrator) turned it on when enrolling.
	LiveViewAllowed bool   `json:"live_view_allowed"`
	ObsPath         string `json:"obs_path"`
	ChromePath      string `json:"chrome_path"`
	VDOBase         string `json:"vdo_base"`
}

type State struct {
	Policy         policy.Policy `json:"policy"`
	HandledLockSeq int           `json:"handled_lock_seq"`
	// AdminGranted lists accounts this agent added to Administrators and must take out again.
	AdminGranted []string `json:"admin_granted"`
	// LiveViewProcs are programs started for a live view; they are stopped again if the agent restarts.
	LiveViewProcs []model.StartedProc `json:"live_view_procs"`
}

type Status struct {
	Updated        time.Time  `json:"updated"`
	AgentVersion   string     `json:"agent_version"`
	ServerOnline   bool       `json:"server_online"`
	LastSync       *time.Time `json:"last_sync"`
	PolicyVersion  int        `json:"policy_version"`
	LockHeld       bool       `json:"lock_held"`
	BrowserMode    string     `json:"browser_mode"`
	AllowedBrowser []string   `json:"allowed_browsers"`
	ManagedUsers   []string   `json:"managed_users"`
	RecoveryUntil  *time.Time `json:"recovery_until"`
	Message        string     `json:"message"`
	// LiveView is empty when no live view is running; otherwise what is happening. Shown here on purpose.
	LiveView string `json:"live_view"`
}

// Dir is where the agent keeps its files.
func Dir() string {
	if d := os.Getenv("TOGETHER_AGENT_DIR"); d != "" {
		return d
	}
	if runtime.GOOS == "windows" {
		pd := os.Getenv("ProgramData")
		if pd == "" {
			pd = `C:\ProgramData`
		}
		return filepath.Join(pd, "Together")
	}
	return "./together-agent-data"
}

// Private returns the folder holding the token, cached policy and recovery state.
// The installer gives it SYSTEM/Administrators-only permissions so a standard user cannot read or edit it.
func Private(dir string) string { return filepath.Join(dir, "private") }

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func LoadConfig(dir string) (Config, error) {
	var c Config
	b, err := os.ReadFile(filepath.Join(Private(dir), "config.json"))
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("config.json is corrupt: %w", err)
	}
	if c.SyncIntervalSec <= 0 {
		c.SyncIntervalSec = 5
	}
	return c, nil
}

func SaveConfig(dir string, c Config) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	return writeAtomic(filepath.Join(Private(dir), "config.json"), b, 0o600)
}

// LoadState reads the cached policy, falling back to the previous good copy if the file is damaged.
// A missing state is not an error (fresh install): it yields the zero policy, which restricts nothing.
func LoadState(dir string) (State, error) {
	var lastErr error
	for _, name := range []string{"state.json", "state.json.bak"} {
		b, err := os.ReadFile(filepath.Join(Private(dir), name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			lastErr = err
			continue
		}
		var s State
		if err := json.Unmarshal(b, &s); err != nil {
			lastErr = fmt.Errorf("%s: %w", name, err)
			continue
		}
		if s.Policy.Browsers.Mode == "" {
			s.Policy.Browsers.Mode = "off"
		}
		return s, nil
	}
	s := State{}
	s.Policy.Browsers.Mode = "off"
	return s, lastErr
}

func SaveState(dir string, s State) error {
	path := filepath.Join(Private(dir), "state.json")
	if old, err := os.ReadFile(path); err == nil {
		_ = writeAtomic(path+".bak", old, 0o600)
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return writeAtomic(path, b, 0o600)
}

// WriteStatus is world-readable on purpose: the managed user can always see what the agent is doing.
func WriteStatus(dir string, s Status) error {
	s.Updated = time.Now().UTC()
	b, _ := json.MarshalIndent(s, "", "  ")
	return writeAtomic(filepath.Join(dir, "status.json"), b, 0o644)
}

// ---- recovery ----

const recoveryAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func normRecovery(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(code) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func hashRecovery(code string, salt []byte) (string, error) {
	k, err := pbkdf2.Key(sha256.New, normRecovery(code), salt, 200_000, 32)
	return hex.EncodeToString(k), err
}

// NewRecovery makes a fresh recovery code (shown once) and the salted hash to store.
func NewRecovery() (code, salt, hash string, err error) {
	raw := make([]byte, 16)
	if _, err = rand.Read(raw); err != nil {
		return
	}
	chars := make([]byte, 16)
	for i := range chars {
		chars[i] = recoveryAlphabet[int(raw[i])%len(recoveryAlphabet)]
	}
	code = fmt.Sprintf("%s-%s-%s-%s", chars[0:4], chars[4:8], chars[8:12], chars[12:16])
	s := make([]byte, 16)
	if _, err = rand.Read(s); err != nil {
		return
	}
	salt = hex.EncodeToString(s)
	hash, err = hashRecovery(code, s)
	return
}

func CheckRecovery(c Config, code string) bool {
	salt, err := hex.DecodeString(c.RecoverySalt)
	if err != nil || c.RecoveryHash == "" {
		return false
	}
	got, err := hashRecovery(code, salt)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(c.RecoveryHash)) == 1
}

func SetRecovery(dir string, until time.Time) error {
	return writeAtomic(filepath.Join(Private(dir), "recovery.json"), []byte(fmt.Sprintf(`{"until":%q}`, until.UTC().Format(time.RFC3339))), 0o600)
}

func RecoveryUntil(dir string) time.Time {
	b, err := os.ReadFile(filepath.Join(Private(dir), "recovery.json"))
	if err != nil {
		return time.Time{}
	}
	var v struct {
		Until time.Time `json:"until"`
	}
	if json.Unmarshal(b, &v) != nil {
		return time.Time{}
	}
	return v.Until
}

// WriteBeat is a heartbeat the on-screen indicator watches; if the agent stops, the indicator closes itself.
func WriteBeat(dir string, now time.Time) error {
	return writeAtomic(filepath.Join(dir, "liveview.beat"), []byte(now.UTC().Format(time.RFC3339)), 0o644)
}

// BeatPath is where the heartbeat lives.
func BeatPath(dir string) string { return filepath.Join(dir, "liveview.beat") }
