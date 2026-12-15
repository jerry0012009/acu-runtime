//go:build windows && setup

package main

import (
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Never infer ownership from a task group, parent PID or executable basename.
// The process must be executing the very image Setup failed to replace.
func installedImage(path string) bool {
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return false
	}
	root := filepath.Join(local, "Programs", "ACU Runtime")
	module := ""
	switch {
	case strings.EqualFold(path, filepath.Join(root, "ACU Runtime.exe")):
		module = "github.com/jerry0012009/acu-runtime"
	case strings.EqualFold(path, filepath.Join(root, "kernel", "acu-kernel.exe")):
		module = "github.com/yetone/magpie"
	default:
		return false
	}
	for p := path; !strings.EqualFold(p, local); p = filepath.Dir(p) {
		name, err := windows.UTF16PtrFromString(p)
		if err != nil || filepath.Dir(p) == p {
			return false
		}
		attrs, err := windows.GetFileAttributes(name)
		if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) != nil || info.NumberOfLinks != 1 {
		return false
	}
	b, err := buildinfo.Read(f)
	return err == nil && b.Path == module && b.Main.Path == module
}

func matchesProcess(h windows.Handle, path string) bool {
	var image [32768]uint16
	n := uint32(len(image))
	if windows.QueryFullProcessImageName(h, 0, &image[0], &n) != nil || !strings.EqualFold(windows.UTF16ToString(image[:n]), path) {
		return false
	}
	pid, err := windows.GetProcessId(h)
	var here, there uint32
	if err != nil || windows.ProcessIdToSessionId(pid, &there) != nil || windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &here) != nil || here != there {
		return false
	}
	var token windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	owner, err := token.GetTokenUser()
	me, selfErr := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && selfErr == nil && owner.User.Sid.Equals(me.User.Sid)
}

var postMessage = windows.NewLazySystemDLL("user32.dll").NewProc("PostMessageW")
var requestClose = windows.NewCallback(func(hwnd windows.HWND, wanted *uint32) uintptr {
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err == nil && pid == *wanted {
		postMessage.Call(uintptr(hwnd), 0x10, 0, 0) // WM_CLOSE, never a console group signal
	}
	return 1
})

func stopBlockers(path string) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	var blockers []windows.Handle
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), filepath.Base(path)) {
			continue
		}
		h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, entry.ProcessID)
		if e != nil {
			continue
		}
		defer windows.CloseHandle(h)
		if matchesProcess(h, path) {
			blockers = append(blockers, h)
			_ = windows.EnumWindows(requestClose, unsafe.Pointer(&entry.ProcessID))
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return err
	}
	// Headless stdio helpers normally exit on EOF. Give the whole set a
	// shared grace period, then use the same handles even if PIDs recycle.
	until := time.Now().Add(2 * time.Second)
	for _, h := range blockers {
		state, err := windows.WaitForSingleObject(h, uint32(max(0, time.Until(until).Milliseconds())))
		if err != nil {
			return err
		}
		if state == windows.WAIT_OBJECT_0 {
			continue
		}
		if state != uint32(windows.WAIT_TIMEOUT) || !matchesProcess(h, path) || !installedImage(path) {
			continue
		}
		stopErr := windows.TerminateProcess(h, 1)
		if state, err = windows.WaitForSingleObject(h, 2000); err != nil || state != windows.WAIT_OBJECT_0 {
			return errors.Join(errors.New("无法确认占用文件的进程已退出"), stopErr, err)
		}
	}
	return nil
}

func replaceExecutable(source, target string) error {
	deadline := time.Now().Add(12 * time.Second)
	nextCheck := time.Now().Add(800 * time.Millisecond)
	for {
		err := os.Rename(source, target)
		if err == nil || (!errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION)) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("文件仍被占用或没有替换权限: %w", err)
		}
		if time.Now().After(nextCheck) && installedImage(target) {
			if stopErr := stopBlockers(target); stopErr != nil {
				return errors.Join(err, stopErr)
			}
			nextCheck = time.Now().Add(time.Second)
		}
		time.Sleep(150 * time.Millisecond)
	}
}
