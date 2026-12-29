package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestPiBackgroundTaskSingleFlightAndRetry(t *testing.T) {
	host := &server{}
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	host.pi.runTask = func(context.Context, string, string) (string, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return "ready", nil
	}
	if !host.startPiTask("prepare", "") {
		t.Fatal("first task did not start")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("background task did not start")
	}
	if host.startPiTask("prepare", "") {
		t.Fatal("duplicate task started")
	}
	close(release)
	waitPiTask(t, host)
	if calls.Load() != 1 {
		t.Fatalf("task ran %d times", calls.Load())
	}
	host.pi.runTask = func(context.Context, string, string) (string, error) {
		calls.Add(1)
		return "", errors.New("offline")
	}
	if !host.startPiTask("prepare", "") {
		t.Fatal("retry did not start")
	}
	waitPiTask(t, host)
	host.pi.mu.Lock()
	status := host.pi.status
	host.pi.mu.Unlock()
	if status.Phase != "error" || status.Message != "offline" || calls.Load() != 2 {
		t.Fatalf("unexpected retry status: %+v, calls=%d", status, calls.Load())
	}
}

func TestPiBackgroundTaskDoesNotBlockCaller(t *testing.T) {
	host := &server{}
	block := make(chan struct{})
	host.pi.runTask = func(context.Context, string, string) (string, error) {
		<-block
		return "", nil
	}
	started := time.Now()
	if !host.startPiTask("prepare", "") {
		t.Fatal("task did not start")
	}
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("start blocked for %s", elapsed)
	}
	close(block)
	waitPiTask(t, host)
}

func waitPiTask(t *testing.T, host *server) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		host.pi.mu.Lock()
		done := host.pi.done
		host.pi.mu.Unlock()
		if done == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("PI background task did not finish")
}
