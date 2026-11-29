//go:build !darwin

package main

import (
	"context"
	"errors"
)

func (host *server) installOrPrepareMacUpdate(context.Context, *updateRelease) error {
	return errors.New("macOS updater unavailable on this platform")
}
func openMacInstaller(context.Context, string) error {
	return errors.New("macOS installer unavailable on this platform")
}
func applyMacUpdate(string) error       { return errors.New("macOS updater unavailable on this platform") }
func verifySignedMacKernel(string) bool { return false }
