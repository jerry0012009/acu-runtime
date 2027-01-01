package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type updateDownloadTransport struct {
	t            *testing.T
	content      string
	calls        []string
	corruptCDN   bool
	corruptProxy bool
	corruptOSS   bool
	failGitHub   bool
}

func TestUpdateSwitchesMirrorWhenBodyStalls(t *testing.T) {
	const content = "a verified installer"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
	stalled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/stalled" {
			response.Header().Set("Content-Length", fmt.Sprint(len(content)))
			io.WriteString(response, content[:1])
			response.(http.Flusher).Flush()
			<-request.Context().Done()
			close(stalled)
			return
		}
		io.WriteString(response, content)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target := filepath.Join(t.TempDir(), "installer")
	var progress []int64
	err := downloadUpdatePackageWithStallTimeout(ctx, server.Client(), []string{server.URL + "/stalled", server.URL + "/healthy"}, target, digest, func(done, _ int64) {
		progress = append(progress, done)
	}, 400*time.Millisecond)
	if err != nil || !verifyKernel(target, digest) {
		t.Fatalf("fallback did not install verified package: %v", err)
	}
	select {
	case <-stalled:
	case <-ctx.Done():
		t.Fatal("stalled download was not canceled")
	}
	if len(progress) != 4 || progress[0] != 0 || progress[1] != 1 || progress[2] != 0 || progress[3] != int64(len(content)) {
		t.Fatalf("unexpected progress: %v", progress)
	}
}

func TestUpdateKeepsMirrorWhileBodyMakesProgress(t *testing.T) {
	const content = "a verified installer"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Content-Length", fmt.Sprint(len(content)))
		for _, chunk := range []string{content[:5], content[5:10], content[10:15], content[15:]} {
			if _, err := io.WriteString(response, chunk); err != nil {
				return
			}
			response.(http.Flusher).Flush()
			select {
			case <-request.Context().Done():
				return
			case <-time.After(150 * time.Millisecond):
			}
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target := filepath.Join(t.TempDir(), "installer")
	err := downloadUpdatePackageWithStallTimeout(ctx, server.Client(), []string{server.URL}, target, digest, nil, 350*time.Millisecond)
	if err != nil || !verifyKernel(target, digest) {
		t.Fatalf("a progressing download should complete: %v", err)
	}
}

func (transport *updateDownloadTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	transport.calls = append(transport.calls, request.URL.Host)
	deadline, ok := request.Context().Deadline()
	if !ok {
		transport.t.Fatal("download must be bounded")
	}
	remaining := time.Until(deadline)
	if request.URL.Host == "github.com" {
		if remaining < 150*time.Second || remaining > 4*time.Minute {
			transport.t.Fatalf("direct download deadline %s does not match the 180-second limit", remaining)
		}
	} else if remaining < 4*time.Minute {
		transport.t.Fatal("healthy mirror download must not be limited to 45 seconds")
	}
	body := transport.content
	if (transport.corruptOSS && request.URL.Host == "acu-runtime-releases.oss-cn-beijing.aliyuncs.com") ||
		(transport.corruptCDN && request.URL.Host == "cdn.gh-proxy.com") ||
		(transport.corruptProxy && request.URL.Host == "gh-proxy.com") {
		body = "corrupted mirror installer"
	}
	status := http.StatusOK
	if transport.failGitHub && request.URL.Host == "github.com" {
		status = http.StatusServiceUnavailable
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)),
		Header: make(http.Header), ContentLength: int64(len(body)), Request: request}, nil
}

func TestUpdatePrefersAcceleratedDownloadAndFallsBackOnDigestMismatch(t *testing.T) {
	for _, tc := range []struct {
		name         string
		corruptCDN   bool
		corruptProxy bool
		corruptOSS   bool
		failGitHub   bool
		want         string
	}{
		{name: "OSS", want: "acu-runtime-releases.oss-cn-beijing.aliyuncs.com"},
		{name: "GitHub fallback", corruptOSS: true, want: "acu-runtime-releases.oss-cn-beijing.aliyuncs.com,cdn.gh-proxy.com"},
		{name: "backup proxy", corruptOSS: true, corruptCDN: true, want: "acu-runtime-releases.oss-cn-beijing.aliyuncs.com,cdn.gh-proxy.com,gh-proxy.com"},
		{name: "GitHub fallback", corruptOSS: true, corruptCDN: true, corruptProxy: true, want: "acu-runtime-releases.oss-cn-beijing.aliyuncs.com,cdn.gh-proxy.com,gh-proxy.com,github.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := "official installer bytes"
			digest := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
			transport := &updateDownloadTransport{
				t: t, content: content, corruptOSS: tc.corruptOSS, corruptCDN: tc.corruptCDN, corruptProxy: tc.corruptProxy, failGitHub: tc.failGitHub,
			}
			client := &http.Client{Transport: transport}
			url := updateRepository + "/releases/download/v0.1.99/ACU-Runtime-0.1.99-windows-amd64-Setup.exe"
			target := filepath.Join(t.TempDir(), "setup.exe")
			if err := downloadUpdatePackage(context.Background(), client, updateDownloadSources(url), target, digest, nil); err != nil {
				t.Fatal(err)
			}
			if strings.Join(transport.calls, ",") != tc.want || !verifyKernel(target, digest) {
				t.Fatalf("download source order or verified output incorrect: %v", transport.calls)
			}
		})
	}
}

