// winmask: SUPER never opens the Start menu, like on Hyprland (CTRL+Esc still
// does).
//
// GlazeWM swallows the keydown of a bound key, so Windows only sees
// "Win down, Win up" and opens Start. Like AutoHotkey, we inject the unused
// vkE8 "mask" key right before Win is released, which Windows reads as a
// combo. Must be started AFTER GlazeWM so this hook runs first in the
// low-level hook chain (GlazeWM startup_commands does it).
//
// It also gives MW4W popups (launcher, power menu, ...) keyboard focus: Zebar
// opens them from a background process, which Windows' foreground lock keeps
// from activating its own window.
//
// SUPER+left/right drag moves/resizes windows, see drag.go. Windows can't be
// minimized and ALT+Tab is off. Workspace keybinds slide, see slide.go.
// Multiple monitors, fullscreen windows and focus follows mouse: screens.go.
//
// --hide-taskbar hides the Windows taskbar completely (not just auto-hide) and
// keeps it hidden when Explorer shows it again. --exit stops the running
// instance and shows the taskbar.
package main

import (
	"debug/pe"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	whKeyboardLL   = 13
	wmKeyDown      = 0x0100
	wmKeyUp        = 0x0101
	wmSysKeyDown   = 0x0104
	wmSysKeyUp     = 0x0105
	vkLWin         = 0x5B
	vkRWin         = 0x5C
	vkMask         = 0xE8
	vkTab          = 0x09
	vkRCtrl        = 0xA3
	llkhfAltDown   = 0x20
	inputKeyboard  = 1
	keyeventfKeyUp = 0x2
)

type kbdllhookstruct struct {
	vkCode, scanCode, flags, time uint32
	extra                         uintptr
}

// INPUT for keyboard, padded to the size of the union on amd64 (40 bytes).
type input struct {
	typ    uint32
	_      uint32
	vk, sc uint16
	flags  uint32
	time   uint32
	_      uint32
	extra  uintptr
	_      [8]byte
}

var (
	user32       = syscall.NewLazyDLL("user32.dll")
	setHook      = user32.NewProc("SetWindowsHookExW")
	callNext     = user32.NewProc("CallNextHookEx")
	getMessage   = user32.NewProc("GetMessageW")
	dispatch     = user32.NewProc("DispatchMessageW")
	sendInput    = user32.NewProc("SendInput")
	cursorPos    = user32.NewProc("GetCursorPos")
	monitorAt    = user32.NewProc("MonitorFromPoint")
	winEventHook = user32.NewProc("SetWinEventHook")
	getText      = user32.NewProc("InternalGetWindowText") // never sends messages, so a hung app can't stall us
	getFg        = user32.NewProc("GetForegroundWindow")
	threadOf     = user32.NewProc("GetWindowThreadProcessId")
	attachInput  = user32.NewProc("AttachThreadInput")
	setFg        = user32.NewProc("SetForegroundWindow")
	toTop        = user32.NewProc("BringWindowToTop")
	getClass     = user32.NewProc("GetClassNameW")
	showWindow   = user32.NewProc("ShowWindow")
	findWindowEx = user32.NewProc("FindWindowExW")
	shellWindow  = user32.NewProc("GetShellWindow")
	showAsync    = user32.NewProc("ShowWindowAsync")
	dpiAware     = user32.NewProc("SetProcessDpiAwarenessContext")
	dpiOfWindow  = user32.NewProc("GetDpiForWindow")
	dpiOfMonitor = syscall.NewLazyDLL("shcore.dll").NewProc("GetDpiForMonitor")
	getLong      = user32.NewProc("GetWindowLongPtrW")
	setLong      = user32.NewProc("SetWindowLongPtrW")
	redrawWake   = make(chan uintptr, 8) // new app windows
	curThread    = syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentThreadId")
	winDown      bool
	winNative    bool      // a "native" SUPER combo went to Windows while SUPER was held
	blocked      [256]bool // keydowns blockedKey ate: their keyups go too
	hideTaskbar  bool
)

