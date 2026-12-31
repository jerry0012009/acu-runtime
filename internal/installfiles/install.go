package installfiles

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

func CopyAgentPackages(source, target string, names ...string) error {
	if !filepath.IsAbs(source) || !filepath.IsAbs(target) {
		return errors.New("离线安装包目录无效")
	}
	for _, name := range names {
		if name == "" {
			continue
		}
		if filepath.Base(name) != name {
			return errors.New("离线安装包文件名无效")
		}
		path := filepath.Join(source, name)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<30 {
			return fmt.Errorf("离线应用包无效: %s", name)
		}
		if err := Copy(path, filepath.Join(target, "agent-packages", name), 0600); err != nil {
			return fmt.Errorf("无法保存离线应用安装包: %w", err)
		}
	}
	return nil
}

func Copy(source, target string, mode os.FileMode) error {
	return copyWith(source, target, mode, Replace)
}

func copyWith(source, target string, mode os.FileMode, replace func(string, string) error) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	return write(input, target, mode, replace)
}

func write(input io.Reader, target string, mode os.FileMode, replace func(string, string) error) error {
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	output, err := os.CreateTemp(filepath.Dir(target), ".install-*")
	if err != nil {
		return err
	}
	defer os.Remove(output.Name())
	defer output.Close()
	if _, err := io.Copy(output, input); err != nil {
		return err
	}
	if err := output.Chmod(mode); err != nil {
		return err
	}
	if err := output.Close(); err != nil {
		return err
	}
	return replace(output.Name(), target)
}

// Install commits verified staged files without executing them from staging.
// Legacy Runtime invocations supply the notices from their embedded web files.
func Install(source, target, kernelName string, legacyNotices fs.FS) error {
	return InstallAndStart(source, target, kernelName, legacyNotices, Replace, nil)
}

// Only verified Setup may supply a process-aware replacement for executables.
// Backups remain available through the launch check. Restoring never stops processes.
func InstallAndStart(source, target, kernelName string, legacyNotices fs.FS, replaceExe func(string, string) error, start func() error) error {
	return InstallAndStartWithSidecars(source, target, kernelName, legacyNotices, replaceExe, start)
}

