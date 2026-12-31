package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMacUpdateStartupWithIndependentOlderKernel(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"name":"magpie","version":"0.1.1","pid":42}`)
	}))
	defer gateway.Close()
	t.Setenv("MAGPIE_ADDR", gateway.Listener.Addr().String())
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/runtime/status" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"pid":123,"desktop":true,"ready":true,"version":"0.1.154","update":{"kernel":"v0.1.5066"}}`)
	}))
	defer control.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := waitUpdatedMac(ctx, control.Listener.Addr().String(), 123, "0.1.154", "v0.1.5066"); err != nil {
		t.Fatal(err)
	}
	wrongPID, stop := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer stop()
	if err := waitUpdatedMac(wrongPID, control.Listener.Addr().String(), 124, "0.1.154", "v0.1.5066"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("accepted an unrelated Runtime process: %v", err)
	}
}

func TestMacUpdateProxyRespectsSettings(t *testing.T) {
	for _, tt := range []struct {
		host, address string
		enabled, want bool
	}{
		{"api.github.com", "http://127.0.0.1:7890", true, true},
		{"cdn.gh-proxy.com", "socks5://127.0.0.1:7891", true, true},
		{"release-assets.githubusercontent.com", "http://127.0.0.1:7890", true, false},
		{"localhost", "http://127.0.0.1:7890", true, false},
		{"api.github.com", "http://127.0.0.1:7890", false, false},
		{"api.github.com", "not-a-valid-proxy", true, false},
	} {
		if got := macUpdateProxy(tt.host, tt.address, []string{"*.githubusercontent.com"}, tt.enabled); (got != nil) != tt.want {
			t.Errorf("host %s, proxy %s: got %v", tt.host, tt.address, got)
		}
	}
}

func TestMacManualInstallerDownloadsVerifiedDMGWithoutQuitting(t *testing.T) {
	const payload = "verified disk image fixture"
	server := &server{quitRequests: make(chan struct{}, 1)}
	root := t.TempDir()
	transport := &updateDownloadTransport{t: t, content: payload, corruptOSS: true}
	release := &updateRelease{Version: "0.1.151", DMGURL: updateRepository + "/releases/download/v0.1.151/ACU-Runtime-0.1.151-macos-" + runtime.GOARCH + ".dmg", DMGSHA: fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))}
	err := server.prepareMacInstaller(context.Background(), release, []string{filepath.Join(root, "unavailable"), root}, &http.Client{Transport: transport}, func(_ context.Context, path string) error {
		if !strings.HasSuffix(path, ".dmg") || !verifyKernel(path, release.DMGSHA) {
			t.Fatal("unverified installer handed to Finder")
		}
		return errors.New("fixture: no Finder session")
	})
	if err != nil || server.update.view.Phase != "manual" || !strings.Contains(server.update.view.Message, server.update.manualFile) || len(server.quitRequests) != 0 || len(transport.calls) != 2 {
		t.Fatalf("manual fallback should preserve the running application: %v, %+v, %v", err, server.update.view, transport.calls)
	}
}

func TestMacUpdateArchiveRejectsUnsafePathsAndLinks(t *testing.T) {
	for _, name := range []string{"../escape", "/absolute", "Other.app/Contents/file", "ACU Runtime.app/../escape", "ACU Runtime.app/link"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			root, err := filepath.EvalSymlinks(root)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "update.zip")
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			writer := zip.NewWriter(f)
			header := &zip.FileHeader{Name: name}
			header.SetMode(0600)
			if name == "ACU Runtime.app/link" {
				header.SetMode(os.ModeSymlink | 0700)
			}
			item, err := writer.CreateHeader(header)
			if err != nil {
				t.Fatal(err)
			}
			item.Write([]byte("bad"))
			writer.Close()
			f.Close()
			if extractMacUpdate(context.Background(), path, filepath.Join(root, "unpacked")) == nil {
				t.Fatal("unsafe archive extracted")
			}
		})
	}
}

