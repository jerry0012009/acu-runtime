package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Chrome allows 64 MiB towards the host and 1 MiB back. Companion's existing
// 28 MB review budget includes original images. Keep the reply below 1 MiB.
const tapnowRequestLimit = 32 << 20

const tapnowReviewForwardTimeout = 325 * time.Second

type tapnowCall struct {
	Path      string          `json:"path"`
	Body      json.RawMessage `json:"body,omitempty"`
	RequestID string          `json:"requestId,omitempty"`
	Session   string          `json:"session,omitempty"`
	VideoURL  string          `json:"videoUrl,omitempty"`
}

type tapnowResult struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
	Video   json.RawMessage   `json:"video,omitempty"`
}

type tapnowModelRequest struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Metadata struct {
		Purpose string `json:"acu_tapnow"`
	} `json:"metadata"`
}

func (call *tapnowCall) modelRequest() (tapnowModelRequest, bool) {
	var input tapnowModelRequest
	if call == nil || (call.Path != "/responses" && call.Path != "/chat/completions") {
		return input, false
	}
	err := json.Unmarshal(call.Body, &input)
	return input, err == nil && !input.Stream
}

func (input tapnowModelRequest) isReview() bool {
	return input.Metadata.Purpose == "" || input.Metadata.Purpose == "review_v1"
}

func (host *server) tapnowForward(w http.ResponseWriter, r *http.Request, msg tapnowNativeMessage, config *tapnowCredentialConfig, owner string) {
	fail := func() {
		host.json(w, 400, tapnowNativeReply{Error: "Runtime 未能完成本次请求，请检查连接和模型权限"})
	}
	call := msg.Call
	if call == nil || len(call.Body) > 28_000_000 || len(call.RequestID) > 200 || len(call.Session) > 200 {
		fail()
		return
	}
	model, validModel := call.modelRequest()
	timeout := 5 * time.Minute
	if validModel && model.isReview() {
		timeout = tapnowReviewForwardTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	result := &tapnowResult{}
	method := http.MethodPost
	switch call.Path {
	case "/private-acu/tapnow-capabilities":
		if len(call.Body) != 0 {
			fail()
			return
		}
		method = http.MethodGet
	case "/private-acu/creative-assist":
		var input struct {
			Mode string `json:"mode"`
		}
		if json.Unmarshal(call.Body, &input) != nil || input.Mode != "review" {
			fail()
			return
		}
	case "/responses", "/chat/completions":
		if !validModel {
			fail()
			return
		}
		team := call.Path == "/responses" && model.Model == "gpt-6.3-astra" && (model.Metadata.Purpose == "review_v1" || model.Metadata.Purpose == "feedback_v1")
		if !team && (model.Model != config.Settings.Model || (call.Path == "/responses") != (config.Settings.Protocol == "responses")) {
			fail()
			return
		}
	case "/video-frames":
		video, err := host.tapnowVideo(ctx, msg, config, owner)
		if err != nil || bytes.Contains(video, []byte(config.APIKey)) {
			fail()
			return
		}
		result.Status, result.Video = 200, video
	default:
		fail()
		return
	}
	if result.Video == nil {
		req, err := http.NewRequestWithContext(ctx, method, config.Settings.Base+call.Path, bytes.NewReader(call.Body))
		if err != nil || host.tapnowOwner() != owner {
			fail()
			return
		}
		req.Header.Set("Authorization", "Bearer "+config.APIKey)
		req.Header.Set("Content-Type", "application/json")
		if call.RequestID != "" {
			req.Header.Set("X-Client-Request-Id", call.RequestID)
		}
		if call.Session != "" {
			req.Header.Set("session-id", call.Session)
		}
		client := http.Client{Transport: host.cloudTransport, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect refused") }}
		res, err := client.Do(req)
		if err != nil {
			fail()
			return
		}
		defer res.Body.Close()
		result.Status = res.StatusCode
		result.Headers = map[string]string{}
		for _, key := range []string{"Content-Type", "X-Request-ID", "Request-ID", "X-New-Api-Request-ID", "X-ACU-TapNow-Review", "X-ACU-TapNow-Feedback"} {
			if value := res.Header.Get(key); value != "" && !strings.Contains(value, config.APIKey) {
				result.Headers[key] = value
			}
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, 900<<10+1))
		if len(body) > 900<<10 {
			host.json(w, http.StatusRequestEntityTooLarge, tapnowNativeReply{Error: tapnowReplyTooLarge})
			return
		}
		if err != nil || bytes.Contains(body, []byte(config.APIKey)) {
			fail()
			return
		}
		result.Body = string(body)
	}
	if host.tapnowOwner() != owner {
		fail()
		return
	}
	// The native frame includes the envelope, headers and JSON string escapes.
	// Send the exact bytes measured here, including at the frame limit.
	encoded, err := json.Marshal(tapnowNativeReply{OK: true, Result: result})
	if err != nil {
		fail()
		return
	}
	if len(encoded) > tapnowReplyLimit {
		host.json(w, http.StatusRequestEntityTooLarge, tapnowNativeReply{Error: tapnowReplyTooLarge})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(encoded)
}

// Preserve the independent video's existing native protocol. Only the pinned
// tool receives the audio credential, over stdin, never a command-line flag.
func (host *server) tapnowVideo(ctx context.Context, msg tapnowNativeMessage, config *tapnowCredentialConfig, owner string) (json.RawMessage, error) {
	invalid := errors.New("video unavailable")
	if len(msg.Call.VideoURL) > 8192 || (!strings.HasPrefix(msg.Call.VideoURL, "https://files.tapnow.media/") && !strings.HasPrefix(msg.Call.VideoURL, "https://files.tapnow.top/")) {
		return nil, invalid
	}
	if err := host.prepareVideoTools(ctx); err != nil {
		return nil, err
	}
	target, err := videoMCPPath()
	p, e := videoMCPRelease(runtime.GOOS, runtime.GOARCH)
	if err != nil || e != nil || !verifyVideoMCP(target, p.SHA256) || host.tapnowOwner() != owner {
		return nil, invalid
	}
	var frame bytes.Buffer
	if writeNativeFrame(&frame, map[string]any{"action": "video-frames", "version": msg.Version, "url": msg.Call.VideoURL, "audio": map[string]string{"baseUrl": config.Settings.Base, "apiKey": config.APIKey, "model": "gemini-3.5-flash-lite"}}) != nil {
		return nil, invalid
	}
	cmd := exec.CommandContext(ctx, target, msg.Origin)
	hideProcess(cmd)
	cmd.Stdin = &frame
	data, err := cmd.Output()
	if err != nil || len(data) < 4 || len(data) > 901<<10 || int(binary.LittleEndian.Uint32(data)) != len(data)-4 || !json.Valid(data[4:]) {
		return nil, invalid
	}
	return data[4:], nil
}
