//go:build windows

// Package install registers the agent as a visible, documented SYSTEM scheduled task.
package install

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
)

const TaskName = "Together Agent"

func ProgramDir() string {
	pf := os.Getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	return filepath.Join(pf, "Together")
}

func run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	_ = os.Remove(dst)
	return os.Rename(tmp, dst)
}

// SIDs avoid locale problems: SYSTEM, Administrators, Users.
const (
	sidSystem = "*S-1-5-18"
	sidAdmins = "*S-1-5-32-544"
	sidUsers  = "*S-1-5-32-545"
)

// lockdown makes path accessible only to SYSTEM and Administrators (plus read/execute for Users when usersRead).
// Two steps on purpose: (1) set the folder's own ACL with inheritable entries, (2) reset everything inside it to
// inherit from the folder. Applying "(OI)(CI)" entries with /T to files directly leaves them with an EMPTY ACL
// (inherit-only entries never take effect on files), which nobody, including SYSTEM, can open.
func lockdown(path string, usersRead bool) error {
	args := []string{path, "/inheritance:r", "/grant:r", sidSystem + ":(OI)(CI)F", sidAdmins + ":(OI)(CI)F"}
	if usersRead {
		args = append(args, sidUsers+":(OI)(CI)RX")
	}
	if out, err := run("icacls", args...); err != nil {
		return fmt.Errorf("icacls %s: %v: %s", path, err, out)
	}
	// Best effort: the folder may be empty, in which case there is nothing to reset.
	_, _ = run("icacls", filepath.Join(path, "*"), "/reset", "/T", "/C")
	return nil
}

// verifyAccess fails loudly if SYSTEM cannot actually use the installed program (the way an empty ACL once did).
func verifyAccess(exe string) error {
	out, err := run("icacls", exe)
	if err != nil || !strings.Contains(out, "(F)") {
		return fmt.Errorf("permissions on %s look wrong (no full-control entry); icacls said: %s", exe, out)
	}
	return nil
}

func taskXML(exe string) []byte {
	x := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.4" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Together parental-control agent. Enforces the policy set by the administrator (screen lock, allowed browsers). Visible by design; see status.json in C:\ProgramData\Together.</Description>
  </RegistrationInfo>
  <Triggers><BootTrigger><Enabled>true</Enabled></BootTrigger></Triggers>
  <Principals><Principal id="Author"><UserId>S-1-5-18</UserId><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>6</Priority>
    <RestartOnFailure><Interval>PT1M</Interval><Count>999</Count></RestartOnFailure>
  </Settings>
  <Actions Context="Author"><Exec><Command>` + exe + `</Command><Arguments>run</Arguments></Exec></Actions>
</Task>`
	u := utf16.Encode([]rune(x))
	b := []byte{0xFF, 0xFE}
	for _, c := range u {
		b = append(b, byte(c), byte(c>>8))
	}
	return b
}

// Install copies the executable into Program Files, locks down folders and (re)starts the task.
func Install(dataDir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	pd := ProgramDir()
	dst := filepath.Join(pd, "together-agent.exe")
	_, _ = run("schtasks", "/End", "/TN", TaskName)
	time.Sleep(time.Second)
	if err := os.MkdirAll(pd, 0o755); err != nil {
		return err
	}
	if !strings.EqualFold(self, dst) {
		if err := copyFile(self, dst); err != nil {
			return fmt.Errorf("copy agent: %w", err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "private"), 0o755); err != nil {
		return err
	}
	if err := lockdown(pd, true); err != nil {
		return err
	}
	if err := lockdown(dataDir, true); err != nil {
		return err
	}
	if err := lockdown(filepath.Join(dataDir, "private"), false); err != nil {
		return err
	}
	if err := verifyAccess(dst); err != nil {
		return err
	}
	xmlPath := filepath.Join(os.TempDir(), "together-task.xml")
	if err := os.WriteFile(xmlPath, taskXML(dst), 0o600); err != nil {
		return err
	}
	defer os.Remove(xmlPath)
	if out, err := run("schtasks", "/Create", "/TN", TaskName, "/XML", xmlPath, "/F"); err != nil {
		return fmt.Errorf("schtasks create: %v: %s", err, out)
	}
	if out, err := run("schtasks", "/Run", "/TN", TaskName); err != nil {
		return fmt.Errorf("schtasks run: %v: %s", err, out)
	}
	return nil
}

// Uninstall removes the task and program files; with purge it also removes config and logs.
func Uninstall(dataDir string, purge bool) error {
	_, _ = run("schtasks", "/End", "/TN", TaskName)
	if out, err := run("schtasks", "/Delete", "/TN", TaskName, "/F"); err != nil && !strings.Contains(out, "cannot find") {
		return fmt.Errorf("schtasks delete: %v: %s", err, out)
	}
	time.Sleep(time.Second)
	self, _ := os.Executable()
	if !strings.HasPrefix(strings.ToLower(self), strings.ToLower(ProgramDir())) {
		_ = os.RemoveAll(ProgramDir())
	}
	if purge {
		_ = os.RemoveAll(dataDir)
	}
	return nil
}