func className(h uintptr) string {
	var b [64]uint16
	n, _, _ := getClass.Call(h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return syscall.UTF16ToString(b[:n])
}

func isTaskbar(h uintptr) bool {
	c := className(h)
	return c == "Shell_TrayWnd" || c == "Shell_SecondaryTrayWnd"
}

// setTaskbars shows (SW_SHOWNA) or hides (SW_HIDE) the taskbar on every monitor.
func setTaskbars(show bool) {
	cmd := uintptr(0)
	if show {
		cmd = 8
	}
	// only Explorer's: Zebar's systray registers a hidden "Shell_TrayWnd" too, shown it's a blank window
	var shell, pid uint32
	sw, _, _ := shellWindow.Call()
	threadOf.Call(sw, uintptr(unsafe.Pointer(&shell)))
	// collect first: showing a taskbar changes the z-order, and with two secondary
	// taskbars (3 monitors) FindWindowEx kept handing back the same ones forever
	seen := map[uintptr]bool{}
	for _, c := range []string{"Shell_TrayWnd", "Shell_SecondaryTrayWnd"} {
		cls, _ := syscall.UTF16PtrFromString(c)
		for h := uintptr(0); ; {
			h, _, _ = findWindowEx.Call(0, h, uintptr(unsafe.Pointer(cls)), 0)
			if h == 0 || seen[h] {
				break
			}
			seen[h] = true
		}
	}
	for h := range seen {
		if threadOf.Call(h, uintptr(unsafe.Pointer(&pid))); pid == shell {
			showWindow.Call(h, cmd)
		}
	}
}

func mask() {
	in := [2]input{
		{typ: inputKeyboard, vk: vkMask},
		{typ: inputKeyboard, vk: vkMask, flags: keyeventfKeyUp},
	}
	sendInput.Call(2, uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
}

// superDown re-checks winDown against the real key state: a SUPER keyup on the
// secure desktop (Win+L lock screen, UAC, Ctrl+Alt+Del) never reaches the hook,
// and a stuck winDown turns every click into a SUPER drag and eats typing.
func superDown() bool {
	held := func(k uintptr) bool { r, _, _ := keyState.Call(k); return r&0x8000 != 0 }
	if winDown && !held(vkLWin) && !held(vkRWin) {
		winDown, winNative = false, false
	}
	return winDown
}

func hook(code int, wparam uintptr, lparam uintptr) uintptr {
	if code == 0 {
		k := (*kbdllhookstruct)(unsafe.Pointer(lparam))
		isWin := k.vkCode == vkLWin || k.vkCode == vkRWin
		down := wparam == wmKeyDown || wparam == wmSysKeyDown
		up := wparam == wmKeyUp || wparam == wmSysKeyUp
		if !isWin {
			superDown()
		}
		if !isWin && down && winDown && nativeKey(k.vkCode) {
			winNative = true
		}
		switch {
		case isWin && down:
			winDown = true
		case isWin && up:
			// Windows saw a native combo, so Start stays shut; the mask key would
			// close the flyout it opened (Win+V clipboard, Win+. emoji)
			if !winNative {
				mask()
			}
			winDown, winNative = false, false
		case k.vkCode == vkRCtrl && winDown:
			// SUPER+Right CTRL: eat the CTRL and skip the mask, so Windows sees a lone Win tap and opens Start
			winNative = true
			return 1
		case k.vkCode == vkTab && down && k.flags&llkhfAltDown != 0 && !winDown:
			return 1 // ALT+Tab does nothing, like on Hyprland
		case !isWin && (down || up) && workspaceKey(k.vkCode, down):
			return 1 // slide.go switches the workspace
		case !isWin && down && blockedKey(k.vkCode):
			blocked[k.vkCode&0xFF] = true
			return 1
		case !isWin && up && blocked[k.vkCode&0xFF]:
			blocked[k.vkCode&0xFF] = false
			return 1 // its keydown was blocked
		}
	}
	r, _, _ := callNext.Call(0, uintptr(code), wparam, lparam)
	return r
}

// Hook callbacks and the message loop must stay on one OS thread.
func init() { runtime.LockOSThread() }

func title(h uintptr) string {
	var b [128]uint16
	n, _, _ := getText.Call(h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return syscall.UTF16ToString(b[:n])
}

// appWindow: a top-level window with a title bar, the kind GlazeWM tiles.
func appWindow(h uintptr) bool {
	root, _, _ := ancestor.Call(h, 2)                              // GA_ROOT
	style, _, _ := getLong.Call(h, ^uintptr(15))                   // GWL_STYLE (-16)
	ex, _, _ := getLong.Call(h, ^uintptr(19))                      // GWL_EXSTYLE (-20)
	return root == h && style&0xC00000 == 0xC00000 && ex&0x80 == 0 // WS_CAPTION, not WS_EX_TOOLWINDOW
}

// redrawer re-applies GlazeWM's layout shortly after a new window appears:
// apps like Zen/Firefox size their new (popup) window themselves after
// GlazeWM tiled it, and GlazeWM keeps that wrong size until the window is
// touched. Hyprland never lets a client resize its tile. Only when the new
// window is off its tile: a redraw moves every window, a fullscreen game too.
// ponytail: fixed 0.3s + 1s retries, an app resizing later still slips through.
func redrawer() {
	for h := range redrawWake {
		hs := []uintptr{h}
		for _, d := range []time.Duration{300, 700} {
			time.Sleep(d * time.Millisecond)
			for len(redrawWake) > 0 { // windows that came meanwhile wait along
				hs = append(hs, <-redrawWake)
			}
			if dragging.Load() {
				continue // a redraw would snap the dragged window back
			}
			if g, err := dialGlaze(); err == nil {
				if offTile(g, hs) {
					g.ask("command wm-redraw")
				}
				g.c.Close()
			}
		}
	}
}

// offTile: one of the tiling windows hs isn't where GlazeWM tiled it.
func offTile(g *glaze, hs []uintptr) bool {
	var res struct {
		Data struct {
			Windows []struct {
				Handle              uintptr
				X, Y, Width, Height int32
				State               struct{ Type string }
			}
		}
	}
	if b, err := g.query("query windows"); err != nil || json.Unmarshal(b, &res) != nil {
		return false
	}
	for _, w := range res.Data.Windows {
		if w.State.Type != "tiling" || !slices.Contains(hs, w.Handle) {
			continue
		}
		var r rect // the visible frame: GlazeWM sizes the window so it fills the tile
		if hr, _, _ := dwmAttr.Call(w.Handle, dwmBounds, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); hr != 0 ||
			abs(r.l-w.X) > 4 || abs(r.t-w.Y) > 4 || abs(r.r-w.X-w.Width) > 4 || abs(r.b-w.Y-w.Height) > 4 {
			return true
		}
	}
	return false
}

// onShow focuses Zebar "mw4w" popups (every widget but the bar, dock and island) when they appear.
func onShow(_, _, hwnd, idObject, _, _, _ uintptr) uintptr {
	if idObject != 0 {
		return 0
	}
	if appWindow(hwnd) && !strings.HasPrefix(title(hwnd), "Zebar") {
		select {
		case redrawWake <- hwnd:
		default:
		}
	}
	if hideTaskbar && isTaskbar(hwnd) {
		showWindow.Call(hwnd, 0)
		return 0
	}
	t := title(hwnd)
	if t == "Zebar - mw4w / island" {
		noActivate(hwnd)
		return 0
	}
	if !strings.HasPrefix(t, "Zebar - mw4w / ") || t == "Zebar - mw4w / bar" || t == "Zebar - mw4w / dock" {
		return 0
	}
	placePopup(hwnd)
	focusWindow(hwnd)
	return 0
}

// noActivate: the media island opens on hover, it must never take the focus from the app under it.
func noActivate(h uintptr) {
	const gwlExStyle, wsExNoActivate = ^uintptr(19), 0x08000000 // GWL_EXSTYLE = -20
	if ex, _, _ := getLong.Call(h, gwlExStyle); h != 0 && ex&wsExNoActivate == 0 {
		setLong.Call(h, gwlExStyle, ex|wsExNoActivate)
	}
}

// placePopup moves a popup to the monitor the cursor is on (Zebar presets pin them to the
// primary) and fits it between that monitor's bar and dock (a 720px settings page at 175%
// is taller than a 1440px monitor's free space; the pages scroll).
func placePopup(h uintptr) {
	t := title(h)
	if t == "Zebar - mw4w / quick" || t == "Zebar - mw4w / island" {
		return // the bar positions these itself
	}
	var pt struct{ x, y int32 }
	cursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	to, _, _ := monitorAt.Call(uintptr(uint32(pt.x))|uintptr(pt.y)<<32, 2) // MONITOR_DEFAULTTONEAREST
	if to == 0 {
		return
	}
	mon, _ := monitorRects(to)
	cur, _, _ := monitorOf.Call(h, 2)
	if t == "Zebar - mw4w / power" { // full-monitor overlay
		if cur != to {
			setPos.Call(h, 0, uintptr(mon.l), uintptr(mon.t), uintptr(mon.r-mon.l), uintptr(mon.b-mon.t), 0x4|0x10)
		}
		return
	}
	free := overlayRect(mon)
	for i := 0; i < 2; i++ { // a DPI change after the first move may resize the window
		var r rect
		windowRect.Call(h, uintptr(unsafe.Pointer(&r)))
		w, ht := r.r-r.l, min(r.b-r.t, free.b-free.t)
		if cur == to && r.t >= free.t && r.b <= free.b {
			return // fits where Zebar put it
		}
		x := mon.l + (mon.r-mon.l-w)/2
		y := free.t + (free.b-free.t-ht)/2
		if x == r.l && y == r.t && ht == r.b-r.t {
			return
		}
		setPos.Call(h, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(ht), 0x4|0x10) // NOZORDER|NOACTIVATE
		cur = to
	}
}

func focusWindow(h uintptr) {
	mask() // input sent by us lifts the foreground lock for us
	fg, _, _ := getFg.Call()
	ft, _, _ := threadOf.Call(fg, 0)
	me, _, _ := curThread.Call()
	attachInput.Call(me, ft, 1)
	toTop.Call(h)
	setFg.Call(h)
	attachInput.Call(me, ft, 0)
}

// Keybind actions run here, off the keyboard hook: they talk to other
// processes, which must never stall the hook.
var actions = make(chan func(), 4)

func act(f func()) {
	select {
	case actions <- f:
	default:
	}
}

func actor() {
	runtime.LockOSThread()
	for f := range actions {
		f()
	}
}

// popupWindow is the (usually hidden, preloaded) Zebar popup, or 0.
func popupWindow(name string) uintptr {
	t, _ := syscall.UTF16PtrFromString("Zebar - mw4w / " + name)
	h, _, _ := findWindow.Call(0, uintptr(unsafe.Pointer(t)))
	return h
}

// togglePopup shows a preloaded popup at once; its key closes it again, like rofi.
// The page hides itself (Escape, blur), keeping its WebView2 warm for next time.
func togglePopup(h uintptr) {
	if fg, _, _ := getFg.Call(); fg == h {
		showWindow.Call(h, 0) // the page sees the blur and resets itself
		refocusGlaze()
		return
	}
	placePopup(h)
	showWindow.Call(h, 5) // SW_SHOW
	focusWindow(h)
}

// refocusGlaze: SW_HIDE leaves the foreground to whatever is next in z-order, and the
// page's own close can't restore it (already hidden). Popups aren't managed by
// GlazeWM, so its focused container is still where the user was.
func refocusGlaze() {
	g, err := dialGlaze()
	if err != nil {
		return
	}
	defer g.c.Close()
	b, err := g.query("query focused")
	if err != nil {
		return
	}
	var r struct {
		Data struct{ Focused struct{ Type, ID, Name string } }
	}
	if json.Unmarshal(b, &r) != nil {
		return
	}
	if f := r.Data.Focused; f.Type == "window" {
		g.ask("command focus --container-id " + f.ID)
	} else if f.Type == "workspace" {
		g.ask("command focus --workspace " + f.Name)
	}
}

var envVar =regexp.MustCompile(`%([^%]+)%`)

// launch runs a "shell-exec" keybind with CreateProcess (~50ms here). GlazeWM
// uses ShellExecuteEx: ~0.3s, its main loop waits on it, and a program it can't
// find freezes it behind an error dialog. What CreateProcess can't start (URIs,
// App Paths names like msedge, elevation) still goes to GlazeWM.
func launch(c string) {
	orig := c
	hide := strings.HasPrefix(c, "--hide-window ")
	c = strings.TrimPrefix(c, "--hide-window ")
	// {terminal} etc., like mw4w.ps1's Expand-Command
	var d, s struct{ Apps map[string]string }
	readJSON("defaults.json", &d)
	readJSON("settings.json", &s)
	for _, apps := range []map[string]string{s.Apps, d.Apps} {
		for k, v := range apps {
			c = strings.ReplaceAll(c, "{"+k+"}", v)
		}
	}
	c = envVar.ReplaceAllStringFunc(c, func(m string) string {
		if v, ok := os.LookupEnv(m[1 : len(m)-1]); ok {
			return v
		}
		return m
	})
	if exe, args := program(c); exe != "" {
		cmd := exec.Command(exe, args...)
		if !hide && console(exe) {
			// started directly a console program gets NUL as stdin and a shell
			// exits at once (LTSC's default terminal is powershell): "start" gives it a console
			cmd = exec.Command("cmd", append([]string{"/c", "start", "", exe}, args...)...)
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		}
		cmd.Dir = os.Getenv("USERPROFILE")
		if hide {
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		}
		if cmd.Start() == nil {
			cmd.Process.Release()
			return
		}
	}
	if g, err := dialGlaze(); err == nil {
		g.ask("command shell-exec " + orig)
		g.c.Close()
	}
}

// console: exe is a console-subsystem program (powershell, cmd, pwsh, ...).
func console(exe string) bool {
	f, err := pe.Open(exe)
	if err != nil { // app execution aliases (MSIX pwsh in WindowsApps) can't be opened
		n := strings.ToLower(filepath.Base(exe))
		return n == "pwsh.exe" || n == "powershell.exe" || n == "cmd.exe"
	}
	defer f.Close()
	switch h := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		return h.Subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_CUI
	case *pe.OptionalHeader32:
		return h.Subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_CUI
	}
	return false
}

// program splits "C:\Program Files\X\x.exe arg" like GlazeWM: the longest
// space-separated prefix that is an executable.
func program(c string) (string, []string) {
	parts := strings.Fields(c)
	for k := len(parts); k > 0; k-- {
		if exe, err := exec.LookPath(strings.Join(parts[:k], " ")); err == nil {
			return exe, parts[k:]
		}
	}
	return "", nil
}

var (
	kernel32  = syscall.NewLazyDLL("kernel32.dll")
	imageName = kernel32.NewProc("QueryFullProcessImageNameW")
)

// killActive kills the process of the focused window (SUPER+SHIFT+Q).
func killActive() {
	fg, _, _ := getFg.Call()
	var pid uint32
	threadOf.Call(fg, uintptr(unsafe.Pointer(&pid)))
	p, err := syscall.OpenProcess(0x1|0x1000, false, pid) // PROCESS_TERMINATE | PROCESS_QUERY_LIMITED_INFORMATION
	if err == nil {
		defer syscall.CloseHandle(p)
		var b [260]uint16
		n := uint32(len(b))
		imageName.Call(uintptr(p), 0, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n)))
		switch strings.ToLower(filepath.Base(syscall.UTF16ToString(b[:n]))) {
		case "explorer.exe", "glazewm.exe", "zebar.exe", "winmask.exe", "powershell.exe", "csrss.exe", "dwm.exe", "winlogon.exe":
			return
		}
		err = syscall.TerminateProcess(p, 1)
	}
	if err != nil { // elevated app: fall back to a normal close
		if g, err := dialGlaze(); err == nil {
			g.ask("command close")
			g.c.Close()
		}
	}
}

