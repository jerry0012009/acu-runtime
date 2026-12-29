//go:build !windows && !darwin

package main

import (
	"context"
	"errors"
)

func installedPi() piApp                      { return piApp{} }
func piRunning(context.Context) (bool, error) { return false, nil }
func installPi(context.Context, string) error {
	return errors.New("请在 Windows 或 macOS 上安装 PI-Desktop")
}
func openPi(context.Context, piApp) error {
	return errors.New("请在 Windows 或 macOS 上打开 PI-Desktop")
}
