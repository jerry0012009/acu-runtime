package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOfficePackageVerifiedBeforeActivation(t *testing.T) {
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for _, name := range []string{"paseo.mjs", "bin/node", "bin/node.exe", "node_modules/@getpaseo/server/dist/server/web-ui/index.html"} {
		header := &zip.FileHeader{Name: name}
		header.SetMode(0755)
		if _, err := z.CreateHeader(header); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "office")
	sources := updateDownloadSources(officePackageURL())
	want := updateOSS + "acu-runtime/v" + appVersion + "/ACU-Office-" + appVersion + "-" + runtime.GOOS + "-" + runtime.GOARCH + ".zip"
	if sources[0] != want {
		t.Fatalf("expected Beijing OSS first, got %v", sources)
	}
	transport := &updateDownloadTransport{t: t, content: data.String(), corruptOSS: true}
	client := &http.Client{Transport: transport}
	digest := fmt.Sprintf("%x", sha256.Sum256(data.Bytes()))
	if err := installOfficePackage(t.Context(), client, sources[:1], dir, digest, nil); err == nil {
		t.Fatal("accepted corrupt package")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("corrupt package published to cache")
	}
	transport.calls = nil
	if err := installOfficePackage(t.Context(), client, sources, dir, digest, nil); err != nil {
		t.Fatal(err)
	}
	if !officeInstalled(dir) || strings.Join(transport.calls, ",") != "acu-runtime-releases.oss-cn-beijing.aliyuncs.com,cdn.gh-proxy.com" {
		t.Fatalf("unexpected fallback: %v", transport.calls)
	}
}

func TestOfficeReleasePackage(t *testing.T) {
	archive := os.Getenv("ACU_OFFICE_ARCHIVE")
	if archive == "" {
		t.Skip("requires staged native Office archive")
	}
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", h.Sum(nil))
	if path := os.Getenv("ACU_COMPACT_APP"); path != "" {
		exe, err := os.ReadFile(path)
		if err != nil || !bytes.Contains(exe, []byte(digest)) || filepath.Base(archive) != filepath.Base(officePackageURL()) {
			t.Fatalf("Office package does not match compact desktop: %v", err)
		}
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, archive) }))
	defer s.Close()
	dir := filepath.Join(t.TempDir(), "office")
	if err := installOfficePackage(t.Context(), s.Client(), []string{s.URL}, dir, digest, nil); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ACU_OFFICE_DIR", dir)
	t.Setenv("ACU_OFFICE_NATIVE_FIXTURE", "1")
	t.Run("native", TestOfficeNativeBridge)
}