func TestUpdateCDNRedirectStaysScopedToRuntimeDownloads(t *testing.T) {
	official := updateRepository + "/releases/download/v0.1.134/ACU-Runtime-0.1.134-macos-arm64.app.zip"
	cdn := "https://cdn.gh-proxy.com/" + official
	moved := "https://cdn.gh-proxy.org/" + official
	for _, tc := range []struct {
		name, first, target string
		want                bool
	}{
		{"website CDN redirect", cdn, moved, true},
		{"release assets", official, "https://release-assets.githubusercontent.com/test", true},
		{"unrelated request", updateAPI, moved, false},
		{"unrelated mirror payload", "https://cdn.gh-proxy.com/https://example.com/package.zip", moved, false},
		{"untrusted host", cdn, "https://cdn.gh-proxy.org.example.com/update.zip", false},
		{"insecure scheme", cdn, "http://cdn.gh-proxy.org/update.zip", false},
		{"unexpected port", cdn, "https://cdn.gh-proxy.org:8443/update.zip", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := httptest.NewRequest(http.MethodGet, tc.first, nil)
			target := httptest.NewRequest(http.MethodGet, tc.target, nil)
			if err := updateClient(time.Second).CheckRedirect(target, []*http.Request{first}); (err == nil) != tc.want {
				t.Fatalf("redirect accepted=%v, want %v: %v", err == nil, tc.want, err)
			}
		})
	}
}

func TestUpdateFallbackChecksAndVerifiesDownloads(t *testing.T) {
	content := []byte("verified installer payload")
	digest := fmt.Sprintf("%x", sha256.Sum256(content))
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/offline":
			http.Error(w, "unavailable", 503)
		case "/release":
			json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.1.18", "assets": []any{map[string]any{"name": "ACU-Runtime-0.1.18-windows-amd64-Setup.exe", "browser_download_url": updateRepository + "/releases/download/v0.1.18/ACU-Runtime-0.1.18-windows-amd64-Setup.exe", "digest": "sha256:" + digest, "size": len(content)}}})
		case "/corrupt":
			w.Write([]byte("not the installer"))
		case "/package":
			w.Write(content)
		}
	}))
	defer server.Close()
	release, err := checkUpdateWithFallback(context.Background(), server.Client(), []string{server.URL + "/offline", server.URL + "/release"}, "0.1.17", "windows", "amd64")
	if err != nil || release == nil || release.Version != "0.1.18" {
		t.Fatalf("fallback check: %#v %v", release, err)
	}
	target := filepath.Join(t.TempDir(), "installer.exe")
	err = downloadUpdatePackage(context.Background(), server.Client(), []string{server.URL + "/offline", server.URL + "/corrupt", server.URL + "/package"}, target, digest, nil)
	if err != nil || !verifyKernel(target, digest) {
		t.Fatalf("fallback download not verified: %v", err)
	}
	if strings.Join(calls, ",") != "/offline,/release,/offline,/corrupt,/package" {
		t.Fatalf("unexpected fallback order: %v", calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := downloadUpdatePackage(ctx, server.Client(), []string{server.URL + "/package"}, target, digest, nil); err == nil {
		t.Fatal("cancelled update continued")
	}
}

func TestNewerVersion(t *testing.T) {
	for _, test := range []struct {
		candidate, current string
		want               bool
	}{
		{"0.1.15", "0.1.14", true}, {"v0.2.0", "0.1.99", true}, {"0.1.14", "0.1.14", false},
		{"0.1.13", "0.1.14", false}, {"v0.1.15-rc1", "0.1.14", false}, {"latest", "0.1.14", false},
	} {
		if got := newerVersion(test.candidate, test.current); got != test.want {
			t.Errorf("newerVersion(%q, %q) = %v", test.candidate, test.current, got)
		}
	}
}

func TestCheckUpdateSelectsExactPlatformInstallerAndDigest(t *testing.T) {
	name := "ACU-Runtime-0.1.15-windows-amd64-Setup.exe"
	digest := strings.Repeat("a", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.1.15", "assets": []any{map[string]any{
			"name": name, "browser_download_url": updateRepository + "/releases/download/v0.1.15/" + name, "digest": "sha256:" + digest, "size": 640 << 20,
		}}})
	}))
	defer server.Close()
	release, err := checkUpdate(context.Background(), server.Client(), server.URL, "0.1.14", "windows", "amd64")
	if err != nil || release == nil || release.Version != "0.1.15" || release.SHA256 != digest {
		t.Fatalf("update was not accepted: %#v %v", release, err)
	}
}

