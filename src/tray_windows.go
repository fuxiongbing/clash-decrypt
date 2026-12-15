package main

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmCommand     = 0x0111
	wmApp         = 0x8000
	wmTrayIcon    = wmApp + 1
	wmTraySync    = wmApp + 2
	wmTrayTip     = wmApp + 3
	wmLButtonUp   = 0x0202
	wmLButtonDbl  = 0x0203
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007B

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020

	cfUnicodeText = 13
	gmemMoveable  = 0x0002

	idiApplication = 32512
	imageIcon      = 1
	lrDefaultColor = 0x0000
	smCxSmIcon     = 49
	smCySmIcon     = 50

	menuOpenUI     = 1001
	menuCopySub    = 1002
	menuCopyLANSub = 1007
	menuAllowLAN   = 1003
	menuAutoStart  = 1004
	menuHideTray   = 1005
	menuExit       = 1006
)

var (
	user32                  = syscall.NewLazyDLL("user32.dll")
	shell32                 = syscall.NewLazyDLL("shell32.dll")
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	imm32                   = syscall.NewLazyDLL("imm32.dll")
	procGetModuleHandle     = kernel32.NewProc("GetModuleHandleW")
	procCreateMutex         = kernel32.NewProc("CreateMutexW")
	procSetWorkingSetSize   = kernel32.NewProc("SetProcessWorkingSetSize")
	procGetProcessMemInfo   = kernel32.NewProc("K32GetProcessMemoryInfo")
	procImmDisableIME       = imm32.NewProc("ImmDisableIME")
	procGlobalAlloc         = kernel32.NewProc("GlobalAlloc")
	procGlobalFree          = kernel32.NewProc("GlobalFree")
	procGlobalLock          = kernel32.NewProc("GlobalLock")
	procGlobalUnlock        = kernel32.NewProc("GlobalUnlock")
	procRtlMoveMemory       = kernel32.NewProc("RtlMoveMemory")
	procRegisterClassEx     = user32.NewProc("RegisterClassExW")
	procCreateWindowEx      = user32.NewProc("CreateWindowExW")
	procDefWindowProc       = user32.NewProc("DefWindowProcW")
	procGetMessage          = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessage     = user32.NewProc("DispatchMessageW")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procPostMessage         = user32.NewProc("PostMessageW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procLoadIcon                  = user32.NewProc("LoadIconW")
	procLoadImage                 = user32.NewProc("LoadImageW")
	procGetSystemMetrics          = user32.NewProc("GetSystemMetrics")
	procSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	procDestroyIcon               = user32.NewProc("DestroyIcon")
	procCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	procAppendMenu          = user32.NewProc("AppendMenuW")
	procDestroyMenu         = user32.NewProc("DestroyMenu")
	procTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procRegisterWindowMsg   = user32.NewProc("RegisterWindowMessageW")
	procOpenClipboard       = user32.NewProc("OpenClipboard")
	procEmptyClipboard      = user32.NewProc("EmptyClipboard")
	procSetClipboardData    = user32.NewProc("SetClipboardData")
	procCloseClipboard      = user32.NewProc("CloseClipboard")
	procMessageBox          = user32.NewProc("MessageBoxW")
	procShellNotifyIcon     = shell32.NewProc("Shell_NotifyIconW")
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	x int32
	y int32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

type trayApp struct {
	mu           sync.Mutex
	hwnd         uintptr
	hIcon        uintptr
	customIcon   bool
	iconVisible  bool
	hidden       bool
	lastOpenTime time.Time
	taskbarMsg   uint32
	exePath           string
	getPort           func() int
	getAllowLAN       func() bool
	getPrimaryLAN     func() (string, string)
	onOpenUI          func()
	onToggleLAN       func(enable bool)
	onToggleAutoStart func(enable bool)
	onHideTray        func(hide bool)
	onQuit            func()
	onAfterMenu       func()
}

var globalTray *trayApp

func acquireSingleInstanceMutex(name string) (uintptr, bool) {
	p, _ := syscall.UTF16PtrFromString(name)
	h, _, err := procCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(p)))
	if h == 0 {
		return 0, true
	}
	if errno, ok := err.(syscall.Errno); ok && errno == 183 {
		return h, false
	}
	return h, true
}

func openURLInBrowser(targetURL string) {
	u := strings.TrimSpace(targetURL)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return
	}
	// Delegate URL launch to a short-lived rundll32 process so our tray app avoids loading
	// windows.storage.dll / combase.dll / ole32.dll permanently into its own address space.
	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", u)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err == nil {
		go func() { _ = cmd.Wait() }()
	}
}

type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

func getProcessWorkingSetBytes() uint64 {
	if procGetProcessMemInfo.Find() != nil {
		return 0
	}
	const negOne = ^uintptr(0)
	var pmc processMemoryCounters
	pmc.cb = uint32(unsafe.Sizeof(pmc))
	r, _, _ := procGetProcessMemInfo.Call(negOne, uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.cb))
	if r == 0 {
		return 0
	}
	return uint64(pmc.workingSetSize)
}

