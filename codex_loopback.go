package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const codexLoopbackEnv = "# ACU Runtime: direct connections to this computer only\nNO_PROXY=\"${NO_PROXY},${no_proxy},127.0.0.1,::1,localhost\"\n"

// Magpie diagnoses the proxy from the login environment, which does not
// include Codex's own .env. Keep its diagnosis intact and fix only the
// confirmed local case, without changing the system proxy or app lifecycle.
func (host *server) fixCodexLoopback(ctx context.Context, a setupAgent) {
	var settings struct{ Gateway string }
	if host.kernel.exchange(ctx, http.MethodGet, "/api/settings", nil, &settings) != nil {
		return
	}
	u, err := url.Parse(settings.Gateway)
	if err != nil || u.Scheme != "http" || (u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") ||
		!strings.HasPrefix(a.Drift.Detail, "Codex sends its requests for magpie ("+u.Host+") through the proxy at ") {
		return
	}
	dir := codexConfigDirectory()
	path := a.Path
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Base(path), "config.toml") {
		return
	}
	local, err := os.Stat(dir)
	actual, pathErr := os.Stat(filepath.Dir(path))
	if err != nil || pathErr != nil || !os.SameFile(local, actual) {
		return
	}
	config, err := readNetworkFile(path, 4<<20)
	var policy struct {
		Profile  string `toml:"profile"`
		Features struct {
			RespectSystemProxy bool `toml:"respect_system_proxy"`
		}
	}
	if err == nil && toml.Unmarshal(config, &policy) == nil && policy.Profile == "" && !policy.Features.RespectSystemProxy {
		// An optional compatibility adjustment cannot veto native setup.
		_ = appendCodexLoopbackEnv(filepath.Join(dir, ".env"))
	}
}

func appendCodexLoopbackEnv(path string) error {
	before, err := readNetworkFile(path, 256<<10)
	if errors.Is(err, os.ErrNotExist) {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = f.WriteString(codexLoopbackEnv)
		return errors.Join(err, f.Close())
	}
	if err != nil || bytes.Contains(before, []byte("# ACU Runtime: direct connections to this computer only")) {
		return err
	}
	after := append(bytes.Clone(before), '\n')
	return writeNetworkFile(path, append(after, codexLoopbackEnv...), before)
}
