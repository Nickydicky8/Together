//go:build windows

package enforce

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"together/agent/internal/model"
)

var (
	advapi32                = syscall.NewLazyDLL("advapi32.dll")
	userenv                 = syscall.NewLazyDLL("userenv.dll")
	pWTSQueryUserToken      = wtsapi32.NewProc("WTSQueryUserToken")
	pCreateProcessAsUserW   = advapi32.NewProc("CreateProcessAsUserW")
	pOpenProcessToken       = advapi32.NewProc("OpenProcessToken")
	pLookupPrivilegeValueW  = advapi32.NewProc("LookupPrivilegeValueW")
	pAdjustTokenPrivileges  = advapi32.NewProc("AdjustTokenPrivileges")
	pCreateEnvironmentBlock = userenv.NewProc("CreateEnvironmentBlock")
	pDestroyEnvironmentBlk  = userenv.NewProc("DestroyEnvironmentBlock")
)

const (
	createUnicodeEnv = 0x00000400
	createNoWindow   = 0x08000000
	startfShowWindow = 0x00000001
	swShowMinNoActiv = 7
	swShowNoActivate = 4
	tokenAdjustPriv  = 0x0020
	tokenQuery       = 0x0008
	sePrivEnabled    = 0x00000002
)

// enablePrivilege turns on a privilege the SYSTEM account already holds but may have switched off.
func enablePrivilege(name string) error {
	var tok syscall.Handle
	cur, _ := syscall.GetCurrentProcess()
	if r, _, e := pOpenProcessToken.Call(uintptr(cur), tokenAdjustPriv|tokenQuery, uintptr(unsafe.Pointer(&tok))); r == 0 {
		return fmt.Errorf("OpenProcessToken: %v", e)
	}
	defer syscall.CloseHandle(tok)
	n, _ := syscall.UTF16PtrFromString(name)
	var luid [8]byte
	if r, _, e := pLookupPrivilegeValueW.Call(0, uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(&luid[0]))); r == 0 {
		return fmt.Errorf("LookupPrivilegeValue(%s): %v", name, e)
	}
	// TOKEN_PRIVILEGES with one entry: count(4) + LUID(8) + attributes(4)
	var tp [16]byte
	tp[0] = 1
	copy(tp[4:12], luid[:])
	tp[12] = sePrivEnabled
	if r, _, e := pAdjustTokenPrivileges.Call(uintptr(tok), 0, uintptr(unsafe.Pointer(&tp[0])), 0, 0, 0); r == 0 {
		return fmt.Errorf("AdjustTokenPrivileges(%s): %v", name, e)
	}
	return nil
}

type userCtx struct {
	tok syscall.Handle
	env uintptr
}

func (u *userCtx) close() {
	if u.env != 0 {
		pDestroyEnvironmentBlk.Call(u.env)
	}
	if u.tok != 0 {
		syscall.CloseHandle(u.tok)
	}
}

// openUser gets a token and environment for the person signed in on a session, so programs can be started as them.
func openUser(sessionID int) (*userCtx, error) {
	_ = enablePrivilege("SeAssignPrimaryTokenPrivilege")
	_ = enablePrivilege("SeIncreaseQuotaPrivilege")
	var tok syscall.Handle
	if r, _, e := pWTSQueryUserToken.Call(uintptr(sessionID), uintptr(unsafe.Pointer(&tok))); r == 0 {
		return nil, fmt.Errorf("WTSQueryUserToken(session %d): %v", sessionID, e)
	}
	u := &userCtx{tok: tok}
	if r, _, e := pCreateEnvironmentBlock.Call(uintptr(unsafe.Pointer(&u.env)), uintptr(tok), 0); r == 0 {
		u.close()
		return nil, fmt.Errorf("CreateEnvironmentBlock: %v", e)
	}
	return u, nil
}

// launch starts a program in the signed-in person's session on their desktop.
// show: 0 = default, otherwise a SW_ value (e.g. minimised without stealing focus).
func (u *userCtx) launch(exe string, args []string, dir string, flags uint32, show uint16) (int, error) {
	cmd := syscall.EscapeArg(exe)
	for _, a := range args {
		cmd += " " + syscall.EscapeArg(a)
	}
	cmdPtr, err := syscall.UTF16PtrFromString(cmd)
	if err != nil {
		return 0, err
	}
	var dirPtr *uint16
	if dir != "" {
		if dirPtr, err = syscall.UTF16PtrFromString(dir); err != nil {
			return 0, err
		}
	}
	desktop, _ := syscall.UTF16PtrFromString(`winsta0\default`)
	si := syscall.StartupInfo{Desktop: desktop}
	si.Cb = uint32(unsafe.Sizeof(si))
	if show != 0 {
		si.Flags = startfShowWindow
		si.ShowWindow = show
	}
	var pi syscall.ProcessInformation
	r, _, e := pCreateProcessAsUserW.Call(uintptr(u.tok), 0, uintptr(unsafe.Pointer(cmdPtr)), 0, 0, 0,
		uintptr(createUnicodeEnv|flags), u.env, uintptr(unsafe.Pointer(dirPtr)),
		uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi)))
	if r == 0 {
		return 0, fmt.Errorf("CreateProcessAsUser(%s): %v", filepath.Base(exe), e)
	}
	syscall.CloseHandle(pi.Thread)
	syscall.CloseHandle(pi.Process)
	return int(pi.ProcessId), nil
}

