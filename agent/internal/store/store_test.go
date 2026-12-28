package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"together/agent/internal/policy"
)

func TestRecoveryCode(t *testing.T) {
	code, salt, hash, err := NewRecovery()
	if err != nil {
		t.Fatal(err)
	}
	c := Config{RecoverySalt: salt, RecoveryHash: hash}
	if !CheckRecovery(c, code) {
		t.Fatal("correct code rejected")
	}
	if !CheckRecovery(c, " "+lower(code)+" ") {
		t.Fatal("case/dash/space variants should be accepted")
	}
	if CheckRecovery(c, "AAAA-AAAA-AAAA-AAAA") || CheckRecovery(Config{}, code) {
		t.Fatal("wrong code accepted")
	}
}

func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func TestStateFallsBackToBackupWhenCorrupt(t *testing.T) {
	dir := t.TempDir()
	s := State{Policy: policy.Policy{Version: 5, Browsers: policy.Browsers{Mode: "off"}}}
	if err := SaveState(dir, s); err != nil {
		t.Fatal(err)
	}
	s.Policy.Version = 6
	if err := SaveState(dir, s); err != nil { // creates .bak holding version 5
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Private(dir), "state.json"), []byte("{garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := LoadState(dir)
	if err != nil || got.Policy.Version != 5 {
		t.Fatalf("want fallback to v5, got %+v err=%v", got.Policy.Version, err)
	}
}

func TestMissingStateIsFreshInstall(t *testing.T) {
	s, err := LoadState(t.TempDir())
	if err != nil || s.Policy.Browsers.Mode != "off" {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestRecoveryWindowRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if !RecoveryUntil(dir).IsZero() {
		t.Fatal("expected zero time")
	}
	u := time.Now().Add(time.Hour).Truncate(time.Second)
	if err := SetRecovery(dir, u); err != nil {
		t.Fatal(err)
	}
	if !RecoveryUntil(dir).Equal(u) {
		t.Fatal("round trip failed")
	}
}
