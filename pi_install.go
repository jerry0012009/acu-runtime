package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Set from the actual platform artifact by the desktop release workflow.
var piDigest string

const piVersion = "0.25.2"

func piPackageName() string {
	return "PI-Chat-" + piVersion + "-" + runtime.GOOS + "-" + runtime.GOARCH + ".zip"
}

// The digest identifies the bytes across all mirrors, even when their ETags differ.
func downloadPi(ctx context.Context, client *http.Client, source, target, digest string, progress func(int64, int64)) error {
	const limit = 128 << 20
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
	if n+offset > limit || !verifyKernel(partial, digest) {
		os.Remove(partial)
		return errors.New("对话组件校验失败")
	}
	return os.Rename(partial, target)
}

func extractPi(file, dir string) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	remaining := uint64(384 << 20)
	for _, entry := range z.File {
		name := filepath.FromSlash(entry.Name)
		if !filepath.IsLocal(name) || !entry.Mode().IsRegular() || entry.UncompressedSize64 > remaining {
			return errors.New("对话组件包格式错误")
		}
		remaining -= entry.UncompressedSize64
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if strings.HasPrefix(entry.Name, "bin/") {
			mode = 0700
		}
		in, err := entry.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			in.Close()
			return err
		}
		_, err = io.Copy(out, in)
		in.Close()
		closeErr := out.Close()
		if err != nil || closeErr != nil {
			return errors.New("无法解压对话组件")
		}
	}
	return nil
}

func preparePi(ctx context.Context, progress func(int64, int64)) (string, error) {
	if dir := os.Getenv("ACU_PI_CHAT_DIR"); filepath.IsAbs(dir) {
		return dir, nil
	}
	if !digestPattern.MatchString(piDigest) {
		return "", errors.New("此构建未提供 PI-Desktop 组件")
	}
	cache, err := agentPackageCache()
	if err != nil {
		return "", err
	}
	name := piPackageName()
	archive := filepath.Join(cache, piDigest+".zip")
	if !verifyKernel(archive, piDigest) {
		os.Remove(archive)
		url := updateRepository + "/releases/download/v" + appVersion + "/" + name
		for _, source := range updateDownloadSources(url) {
			err = downloadPi(ctx, updateClient(5*time.Minute), source, archive, piDigest, progress)
			if err == nil || ctx.Err() != nil {
				break
			}
		}
		if err != nil {
			return "", errors.New("对话组件下载未完成，请检查网络后重试")
		}
	}
	// Extract only from a freshly verified archive. Never run a partially installed tree.
	dir, err := os.MkdirTemp(cache, "pi-*")
	if err != nil {
		return "", err
	}
	if err := extractPi(archive, dir); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}