func TestMacUpdateArchiveLimits(t *testing.T) {
	packageFile := func(size uint64) *zip.File {
		file := &zip.File{FileHeader: zip.FileHeader{Name: "ACU Runtime.app/Contents/Resources/office/node_modules/file", UncompressedSize64: size}}
		file.SetMode(0600)
		return file
	}
	fullBundle := slices.Repeat([]*zip.File{packageFile(512 << 20)}, 4)
	largeTree := slices.Repeat([]*zip.File{packageFile(0)}, 100_000)
	for _, test := range []struct {
		name  string
		files []*zip.File
		ok    bool
	}{
		{"2 GiB bundle", fullBundle, true},
		{"bundle too large", append(fullBundle, packageFile(1)), false},
		{"file too large", []*zip.File{packageFile((512 << 20) + 1)}, false},
		{"100000 entries", largeTree, true},
		{"too many entries", append(largeTree, packageFile(0)), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := validateMacUpdateArchive(test.files); (err == nil) != test.ok {
				t.Fatalf("validateMacUpdateArchive() = %v, want accepted: %t", err, test.ok)
			}
		})
	}
}

func TestMacUpdateHelperProcess(t *testing.T) {
	if path := os.Getenv("ACU_MAC_UPDATE_HELPER_PLAN"); path != "" {
		launch := launchUpdatedMac
		if os.Getenv("ACU_MAC_UPDATE_FAIL_START") == "1" {
			launch = func(context.Context, string, string, string) (*os.Process, error) {
				return nil, errors.New("fixture launch failure")
			}
		}
		err := applyMacUpdateWith(path, launch, func(string) {}, func(path string) {
			if _, err := os.Stat(filepath.Join(path, "Contents/Info.plist")); err != nil {
				t.Errorf("verified candidate not retained for Finder: %v", err)
			}
		})
		if err != nil && os.Getenv("ACU_MAC_UPDATE_FAIL_START") != "1" {
			t.Fatal(err)
		}
	}
}

