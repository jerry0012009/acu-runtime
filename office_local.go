package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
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

type officePaseoMigrationState struct {
	Source string `json:"source"`
}

func officePaseoMigrationStatePath(profile string) string {
	return filepath.Join(profile, ".paseo-db-migration.json")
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