// ---------- mw4w.ps1 worker ----------
// Every "@mw4w <command>" keybind runs "winmask --mw4w <command>", which hands
// the command to the running winmask: it keeps one PowerShell ("mw4w.ps1
// serve") warm, so commands skip PowerShell's ~1.2s start.

var (
	sendTimeout = user32.NewProc("SendMessageTimeoutW")
	worker      io.WriteCloser // slider thread only
)

type copyData struct {
	data uintptr
	size uint32
	ptr  *uint16
}

func mw4wArgs(args ...string) *exec.Cmd {
	c := exec.Command("powershell", append([]string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(packDir(), "scripts", "mw4w.ps1")}, args...)...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return c
}

// mw4wClient sends "<command> [arg]" to the running winmask, or runs mw4w.ps1 itself.
func mw4wClient(line string) {
	cls, _ := syscall.UTF16PtrFromString("mw4w-slide")
	if h, _, _ := findWindow.Call(uintptr(unsafe.Pointer(cls)), 0); h != 0 {
		s, _ := syscall.UTF16FromString(line)
		cd := copyData{size: uint32(len(s) * 2), ptr: &s[0]}
		var ok uintptr
		// WM_COPYDATA, SMTO_ABORTIFHUNG; waits out a running slide
		sendTimeout.Call(h, 0x004A, 0, uintptr(unsafe.Pointer(&cd)), 0x2, 3000, uintptr(unsafe.Pointer(&ok)))
		if ok == 1 {
			return
		}
	}
	mw4wArgs(strings.SplitN(line, " ", 2)...).Run()
}

