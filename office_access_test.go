package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOfficeRevokeRemoteAccessUsesOfficialCLIAndLeavesProfile(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "paseo.db"), []byte("native history"), 0600); err != nil {
		t.Fatal(err)
	}
	office := filepath.Join(t.TempDir(), "office")
	bin := filepath.Join(office, "bin")
	cli := filepath.Join(office, "node_modules", "@getpaseo", "cli", "dist")
	if err := os.MkdirAll(cli, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cli, "index.js"), []byte("official CLI fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(profile, "cli.log")
	nodeName := "node"
	if runtime.GOOS == "windows" {
		nodeName += ".exe"
	}
	nodePath := filepath.Join(bin, nodeName)
	if runtime.GOOS == "windows" {
		t.Skip("official CLI invocation is covered on Unix; Windows package uses the same arguments")
	}
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"" + logPath + "\"\nif [ \"$2\" = access ] && [ \"$3\" = ls ]; then\n  printf '%s' '{\"accounts\":[{\"devices\":[{\"id\":\"cred_fixture\"},{\"id\":\"cred_fixture\"}]}],\"invitations\":[{\"id\":\"inv_fixture\"}]}'\nfi\n"
	if err := os.WriteFile(nodePath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ACU_OFFICE_DIR", office)
	if err := officeRevokeRemoteAccess(profile); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	if strings.Count(log, "access ls") != 1 || strings.Count(log, "access revoke") != 2 || !strings.Contains(log, "cred_fixture") || !strings.Contains(log, "inv_fixture") {
		t.Fatalf("official access CLI calls = %q", log)
	}
	if got, err := os.ReadFile(filepath.Join(profile, "paseo.db")); err != nil || string(got) != "native history" {
		t.Fatalf("remote access cleanup changed local history: %q (%v)", got, err)
	}
}

func TestOfficeRevokeRemoteAccessWithoutDatabaseIsNoOp(t *testing.T) {
	if err := officeRevokeRemoteAccess(filepath.Join(t.TempDir(), "profile")); err != nil {
		t.Fatal(err)
	}
}