func trimProcessWorkingSet() {
	// Pseudo-handle -1 refers to the current process; (-1, -1) asks Windows to trim unused working set pages.
	const negOne = ^uintptr(0)
	_, _, _ = procSetWorkingSetSize.Call(negOne, negOne, negOne)
}

func showErrorDialog(title, text string) {
	tPtr, _ := syscall.UTF16PtrFromString(title)
	mPtr, _ := syscall.UTF16PtrFromString(text)
	const mbOKIconError = 0x00000010
	procMessageBox.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), mbOKIconError)
}

func copyTextToClipboard(hwnd uintptr, text string) {
	utf16, err := syscall.UTF16FromString(text)
	if err != nil {
		return
	}
	size := uintptr(len(utf16) * 2)
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, size)
	if hMem == 0 {
		return
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&utf16[0])), size)
	procGlobalUnlock.Call(hMem)

	if r, _, _ := procOpenClipboard.Call(hwnd); r != 0 {
		procEmptyClipboard.Call()
		if sr, _, _ := procSetClipboardData.Call(cfUnicodeText, hMem); sr == 0 {
			procGlobalFree.Call(hMem)
		}
		procCloseClipboard.Call()
	} else {
		procGlobalFree.Call(hMem)
	}
}

func loadAppTrayIcon(hInst uintptr) (uintptr, bool) {
	cx, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
	cy, _, _ := procGetSystemMetrics.Call(smCySmIcon)
	if cx == 0 {
		cx = 32
	}
	if cy == 0 {
		cy = 32
	}
	// Load anti-aliased multi-size icon embedded in exe resource ID 1
	hIcon, _, _ := procLoadImage.Call(
		hInst,
		uintptr(1),
		imageIcon,
		cx,
		cy,
		lrDefaultColor,
	)
	if hIcon != 0 {
		return hIcon, true
	}
	h, _, _ := procLoadIcon.Call(0, idiApplication)
	return h, false
}

func (t *trayApp) makeNID() notifyIconDataW {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayIcon
	nid.hIcon = t.hIcon
	tip := fmt.Sprintf("Clash 订阅解密中转工具 (127.0.0.1:%d)", t.getPort())
	if t.getAllowLAN != nil && t.getAllowLAN() {
		tip = fmt.Sprintf("Clash 订阅解密中转工具 (局域网 :%d)", t.getPort())
	}
	u16, _ := syscall.UTF16FromString(tip)
	copy(nid.szTip[:], u16)
	return nid
}

// syncIconOnUIThread must run on the Win32 UI thread.
func (t *trayApp) syncIconOnUIThread() {
	t.mu.Lock()
	wantHidden := t.hidden
	currentlyVisible := t.iconVisible
	t.mu.Unlock()

	if wantHidden && currentlyVisible {
		nid := t.makeNID()
		procShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
		t.mu.Lock()
		t.iconVisible = false
		t.mu.Unlock()
	} else if !wantHidden && !currentlyVisible {
		nid := t.makeNID()
		procShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
		t.mu.Lock()
		t.iconVisible = true
		t.mu.Unlock()
	}
}

// SetHidden can be called safely from any goroutine (e.g. HTTP handler).
func (t *trayApp) SetHidden(hide bool) {
	t.mu.Lock()
	t.hidden = hide
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		procPostMessage.Call(hwnd, wmTraySync, 0, 0)
	}
}

// UpdateTooltip refreshes the tray icon tooltip safely from any goroutine.
func (t *trayApp) UpdateTooltip() {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		procPostMessage.Call(hwnd, wmTrayTip, 0, 0)
	}
}

func (t *trayApp) showContextMenu() {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	appendItem := func(flags uintptr, id uintptr, label string) {
		var lp uintptr
		if label != "" {
			p, _ := syscall.UTF16PtrFromString(label)
			lp = uintptr(unsafe.Pointer(p))
		}
		procAppendMenu.Call(hMenu, flags, id, lp)
	}

	appendItem(mfString, menuOpenUI, fmt.Sprintf("打开设置页面 (127.0.0.1:%d)", t.getPort()))
	appendItem(mfString, menuCopySub, "复制本机订阅地址")
	if t.getAllowLAN != nil && t.getAllowLAN() && t.getPrimaryLAN != nil {
		if lanName, lanURL := t.getPrimaryLAN(); lanURL != "" {
			label := "复制局域网订阅地址"
			if lanName != "" {
				label = fmt.Sprintf("复制局域网订阅地址 (%s)", lanName)
			}
			appendItem(mfString, menuCopyLANSub, label)
		}
	}
	appendItem(mfSeparator, 0, "")
	lanFlags := uintptr(mfString)
	if t.getAllowLAN != nil && t.getAllowLAN() {
		lanFlags |= mfChecked
	}
	appendItem(lanFlags, menuAllowLAN, "允许局域网访问")
	autoFlags := uintptr(mfString)
	if isAutoStartEnabled(t.exePath) {
		autoFlags |= mfChecked
	}
	appendItem(autoFlags, menuAutoStart, "开机自动启动")
	appendItem(mfString, menuHideTray, "隐藏托盘图标")
	appendItem(mfSeparator, 0, "")
	appendItem(mfString, menuExit, "退出")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(t.hwnd)
	procTrackPopupMenu.Call(hMenu, tpmRightButton|tpmBottomAlign, uintptr(pt.x), uintptr(pt.y), 0, t.hwnd, 0)
	procPostMessage.Call(t.hwnd, 0, 0, 0)
	if t.onAfterMenu != nil {
		t.onAfterMenu()
	}
}

