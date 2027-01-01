//go:build windows && setup

package main

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows/registry"
)

const setupWindowTitle = "ACU Runtime 安装程序"
const setupHint = "安装约需 1 分钟，完成后将自动打开 ACU Runtime。"

var (
	user32             = syscall.NewLazyDLL("user32.dll")
	createBitmap       = syscall.NewLazyDLL("gdi32.dll").NewProc("CreateCompatibleBitmap")
	setWindowAttribute = syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
)

type setupProgress struct {
	percent int
	stage   string
}

type setupPalette struct{ background, text, secondary, track, fill w32.COLORREF }

func setupTheme(window w32.HWND) setupPalette {
	var dark int32
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err == nil {
		defer key.Close()
		if light, _, err := key.GetIntegerValue("AppsUseLightTheme"); err == nil && light == 0 {
			dark = 1
		}
	}
	setWindowAttribute.Call(uintptr(window), 20, uintptr(unsafe.Pointer(&dark)), unsafe.Sizeof(dark))
	if dark != 0 {
		return setupPalette{0x23211f, 0xf6f5f4, 0xc3beba, 0x494541, 0x5796e9}
	}
	return setupPalette{0xfbfafa, 0x262421, 0x665e59, 0xe9e6e3, 0x155bb4}
}

func setupFont(height, weight int32) w32.HFONT {
	font := w32.LOGFONT{Height: -height, Weight: weight, CharSet: w32.DEFAULT_CHARSET, Quality: w32.ANTIALIASED_QUALITY}
	copy(font.FaceName[:], syscall.StringToUTF16("Microsoft YaHei UI"))
	return w32.CreateFontIndirect(&font)
}

func paintSetup(window w32.HWND, dest w32.HDC, current setupProgress, colors setupPalette) {
	bounds := w32.GetClientRect(window)
	width, height := bounds.Right*2, bounds.Bottom*2
	if width <= 0 || height <= 0 {
		return
	}
	dc := w32.CreateCompatibleDC(dest)
	defer w32.DeleteDC(dc)
	bitmap, _, _ := createBitmap.Call(uintptr(dest), uintptr(width), uintptr(height))
	defer w32.DeleteObject(w32.HGDIOBJ(bitmap))
	defer w32.SelectObject(dc, w32.SelectObject(dc, w32.HGDIOBJ(bitmap)))
	dpi := int32(w32.GetDpiForWindow(window))
	scale := func(value int32) int32 { return (value*2*dpi + 48) / 96 }
	fill := func(rect w32.RECT, color w32.COLORREF) {
		brush := w32.CreateSolidBrush(color)
		w32.FillRect(dc, &rect, brush)
		w32.DeleteObject(w32.HGDIOBJ(brush))
	}
	fill(w32.RECT{Right: width, Bottom: height}, colors.background)
	w32.SetBkMode(dc, w32.TRANSPARENT)
	label := func(text string, rect w32.RECT, size, weight int32, color w32.COLORREF, align uint32) {
		handle := setupFont(scale(size), weight)
		defer w32.DeleteObject(w32.HGDIOBJ(handle))
		defer w32.SelectObject(dc, w32.SelectObject(dc, w32.HGDIOBJ(handle)))
		w32.SetTextColor(dc, color)
		w32.DrawText(dc, syscall.StringToUTF16(text), -1, &rect, align|w32.DT_SINGLELINE|w32.DT_VCENTER|w32.DT_NOPREFIX)
	}
	left, right := scale(26), width-scale(26)
	label(current.stage, w32.RECT{Left: left, Top: scale(20), Right: right - scale(64), Bottom: scale(48)}, 16, 600, colors.text, 0)
	label(fmt.Sprintf("%d%%", current.percent), w32.RECT{Left: right - scale(64), Top: scale(20), Right: right, Bottom: scale(48)}, 16, 600, colors.text, w32.DT_RIGHT)
	bar := w32.RECT{Left: left, Top: scale(62), Right: right, Bottom: scale(68)}
	fill(bar, colors.track)
	bar.Right = left + (right-left)*int32(current.percent)/100
	fill(bar, colors.fill)
	label(setupHint, w32.RECT{Left: left, Top: scale(82), Right: right, Bottom: scale(108)}, 14, 400, colors.secondary, 0)
	const halftone = 4
	defer w32.SetStretchBltMode(dest, w32.SetStretchBltMode(dest, halftone))
	w32.StretchBlt(dest, 0, 0, int(bounds.Right), int(bounds.Bottom), dc, 0, 0, int(width), int(height), w32.SRCCOPY)
}

