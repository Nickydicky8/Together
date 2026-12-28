// together-agent: enforces the policy set in the Together dashboard on this PC.
//
//	together-agent enroll   --server URL --code CODE --managed-user NAME [--name PC] [--no-install]
//	together-agent run                       (started by the scheduled task)
//	together-agent status                    (anyone can run; shows what is enforced)
//	together-agent recover  --code RECOVERY  [--minutes 60]   (administrator)
//	together-agent uninstall [--purge]       (administrator)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"together/agent/internal/client"
	"together/agent/internal/enforce"
	"together/agent/internal/engine"
	"together/agent/internal/install"
	"together/agent/internal/store"
)

var version = "0.3.0"

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "run":
		err = cmdRun()
	case "enroll":
		err = cmdEnroll(args)
	case "status":
		err = cmdStatus()
	case "recover":
		err = cmdRecover(args)
	case "uninstall":
		err = cmdUninstall(args)
	case "config":
		err = cmdConfig(args)
	case "upgrade":
		err = cmdUpgrade()
	case "indicator": // internal: the on-screen badge, started by the agent during a live view
		err = cmdIndicator(args)
	case "liveview-test":
		err = cmdLiveViewTest()
	case "version":
		fmt.Println(version)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: together-agent <enroll|run|status|recover|config|upgrade|liveview-test|uninstall|version> [flags]`)
}

func cmdEnroll(args []string) error {
	fs := flag.NewFlagSet("enroll", flag.ExitOnError)
	server := fs.String("server", "", "server URL, e.g. https://together.tailnet.ts.net")
	code := fs.String("code", "", "one-time enrollment code from the dashboard")
	name := fs.String("name", "", "display name (default: computer name)")
	insecure := fs.Bool("insecure-http", false, "allow plain http:// (only on a trusted network)")
	force := fs.Bool("force", false, "skip the self-lockout check")
	noInstall := fs.Bool("no-install", false, "only enroll; do not install the scheduled task")
	allowLV := fs.Bool("allow-live-view", false, "let the controller start an on-demand live view (OBS virtual camera) on this PC")
	obsPath := fs.String("obs-path", "", "path to obs64.exe if it is not in the usual place")
	chromePath := fs.String("chrome-path", "", "path to chrome.exe if it is not in the usual place")
	var managed multi
	fs.Var(&managed, "managed-user", "Windows account to manage (repeatable). Administrator accounts are never managed.")
	_ = fs.Parse(args)
	if *server == "" || *code == "" || len(managed) == 0 {
		return errors.New("--server, --code and at least one --managed-user are required")
	}
	host, _ := os.Hostname()
	if *name == "" {
		*name = host
	}
	// Self-lockout guard: whoever runs enroll is the administrator; they must not be a managed account.
	if me, err := user.Current(); err == nil && !*force {
		for _, m := range managed {
			if sameAccount(me.Username, m) {
				return fmt.Errorf("%q is the account running this command. Managed accounts must be separate Standard users, "+
					"otherwise a lock would lock you out. (Use --force only if you really mean it.)", m)
			}
		}
	}
	dir := store.Dir()
	if cfg, err := store.LoadConfig(dir); err == nil && cfg.Token != "" {
		return fmt.Errorf("this PC is already enrolled (device %d). Run `uninstall --purge` first to enrol again", cfg.DeviceID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := client.Enroll(ctx, *server, *insecure, client.EnrollRequest{
		Code: *code, Name: *name, Hostname: host, ManagedUsers: managed, AgentVersion: version})
	if err != nil {
		return fmt.Errorf("enrolment failed: %w", err)
	}
	rcode, salt, hash, err := store.NewRecovery()
	if err != nil {
		return err
	}
	cfg := store.Config{ServerURL: *server, Token: resp.Token, DeviceID: resp.DeviceID, ManagedUsers: managed,
		RecoverySalt: salt, RecoveryHash: hash, InsecureHTTP: *insecure, SyncIntervalSec: resp.SyncInterval,
		LiveViewAllowed: *allowLV, ObsPath: *obsPath, ChromePath: *chromePath}
	if err := store.SaveConfig(dir, cfg); err != nil {
		return err
	}
	if err := store.SaveState(dir, store.State{Policy: resp.Policy}); err != nil {
		return err
	}
	fmt.Printf("Enrolled as device %d (%s). Managed account(s): %s\n", resp.DeviceID, *name, strings.Join(managed, ", "))
	fmt.Printf("\n  RECOVERY CODE (shown once): %s\n\n", rcode)
	fmt.Println("Write it down and keep it where the managed user cannot get it (with the administrator).")
	fmt.Println("It pauses enforcement for an hour if the server or the administrator is unavailable: `together-agent recover --code ...`")
	if *noInstall {
		return nil
	}
	if err := install.Install(dir); err != nil {
		return fmt.Errorf("enrolled, but install failed (%w); run again as Administrator", err)
	}
	fmt.Println("\nInstalled. The agent runs at startup as the scheduled task 'Together Agent' and is visible there.")
	return nil
}

func cmdRun() error {
	dir := store.Dir()
	lg, closeLog := newLogger(dir)
	defer closeLog()
	cfg, err := store.LoadConfig(dir)
	if err != nil {
		return fmt.Errorf("not enrolled: %w", err)
	}
	st, err := store.LoadState(dir)
	if err != nil {
		lg("warning: cached policy unreadable (%v); continuing with last good copy or none", err)
	}
	cl, err := client.New(cfg.ServerURL, cfg.Token, cfg.InsecureHTTP)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	self, _ := os.Executable()
	eng := engine.New(engine.Options{Dir: dir, ManagedUsers: cfg.ManagedUsers, Version: version,
		Enforcer: enforce.NewPlatform(cfg.ManagedUsers), Logf: lg,
		LiveViewAllowed: cfg.LiveViewAllowed, ObsPath: cfg.ObsPath, ChromePath: cfg.ChromePath, VDOBase: cfg.VDOBase, SelfExe: self}, st)
	if cfg.LiveViewAllowed {
		lg("live view is allowed on this PC")
	}
	lg("together-agent %s started; device %d; managed users: %s; cached policy v%d",
		version, cfg.DeviceID, strings.Join(cfg.ManagedUsers, ","), st.Policy.Version)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go syncLoop(ctx, cl, eng, cfg, host, lg)

	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	eng.Tick()
	for {
		select {
		case <-ctx.Done():
			lg("stopping")
			return nil
		case <-tick.C:
			eng.Tick()
		}
	}
}

func syncLoop(ctx context.Context, cl *client.Client, eng *engine.Engine, cfg store.Config, host string, lg func(string, ...any)) {
	interval := time.Duration(cfg.SyncIntervalSec) * time.Second
	wait := interval
	for {
		snap := eng.Snapshot()
		events := snap.Events
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		resp, err := cl.Sync(c, client.SyncRequest{AgentVersion: version, Hostname: host, ManagedUsers: cfg.ManagedUsers,
			AppliedVersion: snap.AppliedVersion, HandledLockSeq: snap.HandledLockSeq, RecoveryActive: snap.Recovery,
			AdminGranted: snap.AdminGranted, LiveViewState: snap.LiveViewState, Events: events})
		cancel()
		switch {
		case err == nil:
			eng.MarkSync(true)
			eng.DropEvents(len(events))
			eng.SetMessage("")
			if perr := eng.SetPolicy(resp.Policy); perr != nil {
				lg("rejected policy: %v", perr)
			}
			if resp.SyncInterval > 0 {
				interval = time.Duration(resp.SyncInterval) * time.Second
			}
			wait = interval
		default:
			eng.MarkSync(false)
			if errors.Is(err, client.ErrUnauthorized) {
				eng.SetMessage(err.Error() + " Restrictions keep applying until the agent is uninstalled or recovered.")
			}
			lg("sync failed: %v (enforcing cached policy)", err)
			if wait < time.Minute {
				wait *= 2
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func cmdStatus() error {
	b, err := os.ReadFile(store.Dir() + string(os.PathSeparator) + "status.json")
	if err != nil {
		return fmt.Errorf("no status yet (is the agent installed and running?): %w", err)
	}
	fmt.Println(string(b))
	return nil
}

func cmdRecover(args []string) error {
	fs := flag.NewFlagSet("recover", flag.ExitOnError)
	code := fs.String("code", "", "recovery code printed at enrolment")
	minutes := fs.Int("minutes", 60, "how long to pause enforcement (max 240)")
	_ = fs.Parse(args)
	dir := store.Dir()
	cfg, err := store.LoadConfig(dir)
	if err != nil {
		return fmt.Errorf("cannot read config (run as Administrator): %w", err)
	}
	if !store.CheckRecovery(cfg, *code) {
		time.Sleep(2 * time.Second)
		return errors.New("wrong recovery code")
	}
	if *minutes < 1 || *minutes > 240 {
		return errors.New("--minutes must be 1..240")
	}
	until := time.Now().Add(time.Duration(*minutes) * time.Minute)
	if err := store.SetRecovery(dir, until); err != nil {
		return err
	}
	fmt.Printf("Enforcement paused until %s. To remove Together permanently: together-agent uninstall --purge\n", until.Format(time.RFC1123))
	return nil
}

func cmdUninstall(args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
	purge := fs.Bool("purge", false, "also delete config, logs and the recovery code")
	_ = fs.Parse(args)
	// Do not leave a live view running when the agent that would stop it is removed.
	if st, err := store.LoadState(store.Dir()); err == nil {
		pf := enforce.NewPlatform(nil)
		for _, sp := range st.LiveViewProcs {
			_ = pf.StopProcess(0, sp.PID, false)
		}
	}
	if err := install.Uninstall(store.Dir(), *purge); err != nil {
		return err
	}
	fmt.Println("Together agent removed.")
	return nil
}

func sameAccount(a, b string) bool {
	bare := func(u string) string {
		if i := strings.LastIndex(u, `\`); i >= 0 {
			u = u[i+1:]
		}
		return strings.ToLower(strings.TrimSpace(u))
	}
	return bare(a) == bare(b)
}

// cmdConfig changes the local settings that only someone at this PC (an administrator) may change.
func cmdConfig(args []string) error {
	fs := flag.NewFlagSet("config", flag.ExitOnError)
	allow := fs.String("allow-live-view", "", "on or off: whether the controller may start a live view on this PC")
	obsPath := fs.String("obs-path", "", "path to obs64.exe")
	chromePath := fs.String("chrome-path", "", "path to chrome.exe")
	vdo := fs.String("vdo-base", "", "VDO.Ninja address if you host your own (default https://vdo.ninja)")
	_ = fs.Parse(args)
	dir := store.Dir()
	cfg, err := store.LoadConfig(dir)
	if err != nil {
		return fmt.Errorf("not enrolled: %w", err)
	}
	switch strings.ToLower(*allow) {
	case "":
	case "on", "true", "yes":
		cfg.LiveViewAllowed = true
	case "off", "false", "no":
		cfg.LiveViewAllowed = false
	default:
		return errors.New("--allow-live-view must be on or off")
	}
	if *obsPath != "" {
		cfg.ObsPath = *obsPath
	}
	if *chromePath != "" {
		cfg.ChromePath = *chromePath
	}
	if *vdo != "" {
		cfg.VDOBase = *vdo
	}
	if err := store.SaveConfig(dir, cfg); err != nil {
		return err
	}
	fmt.Printf("Saved. Live view allowed: %v. Restart the 'Together Agent' task (or the PC) for it to take effect.\n", cfg.LiveViewAllowed)
	return nil
}

// cmdIndicator runs the on-screen badge; the agent starts it in the managed person's session.
func cmdIndicator(args []string) error {
	fs := flag.NewFlagSet("indicator", flag.ExitOnError)
	beat := fs.String("beat", "", "heartbeat file")
	text := fs.String("text", "LIVE VIEW", "badge text")
	_ = fs.Parse(args)
	return enforce.RunIndicator(*text, *beat)
}

// cmdLiveViewTest lets an administrator check the pieces without starting anything remote: it reports where OBS and
// Chrome were found, shows the badge for a few seconds, and prints the publisher address it would use.
func cmdLiveViewTest() error {
	cfg, _ := store.LoadConfig(store.Dir())
	obs, chrome := enforce.FindTools(cfg.ObsPath, cfg.ChromePath)
	show := func(n, p string) {
		if p == "" {
			p = "NOT FOUND (use `config --obs-path` / `--chrome-path`)"
		}
		fmt.Printf("%-8s %s\n", n, p)
	}
	show("OBS:", obs)
	show("Chrome:", chrome)
	fmt.Println("Live view allowed on this PC:", cfg.LiveViewAllowed)
	fmt.Println("Publisher address it would use: https://vdo.ninja/?push=EXAMPLE&password=EXAMPLE&videodevice=OBS&audiodevice=0&webcam&autostart&cleanoutput")
	beat := filepath.Join(os.TempDir(), "together-liveview-test.beat")
	end := time.Now().Add(12 * time.Second)
	go func() {
		for time.Now().Before(end) {
			_ = os.WriteFile(beat, []byte("x"), 0o644)
			time.Sleep(2 * time.Second)
		}
		_ = os.Remove(beat)
	}()
	fmt.Println("\nShowing the red badge in the bottom-right corner; it closes by itself in under a minute...")
	if err := enforce.RunIndicator("LIVE VIEW  -  Together (test)", beat); err != nil {
		return err
	}
	fmt.Println("Badge closed.")
	return nil
}

// cmdUpgrade installs this (newer) program over the installed one, keeping the enrollment, recovery code and cache.
func cmdUpgrade() error {
	dir := store.Dir()
	if _, err := store.LoadConfig(dir); err != nil {
		return fmt.Errorf("not enrolled, nothing to upgrade: %w", err)
	}
	if err := install.Install(dir); err != nil {
		return err
	}
	fmt.Println("Upgraded to", version, "and restarted. Enrollment and recovery code are unchanged.")
	return nil
}