func firstExisting(paths ...string) string {
	for _, p := range paths {
		if p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	return ""
}

func findOBS(configured string) string {
	pf, pf86 := os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")
	return firstExisting(configured,
		filepath.Join(pf, `obs-studio\bin\64bit\obs64.exe`),
		filepath.Join(pf86, `obs-studio\bin\64bit\obs64.exe`))
}

func findChrome(configured string) string {
	pf, pf86 := os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")
	return firstExisting(configured,
		filepath.Join(pf, `Google\Chrome\Application\chrome.exe`),
		filepath.Join(pf86, `Google\Chrome\Application\chrome.exe`))
}

// FindTools reports where OBS and Chrome are (empty = not found).
func FindTools(obsCfg, chromeCfg string) (string, string) {
	return findOBS(obsCfg), findChrome(chromeCfg)
}

func (w *Windows) processRunning(exe string) bool {
	procs, err := w.Processes()
	if err != nil {
		return false
	}
	for _, p := range procs {
		if p.Exe == exe {
			return true
		}
	}
	return false
}

// LiveViewStart starts, in this order: the on-screen badge (if it cannot start, nothing else does), OBS with its
// Virtual Camera (only if OBS is not already running), then a minimised Chrome window publishing it.
func (w *Windows) LiveViewStart(sessionID int, spec model.LiveViewSpec) ([]model.StartedProc, string, error) {
	chrome := findChrome(spec.ChromePath)
	if chrome == "" {
		return nil, "", errors.New("Chrome not found (set --chrome-path when enrolling)")
	}
	obs := findOBS(spec.ObsPath)
	if obs == "" {
		return nil, "", errors.New("OBS Studio not found (set --obs-path when enrolling)")
	}
	u, err := openUser(sessionID)
	if err != nil {
		return nil, "", err
	}
	defer u.close()

	var started []model.StartedProc
	pid, err := u.launch(spec.SelfExe, []string{"indicator", "--beat", spec.BeatPath, "--text", spec.Label}, "", createNoWindow, 0)
	if err != nil {
		return started, "", fmt.Errorf("on-screen badge: %w", err)
	}
	started = append(started, model.StartedProc{Role: "indicator", PID: pid})

	note := ""
	if w.processRunning("obs64.exe") {
		note = "OBS was already running: make sure its Virtual Camera is started"
	} else {
		pid, err = u.launch(obs, []string{"--startvirtualcam", "--minimize-to-tray", "--disable-shutdown-check"}, filepath.Dir(obs), 0, swShowMinNoActiv)
		if err != nil {
			return started, "", err
		}
		started = append(started, model.StartedProc{Role: "obs", PID: pid})
		time.Sleep(6 * time.Second) // let the virtual camera come up before the page looks for it
	}

	profile := `C:\Users\Public\TogetherLiveView`
	pid, err = u.launch(chrome, []string{
		"--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check",
		"--use-fake-ui-for-media-stream", "--autoplay-policy=no-user-gesture-required",
		"--disable-background-timer-throttling", "--disable-renderer-backgrounding", "--disable-backgrounding-occluded-windows",
		"--window-size=480,300", "--app=" + spec.PushURL,
	}, "", 0, swShowMinNoActiv)
	if err != nil {
		return started, note, err
	}
	started = append(started, model.StartedProc{Role: "chrome", PID: pid})
	return started, note, nil
}

// StopProcess ends a program started for a live view. graceful asks it to close first (as the person would), run
// as them so the request reaches their desktop; after a few seconds anything left is ended.
func (w *Windows) StopProcess(sessionID, pid int, graceful bool) error {
	if graceful {
		if u, err := openUser(sessionID); err == nil {
			_, _ = u.launch(filepath.Join(os.Getenv("SystemRoot"), `System32\taskkill.exe`), []string{"/PID", fmt.Sprint(pid)}, "", createNoWindow, 0)
			u.close()
			for i := 0; i < 16; i++ {
				time.Sleep(500 * time.Millisecond)
				if !w.pidRunning(pid) {
					return nil
				}
			}
		}
	}
	out, err := exec.Command("taskkill", "/PID", fmt.Sprint(pid), "/T", "/F").CombinedOutput()
	if err != nil && !strings.Contains(strings.ToLower(string(out)), "not found") {
		return fmt.Errorf("taskkill %d: %v: %s", pid, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (w *Windows) pidRunning(pid int) bool {
	procs, err := w.Processes()
	if err != nil {
		return false
	}
	for _, p := range procs {
		if p.PID == pid {
			return true
		}
	}
	return false
}