// InstallAndStartWithSidecars installs verified directories alongside the
// Runtime executable. Sidecars are replaced and rolled back with the core
// files so an update cannot leave a mixed Office runtime behind.
func InstallAndStartWithSidecars(source, target, kernelName string, legacyNotices fs.FS, replaceExe func(string, string) error, start func() error, sidecars ...string) error {
	if !filepath.IsAbs(target) || filepath.Clean(source) == filepath.Clean(target) {
		return errors.New("无效的安装目录")
	}
	for _, sidecar := range sidecars {
		if sidecar == "" || filepath.IsAbs(sidecar) || filepath.Clean(sidecar) != sidecar || filepath.Base(sidecar) != sidecar {
			return errors.New("无效的附带目录")
		}
	}
	const notice = "THIRD-PARTY-NOTICES.txt"
	files := []string{"ACU Runtime.exe", filepath.Join("kernel", kernelName), notice}
	backups := make([]string, len(files))
	sidecarBackups := make([]string, len(sidecars))
	sidecarTouched := make([]bool, len(sidecars))
	keepBackups := false
	defer func() {
		if !keepBackups {
			for _, name := range backups {
				if name != "" {
					_ = os.Remove(name)
				}
			}
			for _, name := range sidecarBackups {
				if name != "" {
					_ = os.RemoveAll(name)
				}
			}
		}
	}()
	restoreSidecars := func() []error {
		var errs []error
		for i := len(sidecars) - 1; i >= 0; i-- {
			if !sidecarTouched[i] {
				continue
			}
			targetPath := filepath.Join(target, sidecars[i])
			if err := os.RemoveAll(targetPath); err != nil {
				errs = append(errs, err)
			}
			if sidecarBackups[i] != "" {
				if err := os.Rename(sidecarBackups[i], targetPath); err != nil {
					errs = append(errs, err)
				}
			}
		}
		return errs
	}
	backupSidecars := func() error {
		for i, sidecar := range sidecars {
			sidecarTouched[i] = true
			targetPath := filepath.Join(target, sidecar)
			if _, err := os.Lstat(targetPath); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return err
			}
			backup, err := os.MkdirTemp(filepath.Dir(targetPath), ".acu-update-backup-sidecar-*")
			if err != nil {
				return err
			}
			if err := os.Remove(backup); err != nil {
				return err
			}
			if err := os.Rename(targetPath, backup); err != nil {
				return err
			}
			sidecarBackups[i] = backup
		}
		return nil
	}
	copySidecar := func(sidecar string) error {
		sourcePath := filepath.Join(source, sidecar)
		info, err := os.Lstat(sourcePath)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("附带目录不存在或无效: %s", sidecar)
		}
		return copyTree(sourcePath, filepath.Join(target, sidecar))
	}
	for i, name := range files {
		path := filepath.Join(target, name)
		if _, err := os.Stat(path); err == nil {
			backup, err := os.CreateTemp(filepath.Dir(path), ".acu-update-backup-*")
			if err != nil {
				return fmt.Errorf("无法创建现有安装的备份: %w", err)
			}
			backups[i] = backup.Name()
			backup.Close()
			if err := Copy(path, backups[i], 0600); err != nil {
				return fmt.Errorf("无法备份现有安装: %w", err)
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("无法检查现有安装: %w", err)
		}
	}
	modes := []os.FileMode{0755, 0755, 0644}
	copyFile := func(i int, name string) error {
		destination := filepath.Join(target, name)
		if name == notice && legacyNotices != nil {
			input, err := legacyNotices.Open("web/" + notice)
			if err != nil {
				return err
			}
			defer input.Close()
			return write(input, destination, modes[i], Replace)
		}
		if name == notice {
			return Copy(filepath.Join(source, name), destination, modes[i])
		}
		return copyWith(filepath.Join(source, name), destination, modes[i], replaceExe)
	}
	for i := 0; i <= len(files); i++ {
		var err error
		stage := "启动 Runtime"
		if i < len(files) {
			stage = "写入 " + files[i]
			err = copyFile(i, files[i])
		} else {
			if err = backupSidecars(); err == nil {
				for _, sidecar := range sidecars {
					if err = copySidecar(sidecar); err != nil {
						break
					}
				}
			}
			if err == nil && start != nil {
				err = start()
			}
		}
		if err != nil {
			var rollbackErrors []error
			// Restore only files already replaced, not the file still locked.
			for j := i - 1; j >= 0; j-- {
				path := filepath.Join(target, files[j])
				if backups[j] != "" {
					if restoreErr := Copy(backups[j], path, modes[j]); restoreErr != nil {
						rollbackErrors = append(rollbackErrors, restoreErr)
					}
				} else if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
					rollbackErrors = append(rollbackErrors, removeErr)
				}
			}
			rollbackErrors = append(rollbackErrors, restoreSidecars()...)
			if len(rollbackErrors) != 0 {
				keepBackups = true
				return fmt.Errorf("安装失败且无法完整恢复；请保留 .acu-update-backup-* 文件: %w", errors.Join(append([]error{err}, rollbackErrors...)...))
			}
			return fmt.Errorf("无法%s；已保留原安装。请检查文件占用和目录权限: %w", stage, err)
		}
	}
	return nil
}

func copyTree(source, target string) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		destination := target
		if relative != "." {
			destination = filepath.Join(target, relative)
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return errors.New("附带目录不能包含符号链接")
		}
		if entry.IsDir() {
			return os.MkdirAll(destination, 0700)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("附带目录包含不支持的文件: %s", relative)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		mode := info.Mode().Perm() | 0600
		return copyWith(path, destination, mode, Replace)
	})
}
