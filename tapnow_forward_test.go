package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func managedRequest(t *testing.T) (*server, tapnowNativeMessage) {
	t.Helper()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, t.TempDir())
	}
	host, msg := pairedHost(t)
	msg.Grant = managedReply(t, host, msg, true).Grant
	msg.Action = "commit"
	managedReply(t, host, msg, true)
	msg.Action = "request"
	return host, msg
}

func TestTapnowManagedVideoFirstUse(t *testing.T) {
	host, msg := managedRequest(t)
	prepared := 0
	host.videoToolPath = func(context.Context) (string, error) {
		prepared++
		return "", errors.New("isolated offline preparation")
	}
	msg.Call = &tapnowCall{Path: "/video-frames", VideoURL: "https://example.com/fixture.mov"}
	managedReply(t, host, msg, false)
	if prepared != 0 {
		t.Fatal("untrusted video triggered preparation")
	}
	msg.Call.VideoURL = "https://files.tapnow.media/fixture.mov"
	managedReply(t, host, msg, false)
	if prepared != 1 {
		t.Fatalf("first managed video attempted preparation %d times, want 1", prepared)
	}
}

func TestTapnowManagedVideoPackagedFirstUse(t *testing.T) {
	if os.Getenv("ACU_TAPNOW_VIDEO_SMOKE") != "1" {
		t.Skip("explicit verified video tool download only")
	}
	host, msg := managedRequest(t)
	target, err := videoMCPPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("expected clean tool directory")
	}
	// An invalid fragment makes the real tool reject the URL before any media
	// or audio request. Its own self-test then exercises decoding locally.
	msg.Call = &tapnowCall{Path: "/video-frames", VideoURL: "https://files.tapnow.media/fixture.mov#isolated"}
	reply := managedReply(t, host, msg, true)
	if reply.Result == nil || !bytes.Contains(reply.Result.Video, []byte("视频来源")) || host.videoPreparation.path != target {
		t.Fatal("first video did not reach the prepared native tool")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	data, err := exec.CommandContext(ctx, target, "--self-test").Output()
	var result struct {
		OK, LateFrame bool
		Frames        int
	}
	if err != nil || json.Unmarshal(data, &result) != nil || !result.OK || !result.LateFrame || result.Frames != 12 {
		t.Fatalf("video self-test failed: %v", err)
	}
	t.Logf("first request installed and invoked pinned tool, synthetic video frames=%d", result.Frames)
}

func TestTapnowManagedSerializedReplyBoundary(t *testing.T) {
	host, msg := managedRequest(t)
	service := httptest.NewUnstartedServer(host)
	host.host = service.Listener.Addr().String()
	service.Start()
	defer service.Close()
	root, err := (&tapnowState{}).directory()
	if err != nil {
		t.Fatal(err)
	}
	if err = writeTapnowPrivateJSON(filepath.Join(root, "native-session.json"), tapnowNativeSession{service.URL, host.tapnow.nativeToken, time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	msg.Call = &tapnowCall{Path: "/responses", Body: json.RawMessage(`{"model":"acu-auto"}`)}
	origin := msg.Origin
	msg.Origin = ""
	const limit = 1000 << 10
	header := strings.Repeat("&", 256)
	prefix := strings.Repeat(`<"\>`, 50000)
	encoded, err := json.Marshal(tapnowNativeReply{OK: true, Result: &tapnowResult{Status: 200, Headers: map[string]string{"X-Request-ID": header}, Body: prefix}})
	if err != nil {
		t.Fatal(err)
	}
	for _, delta := range []int{-1, 0, 1} {
		body := prefix + strings.Repeat("x", limit-len(encoded)+delta)
		if len(body) >= 900<<10 {
			t.Fatal("fixture must pass raw body limit")
		}
		host.cloudTransport = accountTransport(func(*http.Request) (*http.Response, error) {
			res := cloudFixture(body)
			res.Header.Set("X-Request-ID", header)
			return res, nil
		})
		var in, out bytes.Buffer
		if err = writeNativeFrame(&in, msg); err != nil {
			t.Fatal(err)
		}
		if err = runTapnowNative(origin, &in, &out); err != nil {
			t.Fatal(err)
		}
		frame, err := readBoundedFrame(&out, limit)
		var reply tapnowNativeReply
		if err != nil || json.Unmarshal(frame, &reply) != nil {
			t.Fatalf("bad frame for delta %d", delta)
		}
		if delta <= 0 {
			if !reply.OK || len(frame) != limit+delta || reply.Result.Body != body || reply.Result.Headers["X-Request-ID"] != header {
				t.Fatalf("truncated reply for delta %d", delta)
			}
		} else if reply.OK || reply.Result != nil || !strings.Contains(reply.Error, "过大") {
			t.Fatalf("expected explicit size error, got %q", reply.Error)
		}
		t.Logf("raw=%d serialized=%d returned=%d success=%t", len(body), limit+delta, len(frame), reply.OK)
	}
}
