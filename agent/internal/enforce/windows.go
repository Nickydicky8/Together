//go:build windows

package enforce

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"

	"together/agent/internal/model"
)

var (
	wtsapi32                    = syscall.NewLazyDLL("wtsapi32.dll")
	kernel32                    = syscall.NewLazyDLL("kernel32.dll")
	pWTSEnumerateSessions       = wtsapi32.NewProc("WTSEnumerateSessionsW")
	pWTSQuerySessionInformation = wtsapi32.NewProc("WTSQuerySessionInformationW")
	pWTSFreeMemory              = wtsapi32.NewProc("WTSFreeMemory")
	pWTSDisconnectSession       = wtsapi32.NewProc("WTSDisconnectSession")
	pWTSSendMessage             = wtsapi32.NewProc("WTSSendMessageW")
	pProcessIdToSessionId       = kernel32.NewProc("ProcessIdToSessionId")
)

const (
	wtsActive   = 0
	wtsUserName = 5
	mbOKInfoTop = 0x0 | 0x40 | 0x40000 // MB_OK | MB_ICONINFORMATION | MB_TOPMOST
)

// WTS_SESSION_INFOW; Go's struct layout matches the C layout on amd64/arm64.
type wtsSessionInfo struct {
	SessionID      uint32
	WinStationName *uint16
	State          uint32
}

// Windows enforces policy using supported session/process APIs only (no hooks, no drivers).
// Locking = disconnecting the user's session to the sign-in screen: programs keep running and
// nothing is closed or discarded; the user signs back in with their password (a held lock repeats).
type Windows struct{}

func NewPlatform(_ []string) *Windows { return &Windows{} }

func ptrFrom(p uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&p)) }

func sessionUser(id uint32) string {
	var buf uintptr
	var n uint32
	r, _, _ := pWTSQuerySessionInformation.Call(0, uintptr(id), wtsUserName, uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&n)))
	if r == 0 || buf == 0 {
		return ""
	}
	defer pWTSFreeMemory.Call(buf)
	if n < 2 {
		return ""
	}
	return syscall.UTF16ToString(unsafe.Slice((*uint16)(ptrFrom(buf)), n/2))
}

func bareName(u string) string {
	if i := strings.LastIndex(u, `\`); i >= 0 {
		u = u[i+1:]
	}
	return strings.ToLower(strings.TrimSpace(u))
}

func (w *Windows) ManagedSessions(users []string) ([]model.Session, error) {
	want := map[string]bool{}
	for _, u := range users {
		want[bareName(u)] = true
	}
	var base uintptr
	var count uint32
	r, _, e := pWTSEnumerateSessions.Call(0, 0, 1, uintptr(unsafe.Pointer(&base)), uintptr(unsafe.Pointer(&count)))
	if r == 0 {
		return nil, fmt.Errorf("WTSEnumerateSessions: %v", e)
	}
	defer pWTSFreeMemory.Call(base)
	infos := unsafe.Slice((*wtsSessionInfo)(ptrFrom(base)), count)
	var out []model.Session
	for _, in := range infos {
		name := sessionUser(in.SessionID)
		if name == "" || !want[bareName(name)] {
			continue
		}
		out = append(out, model.Session{ID: int(in.SessionID), User: name, Active: in.State == wtsActive})
	}
	return out, nil
}

func (w *Windows) LockSession(id int) error {
	r, _, e := pWTSDisconnectSession.Call(0, uintptr(id), 0)
	if r == 0 {
		return fmt.Errorf("WTSDisconnectSession(%d): %v", id, e)
	}
	return nil
}

func (w *Windows) Notify(id int, title, msg string) error {
	t, _ := syscall.UTF16FromString(title)
	m, _ := syscall.UTF16FromString(msg)
	var resp uint32
	r, _, e := pWTSSendMessage.Call(0, uintptr(id),
		uintptr(unsafe.Pointer(&t[0])), uintptr((len(t)-1)*2),
		uintptr(unsafe.Pointer(&m[0])), uintptr((len(m)-1)*2),
		mbOKInfoTop, 0, uintptr(unsafe.Pointer(&resp)), 0 /* do not wait */)
	if r == 0 {
		return fmt.Errorf("WTSSendMessage: %v", e)
	}
	return nil
}

func (w *Windows) Processes() ([]model.Proc, error) {
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(snap)
	var pe syscall.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := syscall.Process32First(snap, &pe); err != nil {
		return nil, err
	}
	var out []model.Proc
	for {
		var sid uint32
		if r, _, _ := pProcessIdToSessionId.Call(uintptr(pe.ProcessID), uintptr(unsafe.Pointer(&sid))); r != 0 {
			out = append(out, model.Proc{PID: int(pe.ProcessID), Exe: strings.ToLower(syscall.UTF16ToString(pe.ExeFile[:])), Session: int(sid)})
		}
		if err := syscall.Process32Next(snap, &pe); err != nil {
			break
		}
	}
	return out, nil
}

func (w *Windows) Kill(pid int) error {
	h, err := syscall.OpenProcess(syscall.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	return syscall.TerminateProcess(h, 1)
}

// adminGroupName finds the localised name of the built-in Administrators group from its well-known SID.
func adminGroupName() (string, error) {
	out, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"(Get-LocalGroup -SID S-1-5-32-544).Name").Output()
	if err != nil {
		return "", fmt.Errorf("cannot look up the Administrators group: %w", err)
	}
	name := strings.TrimSpace(string(out))
	if name == "" {
		return "", fmt.Errorf("empty Administrators group name")
	}
	return name, nil
}

// SetAdmin adds or removes a local account from the Administrators group (idempotent).
// net.exe error 1378 = already a member, 1377 = not a member; both mean the goal is already met.
func (w *Windows) SetAdmin(user string, on bool) error {
	if !ValidUserName(user) {
		return fmt.Errorf("refusing unusual user name %q", user)
	}
	group, err := adminGroupName()
	if err != nil {
		return err
	}
	flag := "/delete"
	if on {
		flag = "/add"
	}
	out, err := exec.Command("net.exe", "localgroup", group, user, flag).CombinedOutput()
	if err != nil {
		text := string(out)
		if (on && strings.Contains(text, "1378")) || (!on && strings.Contains(text, "1377")) {
			return nil
		}
		return fmt.Errorf("net localgroup %s: %v: %s", flag, err, strings.TrimSpace(text))
	}
	return nil
}