func startWorker() {
	c := mw4wArgs("serve")
	if w, err := c.StdinPipe(); err == nil && c.Start() == nil {
		worker = w
	}
}

// toWorker runs on the slider thread (WM_COPYDATA). 1 = handed over.
func toWorker(line string) uintptr {
	for try := 0; try < 2; try++ {
		if worker == nil {
			startWorker()
		}
		if worker == nil {
			return 0
		}
		if _, err := io.WriteString(worker, line+"\n"); err == nil {
			return 1
		}
		worker.Close() // it died: start a new one
		worker = nil
	}
	return 0
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--mw4w" {
		if len(os.Args) > 2 {
			mw4wClient(strings.Join(os.Args[2:], " "))
		}
		return
	}
	// Newest instance wins: its hook must sit above GlazeWM's in the chain.
	kill := exec.Command("taskkill", "/F", "/IM", "winmask.exe", "/FI", "PID ne "+strconv.Itoa(os.Getpid()))
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	kill.Run()

	for _, a := range os.Args[1:] {
		switch a {
		case "--hide-taskbar":
			hideTaskbar = true
		case "--exit":
			setTaskbars(true)
			return
		}
	}
	setTaskbars(!hideTaskbar)
	// per-monitor aware, so hook coordinates and window rects use the same pixels
	dpiAware.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)

	// Window events get their own thread: a slow callback there must never
	// delay the low-level hooks below, which hold up every key and mouse move.
	go func() {
		runtime.LockOSThread()
		// EVENT_OBJECT_SHOW, out of context
		winEventHook.Call(0x8002, 0x8002, 0, syscall.NewCallback(onShow), 0, 0, 0)
		// EVENT_SYSTEM_MINIMIZESTART
		winEventHook.Call(0x0016, 0x0016, 0, syscall.NewCallback(onMinimize), 0, 0, 0)
		// EVENT_SYSTEM_MOVESIZESTART
		winEventHook.Call(0x000A, 0x000A, 0, syscall.NewCallback(onMoveSizeStart), 0, 0, 0)
		// EVENT_SYSTEM_FOREGROUND: on this thread, so it comes in order with the minimize events
		winEventHook.Call(0x0003, 0x0003, 0, syscall.NewCallback(onForeground), 0, 0, 0)
		// EVENT_OBJECT_LOCATIONCHANGE
		winEventHook.Call(0x800B, 0x800B, 0, syscall.NewCallback(onLocation), 0, 0, 0)
		pump()
	}()
	// Zebar showed it before we started (logon): onShow never saw it
	noActivate(popupWindow("island"))
	go dragger()
	go redrawer()
	go actor()
	go screens()
	go follower()
	loadWorkspaceKeys()
	go slider()

	h, _, err := setHook.Call(whKeyboardLL, syscall.NewCallback(hook), 0, 0)
	if h == 0 {
		panic(err)
	}
	if h, _, err := setHook.Call(whMouseLL, syscall.NewCallback(mouseHook), 0, 0); h == 0 {
		panic(err)
	}
	pump()
}

func pump() {
	var msg [48]byte
	for {
		if r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0); int32(r) <= 0 {
			os.Exit(0)
		}
		dispatch.Call(uintptr(unsafe.Pointer(&msg[0]))) // slide.go's overlay gets its WM_APP this way
	}
}
