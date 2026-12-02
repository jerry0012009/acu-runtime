package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type workbuddyModelEntry struct {
	ID       string `json:"id"`
	Vendor   string `json:"vendor"`
	Disabled bool   `json:"disabled"`
	key      [32]byte
}

func (e *workbuddyModelEntry) UnmarshalJSON(data []byte) error {
	type entry workbuddyModelEntry
	row := struct {
		*entry
		APIKey string `json:"apiKey"`
	}{entry: (*entry)(e)}
	if err := json.Unmarshal(data, &row); err != nil {
		return err
	}
	if row.APIKey != "" {
		e.key = sha256.Sum256([]byte(row.APIKey))
	}
	return nil
}

type workbuddyModelFile struct {
	path      string
	entries   []workbuddyModelEntry
	available []string
}

func readWorkbuddyModels(path string) (*workbuddyModelFile, error) {
	data, err := readNetworkFile(path, 8<<20)
	if err != nil {
		return nil, err
	}
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
	file := &workbuddyModelFile{path: path}
	if bytes.HasPrefix(data, []byte("[")) {
		err = json.Unmarshal(data, &file.entries)
	} else {
		var object struct {
			Models    []workbuddyModelEntry `json:"models"`
			Available []string              `json:"availableModels"`
		}
		err = json.Unmarshal(data, &object)
		file.entries = object.Models
		file.available = object.Available
	}
	if err != nil || file.entries == nil {
		return nil, errors.New("unrecognized WorkBuddy model catalog")
	}
	return file, nil
}

func (f *workbuddyModelFile) owns(e workbuddyModelEntry) bool {
	if e.Vendor == "magpie" {
		return true
	}
	// buddyWriteAt also recognizes the key of an existing Magpie row.
	// Match that locally available evidence without retaining raw keys or
	// inferring ownership from a Custom row's display name or model ID.
	return e.ID != "" && e.key != [32]byte{} && slices.ContainsFunc(f.entries, func(anchor workbuddyModelEntry) bool {
		return anchor.Vendor == "magpie" && anchor.key == e.key
	})
}

func (host *server) workbuddyModelFile(ctx context.Context) (*workbuddyModelFile, error) {
	state, err := host.kernel.readState(ctx)
	if err != nil {
		return nil, err
	}
	a := setupAgentFrom(state, "workbuddy")
	path := a.Path
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	}
	if !a.Wired || !filepath.IsAbs(path) || filepath.Base(path) != "models.json" {
		return nil, errors.New("无法定位已接入的 WorkBuddy 模型文件")
	}
	file, err := readWorkbuddyModels(path)
	if err != nil {
		return nil, errors.New("无法读取 WorkBuddy 模型文件，未自动修改清单")
	}
	return file, nil
}

func (f *workbuddyModelFile) disabled(model agentCatalogModel) bool {
	return slices.ContainsFunc(f.entries, func(e workbuddyModelEntry) bool {
		return f.owns(e) && e.Disabled && (e.ID == model.ID || e.ID != "" && e.ID == model.Name)
	})
}

func visibleProviderIDs(catalog agentCatalog, prefix string) []string {
	var ids []string
	for _, model := range catalog.Models {
		if !model.Own && !model.Hidden && !model.Kept && !model.Off && strings.HasPrefix(model.ID, prefix) {
			ids = append(ids, model.ID)
		}
	}
	return ids
}

func (host *server) syncWorkbuddyModelFile(ctx context.Context, before *workbuddyModelFile, catalog agentCatalog, prefix string) error {
	want := visibleProviderIDs(catalog, prefix)
	aliases := map[string]string{}
	for _, model := range catalog.Models {
		if model.Name == "" {
			continue
		}
		if _, seen := aliases[model.Name]; seen {
			aliases[model.Name] = ""
		} else {
			aliases[model.Name] = model.ID
		}
	}
	matches := func(f *workbuddyModelFile) bool {
		var got []string
		owned := map[string]string{}
		for _, e := range f.entries {
			if !f.owns(e) {
				continue
			}
			id := e.ID
			if aliases[id] != "" {
				id = aliases[id]
			}
			if strings.HasPrefix(id, prefix) {
				got = append(got, id)
				owned[e.ID] = id
			}
		}
		if !slices.Equal(got, want) {
			return false
		}
		if len(before.available) != 0 || len(f.available) != 0 {
			// Include prior IDs to detect stale picker references after removal.
			for _, e := range before.entries {
				if before.owns(e) && strings.HasPrefix(e.ID, prefix) {
					owned[e.ID] = e.ID
				}
				if before.owns(e) && strings.HasPrefix(aliases[e.ID], prefix) {
					owned[e.ID] = aliases[e.ID]
				}
			}
			var picker []string
			for _, id := range f.available {
				if ref := owned[id]; ref != "" {
					picker = append(picker, ref)
				}
			}
			if !slices.Equal(picker, want) {
				return false
			}
		}
		for _, model := range catalog.Models {
			if slices.Contains(want, model.ID) && before.disabled(model) && !f.disabled(model) {
				return false
			}
		}
		return true
	}
	check := func() bool { f, err := readWorkbuddyModels(before.path); return err == nil && matches(f) }
	if check() {
		return nil
	}
	// Reapply WorkBuddy's provider field, which invokes its native file writer.
	// Magpie can also be finishing its asynchronous catalog-triggered write.
	_ = host.kernel.exchange(ctx, http.MethodPost, "/api/agents/reapply/workbuddy", map[string]any{}, nil)
	wait, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if check() {
			return nil
		}
		select {
		case <-wait.Done():
			return errors.New("未能从 WorkBuddy 文件核验模型清单与顺序，请重试")
		case <-ticker.C:
		}
	}
}
