//go:build windows

package enforce

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// The on-screen badge: a small red "LIVE VIEW" strip in the bottom-right corner, always on top, that never takes
// focus and lets clicks through. It closes itself if the agent's heartbeat file goes stale (agent stopped).

var (
	user32                = syscall.NewLazyDLL("user32.dll")
	gdi32                 = syscall.NewLazyDLL("gdi32.dll")
	pRegisterClassExW     = user32.NewProc("RegisterClassExW")
	pCreateWindowExW      = user32.NewProc("CreateWindowExW")
	pDefWindowProcW       = user32.NewProc("DefWindowProcW")
	pGetMessageW          = user32.NewProc("GetMessageW")
	pTranslateMessage     = user32.NewProc("TranslateMessage")
	pDispatchMessageW     = user32.NewProc("DispatchMessageW")
	pPostQuitMessage      = user32.NewProc("PostQuitMessage")
	pDestroyWindow        = user32.NewProc("DestroyWindow")
	pShowWindow           = user32.NewProc("ShowWindow")
	pSetTimer             = user32.NewProc("SetTimer")
	pBeginPaint           = user32.NewProc("BeginPaint")
	pEndPaint             = user32.NewProc("EndPaint")
	pGetClientRect        = user32.NewProc("GetClientRect")
	pFillRect             = user32.NewProc("FillRect")
	pDrawTextW            = user32.NewProc("DrawTextW")
	pSetLayeredAttrs      = user32.NewProc("SetLayeredWindowAttributes")
	pSystemParametersInfo = user32.NewProc("SystemParametersInfoW")
	pLoadCursorW          = user32.NewProc("LoadCursorW")
	pCreateSolidBrush     = gdi32.NewProc("CreateSolidBrush")
	pSetBkMode            = gdi32.NewProc("SetBkMode")
	pSetTextColor         = gdi32.NewProc("SetTextColor")
	pSelectObject         = gdi32.NewProc("SelectObject")
	pGetStockObject       = gdi32.NewProc("GetStockObject")
	pGetModuleHandleW     = kernel32.NewProc("GetModuleHandleW")
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type winRect struct{ Left, Top, Right, Bottom int32 }

type paintStruct struct {
	Hdc      uintptr
	Erase    int32
	Paint    winRect
	Restore  int32
	IncUpd   int32
	Reserved [32]byte
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      [2]int32
}

// RunIndicator shows the badge until the heartbeat file stops being refreshed, then returns.
func RunIndicator(text, beatPath string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if beatPath == "" {
		return errors.New("indicator needs --beat")
	}
	label, _ := syscall.UTF16PtrFromString(text)
	started := time.Now()
	brush, _, _ := pCreateSolidBrush.Call(0x2020C8) // BGR: a strong red
	font, _, _ := pGetStockObject.Call(17)          // DEFAULT_GUI_FONT

	var hwndSelf uintptr
	proc := syscall.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
		switch msg {
		case 0x000F: // WM_PAINT
			var ps paintStruct
			hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			var rc winRect
			pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			pFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), brush)
			pSetBkMode.Call(hdc, 1) // TRANSPARENT
			pSetTextColor.Call(hdc, 0xFFFFFF)
			pSelectObject.Call(hdc, font)
			pDrawTextW.Call(hdc, uintptr(unsafe.Pointer(label)), ^uintptr(0), uintptr(unsafe.Pointer(&rc)), 0x1|0x4|0x20) // center, vcenter, single line
			pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
			return 0
		case 0x0113: // WM_TIMER: close when the agent stops refreshing its heartbeat
			st, err := os.Stat(beatPath)
			stale := err != nil || time.Since(st.ModTime()) > 45*time.Second
			if stale && time.Since(started) > 30*time.Second {
				pDestroyWindow.Call(hwnd)
			}
			return 0
		case 0x0002: // WM_DESTROY
			pPostQuitMessage.Call(0)
			return 0
		}
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	})

	inst, _, _ := pGetModuleHandleW.Call(0)
	cursor, _, _ := pLoadCursorW.Call(0, 32512) // IDC_ARROW
	cls, _ := syscall.UTF16PtrFromString("TogetherLiveViewBadge")
	wc := wndClassEx{WndProc: proc, Instance: inst, Cursor: cursor, Background: brush, ClassName: cls}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return errors.New("RegisterClassEx: " + e.Error())
	}

	// bottom-right of the work area (above the taskbar)
	var work winRect
	pSystemParametersInfo.Call(0x0030, 0, uintptr(unsafe.Pointer(&work)), 0) // SPI_GETWORKAREA
	w, h := int32(230), int32(26)
	x, y := work.Right-w-8, work.Bottom-h-8
	const (
		wsPopup     = 0x80000000
		exTopmost   = 0x00000008
		exTransp    = 0x00000020
		exToolWin   = 0x00000080
		exLayered   = 0x00080000
		exNoActive  = 0x08000000
		swShowNoAct = 4
	)
	hwnd, _, e := pCreateWindowExW.Call(exTopmost|exTransp|exToolWin|exLayered|exNoActive,
		uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(label)), wsPopup,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, inst, 0)
	if hwnd == 0 {
		return errors.New("CreateWindowEx: " + e.Error())
	}
	hwndSelf = hwnd
	pSetLayeredAttrs.Call(hwndSelf, 0, 235, 2) // LWA_ALPHA
	pShowWindow.Call(hwndSelf, swShowNoAct)
	pSetTimer.Call(hwndSelf, 1, 5000, 0)

	var m winMsg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return nil
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}
