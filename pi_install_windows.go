package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func installedPi() piApp {
	// electron-builder's NSIS GUID is derived from net.aiuo.pi-desktop.
	var dirs []string
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		key, err := registry.OpenKey(root, `Software\937c7322-f6a3-568d-9cb2-8bd347a7e050`, registry.QUERY_VALUE)
		if err == nil {
			dir, _, _ := key.GetStringValue("InstallLocation")
			key.Close()
			dirs = append(dirs, dir)
		}
	}
	dirs = append(dirs, filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "PI-Desktop"), filepath.Join(os.Getenv("ProgramFiles"), "PI-Desktop"))
	return findPi("windows", dirs...)
}

func piRunning(context.Context) (bool, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(name, "PI-Desktop.exe") || strings.EqualFold(name, "pi-desktop-host-core.exe") {
			return true, nil
		}
	}
	if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return false, nil
	}
	return false, err
}

func installPi(ctx context.Context, archive string) error {
	// Assisted NSIS: /S doesn't launch the app unless --force-run is passed.
	cmd := exec.CommandContext(ctx, archive, "/S", "/currentuser")
	hideProcess(cmd)
	if cmd.Run() != nil {
		return errors.New("PI-Desktop 安装失败，请检查可用空间和系统安全提示后重试")
	}
	return nil
}

func openPi(_ context.Context, app piApp) error {
	cmd := exec.Command(app.executable)
	cmd.Dir = filepath.Dir(app.executable)
	if cmd.Start() != nil {
		return errors.New("无法启动 PI-Desktop，请检查安装和 Windows 安全提示")
	}
	return cmd.Process.Release()
}