func TestMacNativeUpdateHandoffAndRollback(t *testing.T) {
	archive := os.Getenv("ACU_MAC_UPDATE_ARCHIVE")
	if archive == "" {
		t.Skip("native update archive required")
	}
	version := appVersion
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "HERMES_HOME"} {
				p := filepath.Join(root, key)
				os.MkdirAll(p, 0700)
				t.Setenv(key, p)
			}
			// Reserve an isolated gateway address; no real user's kernel is contacted.
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			address := listener.Addr().String()
			listener.Close()
			t.Setenv("MAGPIE_ADDR", address)
			target := filepath.Join(root, "ACU Runtime.app")
			workspace, err := os.MkdirTemp(root, ".acu-runtime-update-")
			if err != nil {
				t.Fatal(err)
			}
			stage := filepath.Join(workspace, "unpacked", "ACU Runtime.app")
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			if err = extractMacUpdate(ctx, archive, filepath.Dir(stage)); err != nil {
				t.Fatal(err)
			}
			kernel, err := validateMacBundle(ctx, stage, version)
			if err != nil {
				t.Fatal(err)
			}
			if err := exec.CommandContext(ctx, "/usr/bin/ditto", stage, target).Run(); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(root, "CODEX_HOME", "config.toml")
			os.WriteFile(config, []byte("[mcp_servers.preserved]\ncommand = \"preserve-user-model-and-mcp\"\n"), 0600)
			// Fail only the new application's startup, after signature verification.
			// The helper itself still runs independently and restores the old bundle.
			t.Setenv("ACU_KERNEL_PATH", "")
			if fail {
				t.Setenv("ACU_MAC_UPDATE_FAIL_START", "1")
			}
			old := exec.Command("/bin/sleep", "120")
			if err = old.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { old.Process.Kill(); old.Wait() }()
			info, _ := os.Stat(target)
			stat := info.Sys().(*syscall.Stat_t)
			plan := macUpdatePlan{Target: target, Version: version, KernelVersion: kernel, PID: old.Process.Pid, ProcessStamp: macProcessStamp(old.Process.Pid), Device: uint64(stat.Dev), Inode: stat.Ino}
			raw, _ := json.Marshal(plan)
			path := filepath.Join(workspace, "plan.json")
			os.WriteFile(path, raw, 0600)
			helper := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMacUpdateHelperProcess$")
			helper.Env = append(os.Environ(), "ACU_MAC_UPDATE_HELPER_PLAN="+path)
			if !fail {
				binary := filepath.Join(workspace, "update-helper")
				if err = copyInstalledFile(filepath.Join(target, "Contents/MacOS/ACU Runtime"), binary, 0700); err != nil {
					t.Fatal(err)
				}
				helper = exec.CommandContext(ctx, binary, "--apply-mac-update", path)
			}
			log, err := os.Create(filepath.Join(root, "helper.log"))
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			helper.Stdout = log
			helper.Stderr = log
			if err = helper.Start(); err != nil {
				t.Fatal(err)
			}
			for {
				if _, err = os.Stat(filepath.Join(workspace, "helper-ready")); err == nil {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("helper never ready")
				case <-time.After(100 * time.Millisecond):
				}
			}
			// The old bundle must remain untouched while its process is still active.
			if _, err = os.Stat(filepath.Join(workspace, "previous.app")); !os.IsNotExist(err) {
				t.Fatal("replacement began before process exit")
			}
			old.Process.Kill()
			old.Wait()
			err = helper.Wait()
			if !fail && err != nil {
				data, _ := os.ReadFile(filepath.Join(root, "helper.log"))
				t.Fatalf("helper failed: %v %s", err, data)
			}
			raw, err = os.ReadFile(filepath.Join(workspace, "result.json"))
			if err != nil {
				data, _ := os.ReadFile(filepath.Join(root, "helper.log"))
				t.Fatalf("missing result: %v %s", err, data)
			}
			var result struct {
				Status string `json:"status"`
				PID    int    `json:"pid"`
			}
			json.Unmarshal(raw, &result)
			if fail {
				if result.Status != "rolled_back" {
					t.Fatal(string(raw))
				}
			} else {
				if result.Status != "completed" || result.PID <= 1 {
					t.Fatal(string(raw))
				}
				p, _ := os.FindProcess(result.PID)
				stamp := macProcessStamp(result.PID)
				serving, probeErr := readServingKernel(ctx)
				if err = p.Signal(syscall.SIGTERM); err != nil {
					t.Fatal(err)
				}
				deadline := time.Now().Add(20 * time.Second)
				for macProcessStamp(result.PID) == stamp && time.Now().Before(deadline) {
					time.Sleep(100 * time.Millisecond)
				}
				if macProcessStamp(result.PID) == stamp {
					t.Fatal("updated Runtime did not finish shutdown")
				}
				if probeErr == nil && serving.PID > 1 {
					kernelStamp := macProcessStamp(int(serving.PID))
					if kernelStamp != "" {
						kernelProcess, _ := os.FindProcess(int(serving.PID))
						_ = kernelProcess.Signal(syscall.SIGTERM)
						for macProcessStamp(int(serving.PID)) == kernelStamp && time.Now().Before(deadline) {
							time.Sleep(100 * time.Millisecond)
						}
						if macProcessStamp(int(serving.PID)) == kernelStamp {
							t.Fatal("isolated kernel did not finish shutdown")
						}
					}
				}
			}
			if _, err = validateMacBundle(ctx, target, version); err != nil {
				t.Fatal("installed/restored bundle invalid", err)
			}
			if data, err := os.ReadFile(config); err != nil || !strings.Contains(string(data), "preserve-user-model-and-mcp") {
				t.Fatal("user configuration changed")
			}
		})
	}
}
