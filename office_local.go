package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// officeLocalProfile is intentionally independent of the ACU account, API Key,
// model and login ticket.  Those values control requests, not local history.
func officeLocalProfile(configDir string) string {
	return filepath.Join(configDir, "ACURuntime", "office-v1", "local")
}

func officePrepareLocalProfile(profile, base string) error {
	if err := os.MkdirAll(filepath.Join(profile, "work"), 0700); err != nil {
		return fmt.Errorf("创建本机对话目录失败: %w", err)
	}
	if err := officeMigrateLegacyPaseoDatabase(profile, base); err != nil {
		return fmt.Errorf("恢复旧版 Paseo 本机数据库失败: %w", err)
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == filepath.Base(profile) || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		legacyWork := filepath.Join(base, entry.Name(), "work")
		if _, err := os.Stat(legacyWork); err != nil {
			continue
		}
		// Keep the original account-scoped source intact. Copying only work
		// records avoids moving credentials, daemon config or runtime state.
		legacyDestination := filepath.Join(profile, "work", "legacy-"+entry.Name())
		if err := officeMergeWorktree(legacyWork, filepath.Join(profile, "work"), legacyDestination); err != nil {
			return fmt.Errorf("恢复旧版本机历史失败: %w", err)
		}
	}
	return nil
}

