package main

import (
	"os"
	"path/filepath"
)

func codexConfigDirectory() string {
	if p := os.Getenv("CODEX_HOME"); filepath.IsAbs(p) {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}
