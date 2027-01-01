package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func officeDefaultWorkspace(home string) string {
	if override := strings.TrimSpace(os.Getenv("ACU_DEFAULT_WORKSPACE")); override != "" && filepath.IsAbs(override) {
		return override
	}
	for _, name := range []string{"Documents", "文档"} {
		candidate := filepath.Join(home, name)
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return filepath.Join(candidate, "ACU对话")
		}
	}
	return filepath.Join(home, "ACU")
}

func officeProfileDirectories(root, home string) (string, error) {
	workspace := officeDefaultWorkspace(home)
	for _, dir := range []string{
		root,
		filepath.Join(root, ".codex"),
		filepath.Join(root, ".claude"),
		filepath.Join(root, ".pi"),
		filepath.Join(root, "work"),
		workspace,
	} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", fmt.Errorf("创建 ACU 对话目录失败 %q: %w", dir, err)
		}
	}
	return workspace, nil
}

func officeWriteIfMissing(path string, data []byte, mode os.FileMode) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, mode); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return err
	}
	return nil
}

func officeSyncCodexProfile(root, gateway string) error {
	if gateway == "" {
		return nil
	}
	config := fmt.Sprintf("model_provider = \"acu-runtime\"\n\n[model_providers.acu-runtime]\nname = \"ACU Runtime\"\nbase_url = \"%s\"\nwire_api = \"responses\"\nenv_key = \"OPENAI_API_KEY\"\n", gateway)
	configPath := filepath.Join(root, ".codex", "config.toml")
	if data, err := os.ReadFile(configPath); err == nil {
		if strings.Contains(string(data), `model_provider = "acu-runtime"`) {
			if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
				return fmt.Errorf("同步 Codex 配置失败: %w", err)
			}
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if err := officeWriteIfMissing(configPath, []byte(config), 0600); err != nil {
			return fmt.Errorf("同步 Codex 配置失败: %w", err)
		}
	} else {
		return fmt.Errorf("读取 Codex 配置失败: %w", err)
	}
	auth := []byte(`{"OPENAI_API_KEY":"magpie-pi-desktop"}` + "\n")
	if err := officeWriteIfMissing(filepath.Join(root, ".codex", "auth.json"), auth, 0600); err != nil {
		return fmt.Errorf("同步 Codex 凭据失败: %w", err)
	}
	return nil
}

func officeSyncPiProfile(root, gateway string, models []string) error {
	if gateway == "" || len(models) == 0 {
		return nil
	}
	modelsPath := filepath.Join(root, ".pi", "models.json")
	catalog := map[string]any{}
	if data, err := os.ReadFile(modelsPath); err == nil {
		if json.Unmarshal(data, &catalog) != nil {
			catalog = map[string]any{}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	providers, _ := catalog["providers"].(map[string]any)
	if providers == nil {
		providers = map[string]any{}
		catalog["providers"] = providers
	}
	entries := make([]map[string]any, 0, len(models))
	for _, model := range models {
		id := model
		if provider, value, ok := strings.Cut(model, "/"); ok && provider == "acu-runtime" {
			id = value
		}
		entries = append(entries, map[string]any{
			"id": id, "name": id, "api": "openai-responses", "provider": "acu-runtime",
			"baseUrl": gateway, "reasoning": true, "input": []string{"text", "image"},
		})
	}
	providers["acu-runtime"] = map[string]any{
		"baseUrl": gateway, "api": "openai-responses", "apiKey": "magpie-pi-desktop", "models": entries,
	}
	data, err := json.MarshalIndent(catalog, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(modelsPath, append(data, '\n'), 0600); err != nil {
		return fmt.Errorf("同步 Pi 模型目录失败: %w", err)
	}
	settingsPath := filepath.Join(root, ".pi", "settings.json")
	settings := map[string]any{}
	if data, err := os.ReadFile(settingsPath); err == nil {
		if json.Unmarshal(data, &settings) != nil {
			settings = map[string]any{}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, ok := settings["provider"]; !ok {
		settings["provider"] = "acu-runtime"
	}
	if _, ok := settings["defaultProvider"]; !ok {
		settings["defaultProvider"] = "acu-runtime"
	}
	if _, ok := settings["model"]; !ok {
		settings["model"] = entries[0]["id"]
	}
	if _, ok := settings["defaultModel"]; !ok {
		settings["defaultModel"] = entries[0]["id"]
	}
	data, err = json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(settingsPath, append(data, '\n'), 0600); err != nil {
		return fmt.Errorf("同步 Pi 设置失败: %w", err)
	}
	return nil
}

func prepareOfficeProfile(root, home, gateway string, models []string) (string, error) {
	workspace, err := officeProfileDirectories(root, home)
	if err != nil {
		return "", err
	}
	if err := officeSyncCodexProfile(root, gateway); err != nil {
		return "", err
	}
	if err := officeSyncPiProfile(root, gateway, models); err != nil {
		return "", err
	}
	return workspace, nil
}

func officeReceipt(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}
