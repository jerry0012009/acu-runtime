package main

import (
	"archive/zip"
	"context"
	"errors"
	"io"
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
	if executable, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Join(filepath.Dir(executable), "pi-desktop"))
	}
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
	home := os.Getenv("LOCALAPPDATA")
	if home == "" {
		return errors.New("无法定位当前用户的应用目录")
	}
	parent := filepath.Join(home, "Programs")
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".acu-pi-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return errors.New("PI-Desktop 安装包无法读取")
	}
	defer reader.Close()
	for _, entry := range reader.File {
		name := filepath.Clean(filepath.FromSlash(entry.Name))
		if name == "." || filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) || (!entry.FileInfo().IsDir() && !entry.Mode().IsRegular()) || entry.UncompressedSize64 > 500<<20 {
			return errors.New("PI-Desktop 安装包内容无效")
		}
		path := filepath.Join(stage, name)
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(path, 0700); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		in, err := entry.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0700)
		if err == nil {
			_, err = io.Copy(out, io.LimitReader(in, 500<<20+1))
			if closeErr := out.Close(); err == nil {
				err = closeErr
			}
		}
		in.Close()
		if err != nil {
			return err
		}
	}
	target := filepath.Join(parent, "PI-Desktop")
	if _, err := os.Stat(target); err == nil {
		return errors.New("PI-Desktop 已存在，未覆盖现有安装")
	}
	if err := os.Rename(stage, target); err != nil {
		return errors.New("PI-Desktop 安装失败，请检查可用空间和目录权限")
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
