package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestMacOneClickWithRunningBundleHelper(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ChatGPT.app", "Contents", "MacOS")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(dir, "sleep")
	if err := copyInstalledFile("/bin/sleep", helper, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(helper, "90")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	list, err := exec.Command("/bin/ps", "-p", strconv.Itoa(cmd.Process.Pid), "-o", "comm=").Output()
	if err != nil || !strings.Contains(string(list), "/ChatGPT.app/Contents/") {
		t.Fatalf("old guard would not see fixture: %s (%v)", list, err)
	}
	testNativeDesktopSetup(t)
}
