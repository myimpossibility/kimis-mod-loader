//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const canElevate = true
const canWatch = true

var (
	shell32       = syscall.NewLazyDLL("shell32.dll")
	user32        = syscall.NewLazyDLL("user32.dll")
	kernel32      = syscall.NewLazyDLL("kernel32.dll")
	shellExecuteW = shell32.NewProc("ShellExecuteW")
	messageBoxW   = user32.NewProc("MessageBoxW")
	createMutexW  = kernel32.NewProc("CreateMutexW")
	closeHandle   = kernel32.NewProc("CloseHandle")

	findWindowW         = user32.NewProc("FindWindowW")
	isIconic            = user32.NewProc("IsIconic")
	showWindow          = user32.NewProc("ShowWindow")
	setForegroundWindow = user32.NewProc("SetForegroundWindow")

	advapi32           = syscall.NewLazyDLL("advapi32.dll")
	regSetKeyValueW    = advapi32.NewProc("RegSetKeyValueW")
	regGetValueW       = advapi32.NewProc("RegGetValueW")
	regDeleteKeyValueW = advapi32.NewProc("RegDeleteKeyValueW")
)

var pinned []*uint16 // Windows reads these after Go has stopped looking at them
var pinning sync.Mutex

func u(s string) uintptr {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		p, _ = syscall.UTF16PtrFromString("")
	}
	pinning.Lock()
	pinned = append(pinned, p)
	pinning.Unlock()
	return uintptr(unsafe.Pointer(p))
}

func quiet(name string, args ...string) string {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	b, _ := c.Output()
	return string(b)
}

func sys32(n string) string { return filepath.Join(os.Getenv("SystemRoot"), "System32", n) }

func reg(key, val string) string {
	out := quiet(sys32("reg.exe"), "query", key, "/v", val)
	if m := regexp.MustCompile(`REG_\w+\s+(.+?)\s*[\r\n]`).FindStringSubmatch(out + "\n"); m != nil {
		return m[1]
	}
	return ""
}

