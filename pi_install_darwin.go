package main

import (
	"context"
	"debug/macho"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func installedPi() piApp {
	home, _ := os.UserHomeDir()
	dirs := []string{filepath.Join(home, "Applications", "PI-Desktop.app"), "/Applications/PI-Desktop.app"}
	if executable, err := os.Executable(); err == nil {
		// The signed official client is bundled inside Runtime. Keep it in place
		// and let PI-Desktop continue owning its own profile under the user's home.
		dirs = append(dirs, filepath.Join(filepath.Dir(filepath.Dir(executable)), "Resources", "PI-Desktop.app"))
	}
	return findPi("darwin", dirs...)
}

func piRunning(ctx context.Context) (bool, error) {
	err := exec.CommandContext(ctx, "/usr/bin/pgrep", "-f", `/(MacOS/PI-Desktop|bin/pi-desktop-host-core)( |$)`).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

func verifyPiMachO(path string) error {
	file, err := macho.Open(path)
	if err != nil {
		return fmt.Errorf("无法读取 Mach-O: %w", err)
	}
	defer file.Close()
	want := macho.CpuAmd64
	if runtime.GOARCH == "arm64" {
		want = macho.CpuArm64
	}
	if file.Cpu != want {
		return fmt.Errorf("架构为 %s，需要 %s", file.Cpu, want)
	}
	return nil
}

func verifyPiSignature(ctx context.Context, path, label string) error {
	// PI-Desktop v0.25.2 contains signed top-level binaries, but its Electron
	// bundle also contains native libraries that are not all nested-signed. A
	// deep/strict or Gatekeeper assessment therefore rejects the official ZIP
	// even though the pinned archive and its executable signatures are valid.
	verify := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--verbose=2", path)
	if output, err := verify.CombinedOutput(); err != nil {
		return fmt.Errorf("%s 签名校验失败: %s", label, commandDiagnostic(output, err))
	}
	display := exec.CommandContext(ctx, "/usr/bin/codesign", "-dv", "--verbose=4", path)
	output, err := display.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s 无法读取签名信息: %s", label, commandDiagnostic(output, err))
	}
	details := string(output)
	if !strings.Contains(details, "Authority=") && !strings.Contains(details, "Signature=adhoc") {
		return fmt.Errorf("%s 没有可识别的代码签名: %s", label, commandDiagnostic(output, errors.New("codesign 未报告签名 authority")))
	}
	return nil
}

func commandDiagnostic(output []byte, err error) string {
	message := strings.TrimSpace(string(output))
	if len(message) > 1024 {
		message = message[:1024] + "..."
	}
	if message == "" {
		message = err.Error()
	}
	return message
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
	app := findPi("darwin", bundle)
	if app.core == "" {
		return errors.New("PI-Desktop 应用结构不完整，缺少主程序、app.asar 或 pi-desktop-host-core")
	}
	for _, item := range []struct{ path, label string }{
		{app.executable, "PI-Desktop 主程序"},
		{app.core, "PI-Desktop host-core"},
	} {
		if err := verifyPiMachO(item.path); err != nil {
			return fmt.Errorf("macOS PI-Desktop %s校验失败: %w", item.label, err)
		}
		if err := verifyPiSignature(ctx, item.path, item.label); err != nil {
			return fmt.Errorf("macOS PI-Desktop %w", err)
		}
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