func (t *trayApp) quit() {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		procPostMessage.Call(hwnd, wmClose, 0, 0)
	}
}

func trayWndProc(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	t := globalTray
	if t != nil && t.taskbarMsg != 0 && uMsg == t.taskbarMsg {
		t.mu.Lock()
		t.iconVisible = false
		t.mu.Unlock()
		t.syncIconOnUIThread()
		return 0
	}

	switch uMsg {
	case wmTraySync:
		if t != nil {
			t.syncIconOnUIThread()
		}
		return 0
	case wmTrayTip:
		if t != nil {
			t.mu.Lock()
			vis := t.iconVisible
			t.mu.Unlock()
			if vis {
				nid := t.makeNID()
				procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
			}
		}
		return 0
	case wmTrayIcon:
		ev := uint32(lParam & 0xFFFF)
		switch ev {
		case wmLButtonUp:
			if t != nil && t.onOpenUI != nil {
				t.mu.Lock()
				now := time.Now()
				shouldOpen := now.Sub(t.lastOpenTime) > 600*time.Millisecond
				if shouldOpen {
					t.lastOpenTime = now
				}
				t.mu.Unlock()
				if shouldOpen {
					t.onOpenUI()
				}
			}
		case wmRButtonUp, wmContextMenu:
			if t != nil {
				t.showContextMenu()
			}
		}
		return 0
	case wmCommand:
		cmdID := uint32(wParam & 0xFFFF)
		if t != nil {
			switch cmdID {
			case menuOpenUI:
				if t.onOpenUI != nil {
					t.onOpenUI()
				}
			case menuCopySub:
				copyTextToClipboard(hwnd, fmt.Sprintf("http://127.0.0.1:%d/sub", t.getPort()))
			case menuCopyLANSub:
				if t.getPrimaryLAN != nil {
					if _, lanURL := t.getPrimaryLAN(); lanURL != "" {
						copyTextToClipboard(hwnd, lanURL)
					}
				}
			case menuAllowLAN:
				if t.onToggleLAN != nil && t.getAllowLAN != nil {
					t.onToggleLAN(!t.getAllowLAN())
				}
			case menuAutoStart:
				cur := isAutoStartEnabled(t.exePath)
				if t.onToggleAutoStart != nil {
					t.onToggleAutoStart(!cur)
				} else {
					_ = setAutoStart(t.exePath, !cur)
				}
			case menuHideTray:
				t.SetHidden(true)
				if t.onHideTray != nil {
					t.onHideTray(true)
				}
			case menuExit:
				procDestroyWindow.Call(hwnd)
			}
		}
		return 0
	case wmDestroy:
		if t != nil {
			if t.onQuit != nil {
				t.onQuit()
			}
			t.mu.Lock()
			wasVisible := t.iconVisible
			t.iconVisible = false
			t.mu.Unlock()
			if wasVisible {
				nid := t.makeNID()
				procShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
			}
			if t.customIcon && t.hIcon != 0 {
				procDestroyIcon.Call(t.hIcon)
			}
		}
		procPostQuitMessage.Call(0)
		return 0
	}

	r, _, _ := procDefWindowProc.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return r
}

func (t *trayApp) runLoop(initialHidden bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Disable IME for the whole process before creating any window so input methods (e.g. WeType/MSCTF)
	// and Direct2D/DirectWrite text stacks are never injected into this headless tray process.
	if procImmDisableIME.Find() == nil {
		const allThreads = uintptr(0xFFFFFFFF)
		_, _, _ = procImmDisableIME.Call(allThreads)
	}

	// Enable Per-Monitor V2 DPI awareness so tray icon & context menu render sharply on HiDPI screens
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		const dpiAwarenessPerMonitorAwareV2 = ^uintptr(3) // (DPI_AWARENESS_CONTEXT)-4
		procSetProcessDpiAwarenessCtx.Call(dpiAwarenessPerMonitorAwareV2)
	}

	globalTray = t
	hInst, _, _ := procGetModuleHandle.Call(0)
	className, _ := syscall.UTF16PtrFromString("ClashSubRelayTrayClass")

	t.hIcon, t.customIcon = loadAppTrayIcon(hInst)
	tbMsg, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	rMsg, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(tbMsg)))
	t.taskbarMsg = uint32(rMsg)

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(trayWndProc),
		hInstance:     hInst,
		hIcon:         t.hIcon,
		lpszClassName: className,
	}
	procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))

	title, _ := syscall.UTF16PtrFromString("ClashSubRelay")
	hwnd, _, _ := procCreateWindowEx.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		0,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)

	t.mu.Lock()
	t.hwnd = hwnd
	t.hidden = initialHidden
	t.mu.Unlock()

	t.syncIconOnUIThread()

	var m msg
	for {
		ret, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}