func TestMacUpdateCanOfferVerifiedDMGWithoutZIP(t *testing.T) {
	const prefix = "ACU-Runtime-0.1.154-macos-"
	base := updateRepository + "/releases/download/v0.1.154/"
	digest := strings.Repeat("a", 64)
	for _, arch := range []string{"arm64", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			name := prefix + arch + ".dmg"
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assets := []map[string]any{
					{"name": prefix + arch + ".app.zip", "browser_download_url": base + prefix + arch + ".app.zip", "size": 10},
					{"name": name, "browser_download_url": base + name, "digest": "sha256:" + digest, "size": 10},
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.1.154", "assets": assets})
			}))
			defer s.Close()
			got, err := checkUpdate(context.Background(), s.Client(), s.URL, "0.1.150", "darwin", arch)
			if err != nil || got == nil || got.URL != "" || got.DMGURL != base+name || got.DMGSHA != digest {
				t.Fatalf("unexpected manual fallback: %+v, %v", got, err)
			}
		})
	}
}

func TestCheckUpdateRejectsUntrustedOrUnsupportedReleaseAssets(t *testing.T) {
	for _, asset := range []map[string]any{
		{"name": "ACU-Runtime-0.1.15-windows-amd64-Setup.exe", "browser_download_url": "https://attacker.invalid/update.exe", "digest": "sha256:" + strings.Repeat("a", 64), "size": 10},
		{"name": "ACU-Runtime-0.1.15-windows-amd64-Setup.exe", "browser_download_url": updateRepository + "/releases/download/v0.1.15/ACU-Runtime-0.1.15-windows-amd64-Setup.exe", "digest": "", "size": 10},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.1.15", "assets": []any{asset}})
		}))
		if _, err := checkUpdate(context.Background(), server.Client(), server.URL, "0.1.14", "windows", "amd64"); err == nil {
			t.Fatal("untrusted release asset accepted")
		}
		server.Close()
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.1.15", "prerelease": true})
	}))
	defer server.Close()
	if _, err := checkUpdate(context.Background(), server.Client(), server.URL, "0.1.14", "windows", "amd64"); err == nil {
		t.Fatal("prerelease accepted")
	}
}

func TestCheckUpdateReportsCurrentAndUnsupportedPlatforms(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.1.14"})
	}))
	defer server.Close()
	if release, err := checkUpdate(context.Background(), server.Client(), server.URL, appVersion, "windows", "amd64"); err != nil || release != nil {
		t.Fatalf("current release check: %#v %v", release, err)
	}
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.1.15", "assets": []any{}})
	}))
	defer server.Close()
	if _, err := checkUpdate(context.Background(), server.Client(), server.URL, "0.1.14", "darwin", "arm64"); err == nil {
		t.Fatal("missing platform installer reported as available")
	}
}

func TestUpdateSupportMatchesNativeDesktopPlatforms(t *testing.T) {
	state := updateState{}
	if state.snapshot(true).Supported != updatePlatformSupported(runtime.GOOS, runtime.GOARCH) {
		t.Fatal("application update support does not match the platform")
	}
	if state.snapshot(false).Supported {
		t.Fatal("web mode must not offer application updates")
	}
}

func TestParseWindowsSystemProxy(t *testing.T) {
	for _, test := range []struct{ value, scheme, want string }{
		{"127.0.0.1:7897", "https", "http://127.0.0.1:7897"},
		{"http=localhost:8000;https=localhost:9000", "https", "http://localhost:9000"},
		{"http=localhost:8000", "https", ""},
		{"file:///bad", "https", ""},
		{"", "https", ""},
	} {
		got := parseSystemProxy(test.value, test.scheme)
		text := ""
		if got != nil {
			text = got.String()
		}
		if text != test.want {
			t.Fatalf("parseSystemProxy(%q): %q, want %q", test.value, text, test.want)
		}
	}
}