func findGame() string {
	var libs []string
	steam := []string{reg(`HKCU\Software\Valve\Steam`, "SteamPath"), reg(`HKLM\SOFTWARE\WOW6432Node\Valve\Steam`, "InstallPath"), `C:\Program Files (x86)\Steam`, `C:\Program Files\Steam`}
	re := regexp.MustCompile(`"path"\s+"([^"]+)"`)
	for _, s := range steam {
		if s == "" {
			continue
		}
		s = filepath.FromSlash(s)
		libs = append(libs, s)
		if b, err := os.ReadFile(filepath.Join(s, "steamapps", "libraryfolders.vdf")); err == nil {
			for _, m := range re.FindAllStringSubmatch(string(b), -1) {
				libs = append(libs, strings.ReplaceAll(m[1], `\\`, `\`))
			}
		}
	}
	for d := 'C'; d <= 'H'; d++ {
		libs = append(libs, string(d)+`:\SteamLibrary`)
	}
	for _, l := range libs {
		if g := filepath.Join(l, "steamapps", "common", "Brawlhalla"); isGame(g) {
			return g
		}
	}
	for _, g := range []string{`C:\Program Files (x86)\Ubisoft\Ubisoft Game Launcher\games\Brawlhalla`, `C:\Program Files\Epic Games\Brawlhalla`} {
		if isGame(g) {
			return g
		}
	}
	return ""
}

func gameRunning() bool {
	return strings.Contains(strings.ToLower(quiet(sys32("tasklist.exe"), "/FI", "IMAGENAME eq Brawlhalla.exe", "/NH")), "brawlhalla.exe")
}

// elevate runs this same program as administrator for the copying alone. The
// window and everything that reads a mod stay unprivileged.
func elevate(data string, p plan) (outcome, error) {
	pf, rf := filepath.Join(data, "plan.json"), filepath.Join(data, "result.json")
	os.Remove(rf)
	b, _ := json.Marshal(p)
	if err := writeFile(pf, b); err != nil {
		return outcome{}, err
	}
	defer os.Remove(pf)
	defer os.Remove(rf)
	exe, err := os.Executable()
	if err != nil {
		return outcome{}, err
	}
	r, _, _ := shellExecuteW.Call(0, u("runas"), u(exe), u(`--commit "`+data+`"`), 0, 0)
	if r <= 32 {
		return outcome{}, errors.New("Windows needs your permission to change files in the Brawlhalla folder. Nothing was changed")
	}
	for end := time.Now().Add(3 * time.Minute); time.Now().Before(end); time.Sleep(150 * time.Millisecond) {
		if b, err := os.ReadFile(rf); err == nil {
			var o outcome
			if json.Unmarshal(b, &o) == nil {
				return o, nil
			}
		}
	}
	return outcome{}, errors.New("installing took too long. Apply again to finish it")
}

func dataDir() string {
	d := os.Getenv("LOCALAPPDATA")
	if d == "" {
		d, _ = os.UserConfigDir()
	}
	return filepath.Join(d, "Kimis Mod Loader")
}

func shareDir() string {
	d := reg(`HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\Shell Folders`, "Personal")
	if d == "" {
		h, _ := os.UserHomeDir()
		d = filepath.Join(h, "Documents")
	}
	return filepath.Join(d, "Kimis Mod Loader")
}

func openWindow(url string) error {
	pf, pf86, lad := os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")
	for _, x := range []string{
		filepath.Join(pf86, `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(pf, `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(pf, `Google\Chrome\Application\chrome.exe`),
		filepath.Join(pf86, `Google\Chrome\Application\chrome.exe`),
		filepath.Join(lad, `Google\Chrome\Application\chrome.exe`),
	} {
		if _, err := os.Stat(x); err == nil {
			// a profile of its own keeps the window its own size and out of the person's tabs
			return exec.Command(x, "--app="+url, "--window-size=1280,820", "--no-first-run", "--no-default-browser-check",
				"--user-data-dir="+filepath.Join(dataDir(), "window")).Start()
		}
	}
	return openPath(url)
}

func openPath(p string) error {
	if r, _, _ := shellExecuteW.Call(0, u("open"), u(p), 0, 0, 1); r <= 32 {
		return errors.New("Windows could not open that")
	}
	return nil
}

func fatal(msg string) {
	messageBoxW.Call(0, u(msg), u("Kimi's Mod Loader"), 0x10)
	os.Exit(1)
}

// claim takes a name only one program at a time can hold. release lets it go.
func claim(name string) (bool, func()) {
	h, _, err := createMutexW.Call(0, 0, u(name))
	free := func() { closeHandle.Call(h) }
	if err == syscall.Errno(183) {
		free() // a handle of our own would keep the name taken
		return false, func() {}
	}
	return true, free
}

// raise brings the open window to the front.
func raise() {
	h, _, _ := findWindowW.Call(0, u("Kimi's Mod Loader"))
	if h == 0 {
		return
	}
	if r, _, _ := isIconic.Call(h); r != 0 {
		showWindow.Call(h, 9)
	}
	setForegroundWindow.Call(h)
}

const (
	hkcu      = uintptr(0x80000001)
	linkKey   = `Software\Classes\` + scheme
	runKey    = `Software\Microsoft\Windows\CurrentVersion\Run`
	runName   = "Kimis Mod Loader"
	regString = 1
)

func setReg(key, name, val string) error {
	b, err := syscall.UTF16FromString(val)
	if err != nil {
		return err
	}
	if r, _, _ := regSetKeyValueW.Call(hkcu, u(key), u(name), regString, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)*2)); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func getReg(key, name string) string {
	b := make([]uint16, 1024)
	n := uint32(len(b) * 2)
	if r, _, _ := regGetValueW.Call(hkcu, u(key), u(name), 2, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n))); r != 0 {
		return ""
	}
	return syscall.UTF16ToString(b)
}

// registerLinks tells Windows that this program opens kimismods: addresses,
// for this user only.
func registerLinks(exe string) {
	cmd := `"` + exe + `" "%1"`
	if getReg(linkKey+`\shell\open\command`, "") == cmd {
		return
	}
	setReg(linkKey, "", "URL:Kimi's Mod Loader")
	setReg(linkKey, "URL Protocol", "")
	setReg(linkKey+`\DefaultIcon`, "", `"`+exe+`",0`)
	setReg(linkKey+`\shell\open\command`, "", cmd)
}

func watching() bool { return getReg(runKey, runName) != "" }

// setWatch starts the background copy with Windows, or stops it. A running one
// sees that it is no longer wanted and closes by itself.
func setWatch(exe string, on bool) error {
	if !on {
		if r, _, _ := regDeleteKeyValueW.Call(hkcu, u(runKey), u(runName)); r != 0 && r != 2 {
			return errors.New("Windows would not change that")
		}
		return nil
	}
	if setReg(runKey, runName, `"`+exe+`" --watch`) != nil {
		return errors.New("Windows would not change that")
	}
	return exec.Command(exe, "--watch").Start() // ends at once if one is there already
}

func askUser(msg string) bool {
	r, _, _ := messageBoxW.Call(0, u(msg), u("Kimi's Mod Loader"), 0x4|0x20|0x10000|0x40000)
	return r == 6
}
func tellUser(msg string) {
	messageBoxW.Call(0, u(msg), u("Kimi's Mod Loader"), 0x40|0x10000|0x40000)
}
