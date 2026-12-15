package installfiles

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLaunchFailureRestoresInstallation(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	files := []string{"ACU Runtime.exe", filepath.Join("kernel", "acu-kernel.exe"), "THIRD-PARTY-NOTICES.txt"}
	for dir, data := range map[string]string{source: "new", target: "old"} {
		if err := os.Mkdir(filepath.Join(dir, "kernel"), 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(want string) {
		for _, name := range files {
			if got, err := os.ReadFile(filepath.Join(target, name)); err != nil || string(got) != want {
				t.Fatalf("%s: wanted %s, got %s (%v)", name, want, got, err)
			}
		}
	}
	launchErr := errors.New("launch denied")
	err := InstallAndStart(source, target, "acu-kernel.exe", nil, Replace, func() error {
		check("new")
		return launchErr
	})
	if !errors.Is(err, launchErr) {
		t.Fatalf("missing startup error: %v", err)
	}
	check("old")
}
