package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const piVersion = "0.25.2"
const piReleaseURL = "https://github.com/vastsa/PI-Desktop/releases/download/v" + piVersion + "/"

func piPackage(platform, arch string) (agentPackage, error) {
	var name, digest string
	switch platform + "/" + arch {
	case "darwin/arm64":
		name, digest = "PI-Desktop-"+piVersion+"-arm64-mac.zip", "de48cad40927d9df9c0b0dc43a992959cc9efe2881076efb6bf279fd3d90beb5"
	case "darwin/amd64":
		name, digest = "PI-Desktop-"+piVersion+"-x64-mac.zip", "dfa39d166fd833aa0a68f2d695f7e441a282d9e42161640fedc63645d9e8736e"
	case "windows/amd64":
		name, digest = "PI-Desktop-Portable-"+piVersion+".zip", "19d4d1a3d84a4b9d01a58c20ce2711f5edbca1366c2788fd847e628d8e44de85"
	default:
		return agentPackage{}, errors.New("暂不支持在这台设备上自动安装 PI-Desktop")
	}
	return agentPackage{piReleaseURL + name, digest, name}, nil
}

func piMirrorURL(name string) string {
	return updateOSS + "pi-desktop/v" + piVersion + "/" + name
}

type piApp struct{ executable, core, plugins string }

func findPi(platform string, dirs ...string) piApp {
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		exe, resources, core := filepath.Join(dir, "PI-Desktop.exe"), filepath.Join(dir, "resources"), "pi-desktop-host-core.exe"
		if platform == "darwin" {
			exe, resources, core = filepath.Join(dir, "Contents", "MacOS", "PI-Desktop"), filepath.Join(dir, "Contents", "Resources"), "pi-desktop-host-core"
		}
		app := piApp{exe, filepath.Join(resources, "bin", core), filepath.Join(resources, "plugins")}
		if regularFile(exe) && regularFile(app.core) && regularFile(filepath.Join(resources, "app.asar")) {
			return app
		}
	}
	return piApp{}
}

// The digest identifies the bytes across all mirrors, even when their ETags differ.
func downloadPi(ctx context.Context, client *http.Client, source, target, digest string, progress func(int64, int64)) error {
	const limit = 220 << 20
	partial := target + ".partial"
	var offset int64
	if info, err := os.Lstat(partial); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("对话缓存路径无效")
		}
		if info.Size() < limit {
			offset = info.Size()
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "ACU-Runtime/"+appVersion)
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	total := res.ContentLength
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	switch res.StatusCode {
	case http.StatusOK:
		offset = 0
	case http.StatusPartialContent:
		var start, end int64
		n, _ := fmt.Sscanf(res.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total)
		if n != 3 || start != offset || end != total-1 || total <= offset {
			return errors.New("对话组件续传范围不符")
		}
		flags = os.O_APPEND | os.O_WRONLY
	case http.StatusRequestedRangeNotSatisfiable:
		os.Remove(partial)
		return errors.New("对话组件需要重新下载")
	default:
		return fmt.Errorf("下载失败（HTTP %d）", res.StatusCode)
	}
	if total > limit || total == 0 {
		return errors.New("对话组件大小无效")
	}
	f, err := os.OpenFile(partial, flags, 0600)
	if err != nil {
		return err
	}
	writer := &kernelDownloadWriter{writer: f, written: offset, total: total, progress: progress}
	n, err := io.Copy(writer, io.LimitReader(res.Body, limit-offset+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil || (total > 0 && n+offset < total) {
		return errors.New("对话组件下载中断")
	}
	if n+offset > limit || !verifiedAgentPackage(partial, digest) {
		os.Remove(partial)
		return errors.New("对话组件校验失败")
	}
	return os.Rename(partial, target)
}

func piInstaller(ctx context.Context, progress func(int64, int64)) (string, error) {
	pkg, err := piPackage(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}
	cache, err := agentPackageCache()
	if err != nil {
		return "", err
	}
	archive := filepath.Join(cache, pkg.Name)
	if !verifiedAgentPackage(archive, pkg.SHA256) {
		os.Remove(archive)
		sources := []string{piMirrorURL(pkg.Name), updateDownloadCDN + pkg.URL, updateFallbackProxy + pkg.URL, pkg.URL}
		for _, source := range sources {
			err = downloadPi(ctx, updateClient(10*time.Minute), source, archive, pkg.SHA256, progress)
			if err == nil || ctx.Err() != nil {
				break
			}
		}
		if err != nil {
			return "", errors.New("PI-Desktop 下载或校验未完成，请检查网络后重试")
		}
	}
	return archive, nil
}