func officeMigrateLegacyPaseoDatabase(profile, base string) error {
	statePath := officePaseoMigrationStatePath(profile)
	var state officePaseoMigrationState
	stateData, stateErr := os.ReadFile(statePath)
	if stateErr == nil {
		if json.Unmarshal(stateData, &state) != nil || !filepath.IsAbs(state.Source) {
			return errors.New("旧版 Paseo 数据库迁移状态无效，请从历史来源重新选择")
		}
	} else if !errors.Is(stateErr, os.ErrNotExist) {
		return stateErr
	} else if _, err := os.Stat(filepath.Join(profile, "paseo.db")); err == nil {
		// A database created before this migration state was introduced is an
		// existing native profile, not an interrupted copy to be overwritten.
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	candidates := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == filepath.Base(profile) || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		candidate := filepath.Join(base, entry.Name(), "paseo.db")
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			candidates = append(candidates, filepath.Dir(candidate))
		}
	}
	// Several old account-scoped databases are ambiguous. Leave them intact
	// for the explicit recovery source instead of silently choosing one.
	if state.Source == "" && len(candidates) != 1 {
		return nil
	}
	legacy := state.Source
	if legacy == "" {
		legacy = candidates[0]
		state = officePaseoMigrationState{Source: legacy}
		stateData, err := json.Marshal(state)
		if err != nil {
			return err
		}
		temporary := statePath + ".tmp"
		if err := os.WriteFile(temporary, append(stateData, '\n'), 0600); err != nil {
			return err
		}
		if err := os.Rename(temporary, statePath); err != nil {
			_ = os.Remove(temporary)
			return err
		}
	}
	if info, err := os.Stat(legacy); err != nil || !info.IsDir() {
		if err == nil {
			err = errors.New("旧版 Paseo 数据库来源不是目录")
		}
		return err
	}
	for _, name := range []string{"paseo.db", "paseo.db-wal", "paseo.db-shm"} {
		if _, statErr := os.Stat(filepath.Join(legacy, name)); statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				continue
			}
			return statErr
		}
		destination := filepath.Join(profile, name)
		if _, err := os.Lstat(destination); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := officeCopyNoOverwrite(filepath.Join(legacy, name), destination); err != nil {
			return err
		}
	}
	// 0.23.2 still imports legacy agent JSON and workspace registry files on
	// startup. Preserve those inputs so Paseo performs its native migration.
	for _, name := range []string{"agents", "projects"} {
		source := filepath.Join(legacy, name)
		if _, statErr := os.Stat(source); statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				continue
			}
			return statErr
		}
		destination := filepath.Join(profile, name)
		if _, err := os.Lstat(destination); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := officeCopyNoOverwrite(source, destination); err != nil {
			return err
		}
	}
	if err := os.Remove(statePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func officeMergeWorktree(source, destination, fallback string) error {
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		dest := filepath.Join(destination, entry.Name())
		if _, statErr := os.Lstat(dest); statErr == nil {
			dest = filepath.Join(fallback, entry.Name())
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
		if _, statErr := os.Lstat(dest); statErr == nil {
			continue
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return err
		}
		if err := officeCopyNoOverwrite(filepath.Join(source, entry.Name()), dest); err != nil {
			return err
		}
	}
	return nil
}

type officeHistorySource struct {
	ID           string `json:"id"`
	Agent        string `json:"agent"`
	Title        string `json:"title,omitempty"`
	Directory    string `json:"directory"`
	UpdatedAt    string `json:"updatedAt,omitempty"`
	Records      int    `json:"records"`
	State        string `json:"state"` // available, empty, missing or authorization-required
	ReadOnly     bool   `json:"readOnly"`
	CanImport    bool   `json:"canImport"`
	Authorized   bool   `json:"authorized"`
	CanAuthorize bool   `json:"canAuthorize"`
	Origin       string `json:"origin"` // paseo, codex or claude
}

type officeHistoryView struct {
	Version int                   `json:"version"`
	Sources []officeHistorySource `json:"sources"`
}

type officeAgentAuthorization struct {
	Path         string    `json:"path"`
	AuthorizedAt time.Time `json:"authorizedAt"`
}

type officeAgentAuthorizations struct {
	Version int                                 `json:"version"`
	Agents  map[string]officeAgentAuthorization `json:"agents"`
}

type officePaseoMigrationState struct {
	Source string `json:"source"`
}

func officePaseoMigrationStatePath(profile string) string {
	return filepath.Join(profile, ".paseo-db-migration.json")
}

func officeAuthorizationPath(profile string) string {
	return filepath.Join(profile, "local-agent-authorizations.json")
}

func officeReadAuthorizations(profile string) officeAgentAuthorizations {
	result := officeAgentAuthorizations{Version: 1, Agents: map[string]officeAgentAuthorization{}}
	data, err := os.ReadFile(officeAuthorizationPath(profile))
	if err != nil || json.Unmarshal(data, &result) != nil || result.Agents == nil {
		result.Agents = map[string]officeAgentAuthorization{}
	}
	return result
}

func officeWriteAuthorization(profile, agent, directory string) error {
	if agent != "codex" && agent != "claude" {
		return errors.New("此 Agent 不支持本机历史授权")
	}
	if !filepath.IsAbs(directory) {
		return errors.New("本机 Agent 目录必须是绝对路径")
	}
	info, err := os.Stat(directory)
	if err != nil || !info.IsDir() {
		return errors.New("本机 Agent 目录不存在")
	}
	if err := os.MkdirAll(profile, 0700); err != nil {
		return err
	}
	state := officeReadAuthorizations(profile)
	state.Agents[agent] = officeAgentAuthorization{Path: filepath.Clean(directory), AuthorizedAt: time.Now().UTC()}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	temporary := officeAuthorizationPath(profile) + ".tmp"
	if err := os.WriteFile(temporary, append(data, '\n'), 0600); err != nil {
		return err
	}
	if err := os.Rename(temporary, officeAuthorizationPath(profile)); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func officeRevokeAuthorization(profile, agent string) error {
	if agent != "codex" && agent != "claude" {
		return errors.New("此 Agent 不支持本机历史授权")
	}
	state := officeReadAuthorizations(profile)
	delete(state.Agents, agent)
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(profile, 0700); err != nil {
		return err
	}
	temporary := officeAuthorizationPath(profile) + ".tmp"
	if err := os.WriteFile(temporary, append(data, '\n'), 0600); err != nil {
		return err
	}
	if err := os.Rename(temporary, officeAuthorizationPath(profile)); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func officeAgentConfigDirs(profile string) (codexHome, claudeConfig string) {
	codexHome = filepath.Join(profile, ".codex")
	claudeConfig = filepath.Join(profile, ".claude")
	for agent, authorization := range officeReadAuthorizations(profile).Agents {
		if info, err := os.Stat(authorization.Path); err != nil || !info.IsDir() {
			continue
		}
		switch agent {
		case "codex":
			codexHome = filepath.Clean(authorization.Path)
		case "claude":
			claudeConfig = filepath.Clean(authorization.Path)
		}
	}
	return codexHome, claudeConfig
}

func (host *server) officeLocalAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-ACU-Token") != host.token {
		host.json(w, http.StatusForbidden, map[string]string{"error": "invalid local session"})
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		host.json(w, http.StatusInternalServerError, map[string]string{"error": "无法读取本机用户目录"})
		return
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		host.json(w, http.StatusInternalServerError, map[string]string{"error": "无法读取本机配置目录"})
		return
	}
	profile := officeLocalProfile(configDir)
	view := officeDiscoverHistory(home, configDir, profile)
	if r.Method == http.MethodGet {
		w.Header().Set("Cache-Control", "no-store")
		host.json(w, http.StatusOK, view)
		return
	}
	var input struct {
		Action   string `json:"action"`
		SourceID string `json:"sourceId"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&input) != nil || input.Action == "" {
		host.json(w, http.StatusBadRequest, map[string]string{"error": "历史记录请求无效"})
		return
	}
	source, ok := officeFindHistorySource(view, input.SourceID)
	if !ok {
		host.json(w, http.StatusNotFound, map[string]string{"error": "本机历史来源不存在或已移动"})
		return
	}
	switch input.Action {
	case "authorize":
		if source.Agent != "codex" && source.Agent != "claude" {
			host.json(w, http.StatusBadRequest, map[string]string{"error": "Paseo 本机历史不需要额外授权"})
			return
		}
		if err := officeWriteAuthorization(profile, source.Agent, source.Directory); err != nil {
			host.json(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		// Provider discovery reads CODEX_HOME/CLAUDE_CONFIG_DIR at daemon
		// startup. Stop the old daemon so the next native UI load uses the
		// explicitly authorized external profile without copying its auth.
		host.office.close()
		host.json(w, http.StatusOK, map[string]any{"ok": true, "restart": true, "agent": source.Agent})
	case "revoke":
		if source.Agent != "codex" && source.Agent != "claude" {
			host.json(w, http.StatusBadRequest, map[string]string{"error": "此 Agent 不支持本机历史授权"})
			return
		}
		if err := officeRevokeAuthorization(profile, source.Agent); err != nil {
			host.json(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		host.office.close()
		host.json(w, http.StatusOK, map[string]any{"ok": true, "restart": true, "agent": source.Agent})
	case "import":
		if source.Agent == "codex" || source.Agent == "claude" {
			host.json(w, http.StatusConflict, map[string]any{"error": "已授权，请回到 Paseo 的原生“导入会话”列表选择具体会话", "authorized": source.Authorized})
			return
		}
		count, importErr := officeImportHistory(source, profile)
		if importErr != nil {
			host.json(w, http.StatusConflict, map[string]any{"error": importErr.Error(), "readOnly": source.ReadOnly})
			return
		}
		host.json(w, http.StatusOK, map[string]any{"ok": true, "imported": count, "source": source})
	default:
		host.json(w, http.StatusBadRequest, map[string]string{"error": "未知历史记录操作"})
	}
}

func officeHistoryID(agent, directory string) string {
	sum := sha256.Sum256([]byte("acu-runtime-history-v1\x00" + agent + "\x00" + filepath.Clean(directory)))
	return hex.EncodeToString(sum[:])[:24]
}

func officeHistoryRoots(home, configDir, profile string) []struct {
	agent, origin, directory string
	readOnly, canImport      bool
} {
	result := make([]struct {
		agent, origin, directory string
		readOnly, canImport      bool
	}, 0, 8)
	seen := map[string]bool{}
	add := func(agent, origin, directory string, readOnly, canImport bool) {
		directory = filepath.Clean(strings.TrimSpace(directory))
		if directory == "." || !filepath.IsAbs(directory) {
			return
		}
		key := strings.ToLower(agent + "\x00" + directory)
		if seen[key] {
			return
		}
		seen[key] = true
		result = append(result, struct {
			agent, origin, directory string
			readOnly, canImport      bool
		}{agent, origin, directory, readOnly, canImport})
	}

	// The Runtime profile is a native Paseo source. Legacy account-scoped
	// profiles remain discoverable without copying credentials or daemon state.
	add("paseo", "paseo", filepath.Join(profile, "work"), false, true)
	legacyBase := filepath.Join(configDir, "ACURuntime", "office-v1")
	if entries, err := os.ReadDir(legacyBase); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() || entry.Name() == filepath.Base(profile) || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			add("paseo", "paseo", filepath.Join(legacyBase, entry.Name(), "work"), false, true)
		}
	}

	authorizations := officeReadAuthorizations(profile)
	codex := strings.TrimSpace(os.Getenv("CODEX_HOME"))
	if codex == "" {
		codex = filepath.Join(home, ".codex")
	}
	add("codex", "codex", codex, true, false)
	if authorization, ok := authorizations.Agents["codex"]; ok {
		add("codex", "codex", authorization.Path, true, false)
	}
	claude := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR"))
	if claude == "" {
		claude = filepath.Join(home, ".claude")
	}
	add("claude", "claude", claude, true, false)
	if authorization, ok := authorizations.Agents["claude"]; ok {
		add("claude", "claude", authorization.Path, true, false)
	}
	return result
}

func officeHistorySourceView(agent, origin, directory string, readOnly, canImport, authorized bool) officeHistorySource {
	source := officeHistorySource{
		ID: officeHistoryID(agent, directory), Agent: agent, Directory: directory,
		ReadOnly: readOnly, CanImport: canImport, Authorized: authorized,
		CanAuthorize: (agent == "codex" || agent == "claude") && !authorized, Origin: origin,
		State: "missing",
	}
	if authorized {
		source.ReadOnly = false
		source.CanImport = true
	}
	if (agent == "codex" || agent == "claude") && !authorized {
		if info, err := os.Stat(directory); err == nil && info.IsDir() {
			source.State = "authorization-required"
			source.Title = filepath.Base(directory)
		}
		return source
	}
	info, err := os.Stat(directory)
	if err != nil {
		return source
	}
	if !info.IsDir() {
		source.State = "empty"
		return source
	}
	source.State = "empty"
	var latest time.Time
	var records int
	const maxEntries = 1200
	entries := 0
	_ = filepath.WalkDir(directory, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry == nil {
			return nil
		}
		if entry.IsDir() {
			if path != directory && strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		entries++
		if entries > maxEntries {
			return fs.SkipAll
		}
		name := strings.ToLower(entry.Name())
		if !officeHistoryFile(agent, name) {
			return nil
		}
		records++
		if stat, err := entry.Info(); err == nil && stat.ModTime().After(latest) {
			latest = stat.ModTime()
		}
		return nil
	})
	source.Records = records
	if records > 0 {
		source.State = "available"
	}
	if !latest.IsZero() {
		source.UpdatedAt = latest.UTC().Format(time.RFC3339)
	}
	if source.Title == "" {
		source.Title = filepath.Base(directory)
	}
	return source
}

func officeHistoryFile(agent, name string) bool {
	if name == "" || strings.HasPrefix(name, ".") {
		return false
	}
	switch name {
	case "auth.json", "config.json", "models.json", "settings.json", "state.json":
		return false
	}
	if agent == "paseo" {
		return strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".jsonl") || name == "config" || name == "session"
	}
	return strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".json") || strings.Contains(name, "session") || strings.Contains(name, "conversation") || strings.Contains(name, "transcript")
}

func officeDiscoverHistory(home, configDir, profile string) officeHistoryView {
	roots := officeHistoryRoots(home, configDir, profile)
	authorizations := officeReadAuthorizations(profile)
	view := officeHistoryView{Version: 1, Sources: make([]officeHistorySource, 0, len(roots))}
	for _, root := range roots {
		authorization, authorized := authorizations.Agents[root.agent]
		if authorized && filepath.Clean(authorization.Path) != filepath.Clean(root.directory) {
			authorized = false
		}
		view.Sources = append(view.Sources, officeHistorySourceView(root.agent, root.origin, root.directory, root.readOnly, root.canImport, authorized))
	}
	sort.SliceStable(view.Sources, func(i, j int) bool {
		if view.Sources[i].Origin != view.Sources[j].Origin {
			return view.Sources[i].Origin < view.Sources[j].Origin
		}
		return view.Sources[i].Directory < view.Sources[j].Directory
	})
	return view
}

func officeFindHistorySource(view officeHistoryView, id string) (officeHistorySource, bool) {
	for _, source := range view.Sources {
		if source.ID == id {
			return source, true
		}
	}
	return officeHistorySource{}, false
}

// Import only copies Paseo work records from a known legacy profile. It never
// copies .codex/.claude auth, daemon config, keys, or running-session state.
func officeImportHistory(source officeHistorySource, profile string) (int, error) {
	if !source.CanImport || source.ReadOnly {
		return 0, errors.New("此历史记录只支持查看，不能安全地原生续聊")
	}
	if filepath.Clean(source.Directory) == filepath.Clean(filepath.Join(profile, "work")) {
		return 0, nil
	}
	if source.Origin != "paseo" || !strings.HasSuffix(filepath.Clean(source.Directory), string(filepath.Separator)+"work") {
		return 0, errors.New("不支持导入此历史来源")
	}
	destination := filepath.Join(profile, "work")
	if err := os.MkdirAll(destination, 0700); err != nil {
		return 0, fmt.Errorf("创建本机历史目录失败: %w", err)
	}
	count := 0
	entries, err := os.ReadDir(source.Directory)
	if err != nil {
		return 0, err
	}
	for _, entry := range entries {
		sourcePath := filepath.Join(source.Directory, entry.Name())
		destPath := filepath.Join(destination, entry.Name())
		if _, err := os.Lstat(destPath); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return count, err
		}
		if err := officeCopyNoOverwrite(sourcePath, destPath); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func officeCopyNoOverwrite(source, destination string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("历史目录包含不支持的符号链接")
	}
	if _, err := os.Lstat(destination); err == nil {
		return os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Build beside the destination and publish only after every source entry
	// has copied successfully. An interrupted migration leaves the old source
	// intact and no destination that Paseo could mistake for a complete copy.
	stage, err := os.MkdirTemp(filepath.Dir(destination), ".office-copy-")
	if err != nil {
		return err
	}
	removeStage := true
	defer func() {
		if removeStage {
			_ = os.RemoveAll(stage)
		}
	}()
	staged := filepath.Join(stage, filepath.Base(destination))
	if info.IsDir() {
		if err := os.Mkdir(staged, 0700); err != nil {
			return err
		}
		entries, err := os.ReadDir(source)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := officeCopyNoOverwrite(filepath.Join(source, entry.Name()), filepath.Join(staged, entry.Name())); err != nil {
				return err
			}
		}
	} else if info.Mode().IsRegular() {
		input, err := os.Open(source)
		if err != nil {
			return err
		}
		output, err := os.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			_ = input.Close()
			return err
		}
		_, copyErr := io.Copy(output, input)
		closeOutputErr := output.Close()
		closeInputErr := input.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeOutputErr != nil {
			return closeOutputErr
		}
		if closeInputErr != nil {
			return closeInputErr
		}
	} else {
		return nil
	}
	if err := os.Rename(staged, destination); err != nil {
		return err
	}
	removeStage = false
	return nil
}

func officeHistoryJSON(view officeHistoryView) []byte {
	data, _ := json.Marshal(view)
	return append(data, '\n')
}
