package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Only the compact builds set this pin. Offline builds run their bundled Office.
var officePackageSHA string

type officeDownload struct {
	sync.Mutex
	running     bool
	err         error
	done, total int64
}

func officePackageURL() string {
	return fmt.Sprintf("%s/releases/download/v%s/ACU-Office-%s-%s-%s.zip", updateRepository, appVersion, appVersion, runtime.GOOS, runtime.GOARCH)
}

func officeInstalled(dir string) bool {
	node := "node"
	if runtime.GOOS == "windows" {
		node += ".exe"
	}
	for _, name := range []string{"paseo.mjs", "bin/" + node, "node_modules/@getpaseo/server/dist/server/web-ui/index.html"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// Start at desktop launch and share the transfer across chat opens and account
// changes. Never charge the download against the daemon startup timeout.
func (host *server) prepareOffice(w http.ResponseWriter) bool {
	if officePackageSHA == "" || filepath.IsAbs(os.Getenv("ACU_OFFICE_DIR")) {
		return false
	}
	dir := officeDir()
	d := &host.officePackage
	d.Lock()
	defer d.Unlock()
	if dir != "" && officeInstalled(dir) {
		return false
	}
	if d.err != nil && w != nil {
		d.err = nil
		host.json(w, http.StatusServiceUnavailable, map[string]string{"error": "ACU 对话组件准备失败，请重试。其他功能可继续使用。"})
		return true
	}
	if !d.running {
		d.running = true
		d.done, d.total = 0, 0
		go func() {
			err := installOfficePackage(host.lifecycle, updateClient(6*time.Minute), updateDownloadSources(officePackageURL()), dir, officePackageSHA, func(done, total int64) {
				d.Lock()
				d.done, d.total = done, total
				d.Unlock()
			})
			if err != nil {
				log.Printf("ACU 对话组件: %v", err)
			}
			d.Lock()
			d.running, d.err = false, err
			d.Unlock()
		}()
	}
	if w != nil {
		host.json(w, http.StatusAccepted, map[string]any{"preparing": true, "downloaded": d.done, "total": d.total})
	}
	return true
}

func installOfficePackage(ctx context.Context, client *http.Client, sources []string, dir, digest string, progress func(int64, int64)) error {
	if !filepath.IsAbs(dir) || !digestPattern.MatchString(digest) {
		return errors.New("无效的对话组件目录或摘要")
	}
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	work, err := os.MkdirTemp(parent, ".stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	archive := filepath.Join(work, "office.zip")
	if err := downloadUpdatePackage(ctx, client, sources, archive, digest, progress); err != nil {
		return err
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, entry := range z.File {
		name := strings.TrimSuffix(entry.Name, "/")
		if !fs.ValidPath(name) || strings.Contains(name, `\`) || (!entry.Mode().IsRegular() && !entry.Mode().IsDir()) {
			return errors.New("对话组件包含不安全的文件")
		}
	}
	stage := filepath.Join(work, "office")
	if err := os.CopyFS(stage, &z.Reader); err != nil {
		return err
	}
	if !officeInstalled(stage) {
		return errors.New("对话组件不完整")
	}
	if err := os.Rename(stage, dir); err != nil && !officeInstalled(dir) {
		return err
	}
	return nil
}
