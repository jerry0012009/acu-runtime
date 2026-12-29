package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

func installedPi() piApp {
	home, _ := os.UserHomeDir()
	return findPi("darwin", filepath.Join(home, "Applications", "PI-Desktop.app"), "/Applications/PI-Desktop.app")
}

func piRunning(ctx context.Context) (bool, error) {
	err := exec.CommandContext(ctx, "/usr/bin/pgrep", "-f", `/(MacOS/PI-Desktop|bin/pi-desktop-host-core)( |$)`).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

func installPi(ctx context.Context, archive string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "Applications")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dir, ".acu-pi-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if exec.CommandContext(ctx, "/usr/bin/ditto", "-x", "-k", archive, stage).Run() != nil {
		return errors.New("无法解压 PI-Desktop，请检查可用空间后重试")
	}
	bundle := filepath.Join(stage, "PI-Desktop.app")
	const identity = `anchor apple generic and identifier "net.aiuo.pi-desktop" and certificate leaf[subject.OU] = "DUV63RKYTW"`
	if findPi("darwin", bundle).core == "" ||
		exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", bundle).Run() != nil ||
		exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "-R", identity, bundle).Run() != nil ||
		exec.CommandContext(ctx, "/usr/sbin/spctl", "--assess", "--type", "execute", bundle).Run() != nil {
		return errors.New("macOS 未能验证 PI-Desktop 的签名或公证，请联网重试，或从官方安装后重新检测")
	}
	target := filepath.Join(dir, "PI-Desktop.app")
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		return errors.New("应用程序中已有 PI-Desktop，未覆盖。请检查应用是否完整后重新检测")
	}
	return os.Rename(bundle, target)
}

func openPi(ctx context.Context, app piApp) error {
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(app.executable)))
	if exec.CommandContext(ctx, "/usr/bin/open", bundle).Run() != nil {
		return errors.New("macOS 未能打开 PI-Desktop，请从“应用程序”打开并检查“隐私与安全性”提示")
	}
	return nil
}
