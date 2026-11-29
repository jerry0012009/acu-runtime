package main

import (
	"context"
	"net/http"
	"time"
)

const nativeUpdateUnavailable = "manual"

type nativeUpdateStatus struct {
	State   string
	Current string
	Waiting bool
	GaveUp  bool
}

func (kernel *kernelState) rememberExternalVersion(version string) {
	kernel.mu.Lock()
	kernel.externalVersion = version
	kernel.mu.Unlock()
}

func (kernel *kernelState) noteNativeUpdate(state string) {
	kernel.mu.Lock()
	kernel.externalUpdate = state
	kernel.mu.Unlock()
}

func (kernel *kernelState) scheduleNativeUpdate(parent context.Context) {
	kernel.mu.Lock()
	version := kernel.externalVersion
	if version == "" || kernel.externalUpdate == "checking" || kernel.externalUpdate == "waiting" {
		kernel.mu.Unlock()
		return
	}
	kernel.externalVersion, kernel.externalUpdate = "", "checking"
	kernel.mu.Unlock()
	go kernel.updateExistingMagpie(parent, version, 4*time.Second)
}

func (kernel *kernelState) updateExistingMagpie(parent context.Context, minimum string, poll time.Duration) {
	ctx, cancel := context.WithTimeout(parent, 75*time.Minute)
	defer cancel()
	outcome := nativeUpdateUnavailable
	defer func() { kernel.noteNativeUpdate(outcome) }()
	var update nativeUpdateStatus
	if err := kernel.exchange(ctx, http.MethodGet, "/api/update", nil, &update); err != nil || update.Current == "" {
		return
	}
	version := update.Current
	if !desktopVersionNewer(minimum, version) {
		outcome = ""
		return
	}
	var prefs struct{ NoAutoUpdate, NoAutoDownload bool }
	if err := kernel.exchange(ctx, http.MethodGet, "/api/settings", nil, &prefs); err != nil || prefs.NoAutoUpdate || prefs.NoAutoDownload {
		return
	}
	if update.Waiting {
		kernel.noteNativeUpdate("waiting")
	}
	if update.State != "ready" && update.State != "checking" && update.State != "downloading" {
		if err := kernel.exchange(ctx, http.MethodPost, "/api/update/check", map[string]any{}, &update); err != nil {
			return
		}
	}
	requested := update.Waiting
	for {
		if update.Current != "" && desktopVersionNewer(update.Current, version) {
			outcome = ""
			return
		}
		if update.GaveUp {
			return
		}
		switch update.State {
		case "ready":
			if !requested {
				requested = true
				kernel.noteNativeUpdate("waiting")
				// Never send "now": Magpie waits for its gateway to be idle.
				_ = kernel.exchange(ctx, http.MethodPost, "/api/update/install", map[string]any{}, nil)
			} else if !update.Waiting {
				return
			}
		case "checking", "downloading":
		default:
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(poll):
		}
		update = nativeUpdateStatus{}
		if err := kernel.exchange(ctx, http.MethodGet, "/api/update", nil, &update); err != nil {
			if !requested {
				return
			}
			probe, stop := context.WithTimeout(ctx, 3*time.Second)
			kernel.mu.Lock()
			executable := kernel.exe
			kernel.mu.Unlock()
			// The native restart can rotate the management listener or session.
			if !kernel.attachBrowserRecord(probe, executable) {
				_ = kernel.authenticate(probe)
			}
			stop()
			update.State = "checking"
		}
	}
}
