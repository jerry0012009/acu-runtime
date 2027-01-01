package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// officeRevokeRemoteAccess uses Paseo's own access CLI while the daemon is
// stopped. The local Paseo database remains intact; only device credentials
// and pending pairing invitations are revoked before another ACU account can
// open the shared local profile.
func officeRevokeRemoteAccess(profile string) error {
	if _, err := os.Stat(filepath.Join(profile, "paseo.db")); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	dir := officeDir()
	name := "node"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	nodePath := filepath.Join(dir, "bin", name)
	cliPath := filepath.Join(dir, "node_modules", "@getpaseo", "cli", "dist", "index.js")
	if _, err := os.Stat(nodePath); err != nil {
		return fmt.Errorf("Paseo 本机授权清理缺少 Node: %w", err)
	}
	if _, err := os.Stat(cliPath); err != nil {
		return fmt.Errorf("Paseo 本机授权清理缺少官方 CLI: %w", err)
	}
	run := func(args ...string) ([]byte, error) {
		command := exec.Command(nodePath, append([]string{cliPath}, args...)...)
		command.Dir = profile
		command.Env = append(os.Environ(), "HOME="+profile, "USERPROFILE="+profile)
		output, err := command.Output()
		if err != nil {
			return nil, fmt.Errorf("Paseo 授权操作失败: %w", err)
		}
		return output, nil
	}
	output, err := run("access", "ls", "--home", profile, "--json")
	if err != nil {
		return err
	}
	var listing struct {
		Accounts []struct {
			Devices []struct {
				ID string `json:"id"`
			} `json:"devices"`
		} `json:"accounts"`
		Invitations []struct {
			ID string `json:"id"`
		} `json:"invitations"`
	}
	if err := json.Unmarshal(output, &listing); err != nil {
		return fmt.Errorf("解析 Paseo 本机授权列表失败: %w", err)
	}
	ids := make([]string, 0)
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, account := range listing.Accounts {
		for _, device := range account.Devices {
			add(device.ID)
		}
	}
	for _, invitation := range listing.Invitations {
		add(invitation.ID)
	}
	for _, id := range ids {
		if _, err := run("access", "revoke", id, "--home", profile, "--json"); err != nil {
			return fmt.Errorf("撤销 Paseo 本机授权 %s 失败: %w", id, err)
		}
	}
	return nil
}
