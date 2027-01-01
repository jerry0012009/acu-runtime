//go:build windows && setup

package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/w32"
)

func TestSetupTextFitsAtDisplayScales(t *testing.T) {
	dc := w32.CreateCompatibleDC(0)
	defer w32.DeleteDC(dc)
	for _, dpi := range []int32{96, 144, 192} {
		scale := func(value int32) int32 { return value * 2 * dpi / 96 }
		for _, label := range []struct {
			text                        string
			size, weight, width, height int32
		}{
			{"正在解压并校验安装文件…", 16, 600, 344, 28},
			{"正在安装 Runtime 和 ACU 对话…", 16, 600, 344, 28},
			{"100%", 16, 600, 64, 28},
			{setupHint, 14, 400, 408, 26},
		} {
			font := setupFont(scale(label.size), label.weight)
			previous := w32.SelectObject(dc, w32.HGDIOBJ(font))
			var bounds w32.RECT
			w32.DrawText(dc, syscall.StringToUTF16(label.text), -1, &bounds, w32.DT_SINGLELINE|w32.DT_CALCRECT|w32.DT_NOPREFIX)
			w32.SelectObject(dc, previous)
			w32.DeleteObject(w32.HGDIOBJ(font))
			if font == 0 || bounds.Right <= 0 || bounds.Bottom <= 0 || bounds.Right > scale(label.width) || bounds.Bottom > scale(label.height) {
				t.Errorf("%d DPI: %q does not fit: %dx%d", dpi, label.text, bounds.Right, bounds.Bottom)
			}
		}
	}
}

func TestPayloadVerifiedWithoutExecutingStagedApp(t *testing.T) {
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	// PowerShell Compress-Archive may emit these roots without a directory
	// mode bit. The validator must still create them before extracting files.
	for _, name := range []string{"kernel", "office"} {
		if _, err := archive.Create(name); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"ACU Runtime.exe", "kernel/acu-kernel.exe", "THIRD-PARTY-NOTICES.txt", "office/paseo.mjs", "office/bin/node.exe"} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprint(entry, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	app := fmt.Sprintf("%x", sha256.Sum256([]byte("ACU Runtime.exe")))
	kernel := fmt.Sprintf("%x", sha256.Sum256([]byte("kernel/acu-kernel.exe")))
	var percent int
	if err := verifyPayload(t.TempDir(), data.Bytes(), app, kernel, func(next int) {
		if next <= percent || next > 100 {
			t.Fatalf("invalid extraction progress: %d to %d", percent, next)
		}
		percent = next
	}); err != nil {
		t.Fatal(err)
	}
	if percent != 100 {
		t.Fatalf("extraction progress ended at %d", percent)
	}
	for _, hashes := range [][2]string{{"", kernel}, {kernel, kernel}, {app, app}} {
		if err := verifyPayload(t.TempDir(), data.Bytes(), hashes[0], hashes[1], nil); err == nil {
			t.Fatal("missing or mismatched build pins accepted")
		}
	}
}

func TestInstallerCommandErrorWithoutChildOutput(t *testing.T) {
	output, cause := exec.Command(filepath.Join(t.TempDir(), "not-found.exe")).CombinedOutput()
	if cause == nil || len(output) != 0 {
		t.Fatalf("expected a startup error without child output, got %v / %q", cause, output)
	}
	err := installerCommandError("install", cause, output)
	if !errors.Is(err, cause) || !strings.Contains(err.Error(), "install") {
		t.Fatalf("startup failure lost its cause or stage: %v", err)
	}
}

func TestInstallerCommandErrorWithWindowsCodeAndChildOutput(t *testing.T) {
	err := installerCommandError("install", syscall.ERROR_ACCESS_DENIED, []byte("  failed to write\x00\r\n"))
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) || !strings.Contains(err.Error(), "Windows 错误 5") ||
		!strings.HasSuffix(err.Error(), "failed to write") || strings.ContainsRune(err.Error(), '\x00') {
		t.Fatalf("unexpected diagnostic: %q", err)
	}
}