func showSetupProgress(install func(func(int, string)) (error, error)) (error, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user32.NewProc("SetThreadDpiAwarenessContext").Call(^uintptr(3))
	const updateMessage, finishMessage = w32.WM_APP + 1, w32.WM_APP + 2
	var latest atomic.Pointer[setupProgress]
	latest.Store(&setupProgress{0, "正在准备安装…"})
	var colors setupPalette
	instance := w32.GetModuleHandle("")
	class := w32.WNDCLASSEX{
		Size: uint32(unsafe.Sizeof(w32.WNDCLASSEX{})), Instance: instance,
		WndProc: syscall.NewCallback(func(hwnd w32.HWND, message uint32, wParam, lParam uintptr) uintptr {
			switch message {
			case w32.WM_CLOSE:
				return 0
			case w32.WM_ERASEBKGND:
				return 1
			case w32.WM_PRINTCLIENT:
				paintSetup(hwnd, w32.HDC(wParam), *latest.Load(), colors)
				return 0
			case w32.WM_PAINT:
				var paint w32.PAINTSTRUCT
				dc := w32.BeginPaint(hwnd, &paint)
				paintSetup(hwnd, dc, *latest.Load(), colors)
				w32.EndPaint(hwnd, &paint)
				return 0
			case w32.WM_DPICHANGED:
				rect := (*w32.RECT)(unsafe.Pointer(lParam))
				w32.SetWindowPos(hwnd, 0, int(rect.Left), int(rect.Top), int(rect.Right-rect.Left), int(rect.Bottom-rect.Top), w32.SWP_NOZORDER|w32.SWP_NOACTIVATE)
				w32.InvalidateRect(hwnd, nil, false)
				return 0
			case w32.WM_SETTINGCHANGE:
				colors = setupTheme(hwnd)
				w32.InvalidateRect(hwnd, nil, false)
			}
			return w32.DefWindowProc(hwnd, message, wParam, lParam)
		}),
		Cursor:    w32.LoadCursorWithResourceID(0, w32.IDC_ARROW),
		ClassName: w32.MustStringToUTF16Ptr("ACURuntimeSetupProgress"),
	}
	if w32.RegisterClassEx(&class) == 0 {
		return install(func(int, string) {})
	}
	window := w32.CreateWindowEx(0, class.ClassName, w32.MustStringToUTF16Ptr(setupWindowTitle), w32.WS_CAPTION, 0, 0, 1, 1, 0, 0, instance, nil)
	if window == 0 {
		return install(func(int, string) {})
	}
	defer w32.DestroyWindow(window)
	dpi := w32.GetDpiForWindow(window)
	rect := w32.RECT{Right: int32(460 * dpi / 96), Bottom: int32(128 * dpi / 96)}
	user32.NewProc("AdjustWindowRectExForDpi").Call(uintptr(unsafe.Pointer(&rect)), w32.WS_CAPTION, 0, 0, uintptr(dpi))
	width, height := int(rect.Right-rect.Left), int(rect.Bottom-rect.Top)
	w32.SetWindowPos(window, 0, (w32.GetSystemMetrics(w32.SM_CXSCREEN)-width)/2, (w32.GetSystemMetrics(w32.SM_CYSCREEN)-height)/2, width, height, w32.SWP_NOZORDER)
	colors = setupTheme(window)
	w32.ShowWindow(window, w32.SW_SHOWNORMAL)
	w32.UpdateWindow(window)
	var warning, failure error
	done := make(chan struct{})
	go func() {
		defer close(done)
		warning, failure = install(func(percent int, stage string) {
			latest.Store(&setupProgress{percent, stage})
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
			w32.InvalidateRect(window, nil, false)
		default:
			w32.TranslateMessage(&message)
			w32.DispatchMessage(&message)
		}
	}
	<-done
	return warning, failure
}
