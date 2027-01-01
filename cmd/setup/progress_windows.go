//go:build windows && setup

package main

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/w32"
)

const setupWindowTitle = "ACU Runtime 安装程序"

func showSetupProgress(install func(func(int, string)) (error, error)) (error, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const updateMessage, finishMessage = w32.WM_APP + 1, w32.WM_APP + 2
	scale := 1.0
	if device := w32.GetDC(0); device != 0 {
		if dpi := w32.GetDeviceCaps(device, w32.LOGPIXELSX); dpi > 0 {
			scale = float64(dpi) / 96
		}
		w32.ReleaseDC(0, device)
	}
	scaled := func(value int) int { return int(float64(value)*scale + 0.5) }
	const baseWidth, baseHeight = 450, 174
	width, height := scaled(baseWidth), scaled(baseHeight)
	instance := w32.GetModuleHandle("")
	class := w32.WNDCLASSEX{
		Size:     uint32(unsafe.Sizeof(w32.WNDCLASSEX{})),
		Instance: instance,
		WndProc: syscall.NewCallback(func(hwnd w32.HWND, message uint32, wParam, lParam uintptr) uintptr {
			if message == w32.WM_CLOSE {
				return 0
			}
			return w32.DefWindowProc(hwnd, message, wParam, lParam)
		}),
		Cursor:     w32.LoadCursorWithResourceID(0, w32.IDC_ARROW),
		Background: w32.GetSysColorBrush(w32.COLOR_WINDOW),
		ClassName:  w32.MustStringToUTF16Ptr("ACURuntimeSetupProgress"),
	}
	controls := w32.INITCOMMONCONTROLSEX{DwSize: 8, DwICC: w32.ICC_PROGRESS_CLASS}
	if w32.RegisterClassEx(&class) == 0 || !w32.InitCommonControlsEx(&controls) {
		return install(func(int, string) {})
	}
	window := w32.CreateWindowEx(0, class.ClassName, w32.MustStringToUTF16Ptr(setupWindowTitle),
		w32.WS_CAPTION, (w32.GetSystemMetrics(w32.SM_CXSCREEN)-width)/2, (w32.GetSystemMetrics(w32.SM_CYSCREEN)-height)/2,
		width, height, 0, 0, instance, nil)
	if window == 0 {
		return install(func(int, string) {})
	}
	defer w32.DestroyWindow(window)

	child := func(className, title string, style uint, x, y, width, height int) w32.HWND {
		return w32.CreateWindowEx(0, w32.MustStringToUTF16Ptr(className), w32.MustStringToUTF16Ptr(title),
			w32.WS_CHILD|w32.WS_VISIBLE|style, x, y, width, height, window, 0, instance, nil)
	}
	stage := child("STATIC", "正在准备安装…", 0, scaled(24), scaled(18), scaled(320), scaled(22))
	percent := child("STATIC", "0%", w32.SS_RIGHT, scaled(356), scaled(18), scaled(56), scaled(22))
	bar := child("msctls_progress32", "", w32.PBS_SMOOTH, scaled(24), scaled(49), scaled(388), scaled(17))
	hint := child("STATIC", "安装约需 1 分钟，完成后将自动打开 ACU Runtime。", 0, scaled(24), scaled(83), scaled(388), scaled(32))
	font := uintptr(w32.GetStockObject(w32.DEFAULT_GUI_FONT))
	for _, label := range []w32.HWND{stage, percent, hint} {
		w32.SendMessage(label, w32.WM_SETFONT, font, 1)
	}
	w32.SendMessage(bar, w32.PBM_SETBARCOLOR, 0, uintptr(0x00D97706))
	w32.SendMessage(bar, w32.PBM_SETBKCOLOR, 0, uintptr(w32.GetSysColor(w32.COLOR_BTNFACE)))
	w32.ShowWindow(window, w32.SW_SHOWNORMAL)
	w32.UpdateWindow(window)

	type progress struct {
		percent int
		stage   string
	}
	var latest atomic.Pointer[progress]
	var warning, failure error
	done := make(chan struct{})
	go func() {
		defer close(done)
		warning, failure = install(func(percent int, stage string) {
			latest.Store(&progress{percent, stage})
			w32.PostMessage(window, updateMessage, 0, 0)
		})
		w32.PostMessage(window, finishMessage, 0, 0)
	}()

	var message w32.MSG
messageLoop:
	for w32.GetMessage(&message, 0, 0, 0) > 0 {
		switch message.Message {
		case finishMessage:
			break messageLoop
		case updateMessage:
			current := latest.Load()
			w32.SetWindowText(stage, current.stage)
			w32.SetWindowText(percent, fmt.Sprintf("%d%%", current.percent))
			w32.SendMessage(bar, w32.PBM_SETPOS, uintptr(current.percent), 0)
		default:
			w32.TranslateMessage(&message)
			w32.DispatchMessage(&message)
		}
	}
	<-done
	return warning, failure
}
