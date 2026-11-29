package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const capabilityOwner = "ACU Runtime recommended tools v1"

type capabilityModel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type capabilityTool struct {
	Name      string   `json:"name"`
	Transport string   `json:"transport"`
	URL       string   `json:"url"`
	Note      string   `json:"note"`
	Agents    []string `json:"agents"`
	Custom    bool     `json:"custom,omitempty"`
	stored    map[string]any
}

func (tool *capabilityTool) UnmarshalJSON(data []byte) error {
	type plain capabilityTool
	if err := json.Unmarshal(data, (*plain)(tool)); err != nil {
		return err
	}
	return json.Unmarshal(data, &tool.stored)
}

type capabilityLibrary struct {
	Servers  []capabilityTool  `json:"servers"`
	Problems []json.RawMessage `json:"problems"`
	Result   struct {
		Problems []json.RawMessage `json:"problems"`
	} `json:"result"`
}
type capabilityView struct {
	VideoReadingReady     bool              `json:"videoReadingReady"`
	VideoReadingEnabled   bool              `json:"videoReadingEnabled"`
	Provider              string            `json:"provider"`
	Vision                string            `json:"vision"`
	ImageGen              string            `json:"imageGen"`
	VideoGen              string            `json:"videoGen"`
	VideoDefaultSupported bool              `json:"videoDefaultSupported"`
	VideoGenMissing       string            `json:"videoGenMissing,omitempty"`
	VisionAuto            string            `json:"visionAuto"`
	ImageGenAuto          string            `json:"imageGenAuto"`
	VisionModels          []capabilityModel `json:"visionModels"`
	ImageModels           []capabilityModel `json:"imageModels"`
	VideoModels           []capabilityModel `json:"videoModels"`
	VideoAuto             string            `json:"videoAuto"`
	VideoEnabled          bool              `json:"videoEnabled"`
	VideoBlocked          bool              `json:"videoBlocked"`
	VideoError            string            `json:"videoError,omitempty"`
	Tools                 []capabilityTool  `json:"tools"`
	SearchReady           bool              `json:"searchReady"`
	SearchURL             string            `json:"searchURL"`
	FreeSearchAvailable   bool              `json:"freeSearchAvailable"`
	FreeSearchConfigured  bool              `json:"freeSearchConfigured"`
	Messages              []string          `json:"messages"`
}
type capabilityInput struct {
	SkipVideo        bool     `json:"-"`
	Provider         string   `json:"provider"`
	Agents           []string `json:"agents"`
	Vision           *string  `json:"vision"`
	ImageGen         *string  `json:"imageGen"`
	VideoGen         *string  `json:"videoGen"`
	SearchURL        *string  `json:"searchURL"`
	FreeSearch       *bool    `json:"freeSearch"`
	ModelsOnly       bool     `json:"modelsOnly"`
	VideoEnabled     *bool    `json:"videoEnabled"`
	VideoReading     *bool    `json:"videoReading"`
	VideoReadingOnly bool     `json:"videoReadingOnly"`
}

func (host *server) capabilityRead(ctx context.Context, provider string) (capabilityView, map[string]json.RawMessage, capabilityLibrary, error) {
	view := capabilityView{Provider: provider, VideoReadingEnabled: true, VisionModels: []capabilityModel{}, ImageModels: []capabilityModel{}, Tools: []capabilityTool{}, Messages: []string{}}
	var prefs map[string]json.RawMessage
	var lib capabilityLibrary
	var settingsErr, libraryErr error
	var reads sync.WaitGroup
	reads.Add(1)
	go func() {
		defer reads.Done()
		settingsErr = host.kernel.exchange(ctx, "GET", "/api/settings", nil, &prefs)
	}()
	libraryErr = host.kernel.exchange(ctx, "GET", "/api/library", nil, &lib)
	reads.Wait()
	if settingsErr != nil {
		return view, nil, lib, settingsErr
	}
	if libraryErr != nil {
		return view, nil, lib, libraryErr
	}
	json.Unmarshal(prefs["vision"], &view.Vision)
	json.Unmarshal(prefs["imageGen"], &view.ImageGen)
	json.Unmarshal(prefs["videoGen"], &view.VideoGen)
	json.Unmarshal(prefs["videoGenMissing"], &view.VideoGenMissing)
	json.Unmarshal(prefs["visionAuto"], &view.VisionAuto)
	json.Unmarshal(prefs["imageGenAuto"], &view.ImageGenAuto)
	var images, vision []capabilityModel
	json.Unmarshal(prefs["visionModels"], &vision)
	json.Unmarshal(prefs["imageGenModels"], &images)
	for _, m := range vision {
		if strings.HasPrefix(m.ID, provider+"/") {
			view.VisionModels = append(view.VisionModels, m)
		}
	}
	for _, m := range images {
		if strings.HasPrefix(m.ID, provider+"/") {
			view.ImageModels = append(view.ImageModels, m)
		}
	}
	for _, tool := range lib.Servers {
		if tool.Note == capabilityOwner {
			if tool.Name == videoReadingName {
				view.VideoReadingEnabled = tool.stored["paused"] != true && tool.stored["hidden"] != true
				if disabled, ok := tool.stored["disabledTools"].([]any); ok && slices.Contains(disabled, any("video_watch")) {
					view.VideoReadingEnabled = false
				}
			}
			if tool.Name == videoReadingName && tool.stored["hidden"] != true && tool.stored["paused"] != true && len(tool.Agents) > 0 {
				view.VideoReadingReady = true
				if disabled, ok := tool.stored["disabledTools"].([]any); ok && slices.Contains(disabled, any("video_watch")) {
					view.VideoReadingReady = false
				}
			}
			if tool.Name == "acu-image" {
				view.VideoEnabled = tool.stored["paused"] != true && len(tool.Agents) > 0
				if disabled, ok := tool.stored["disabledTools"].([]any); ok && slices.Contains(disabled, any("generate_video")) {
					view.VideoEnabled = false
				}
			}
			tool.Custom = tool.stored["hub"] != nil && tool.stored["hub"] != ""
			if disabled, ok := tool.stored["disabledTools"].([]any); ok {
				tool.Custom = tool.Custom || (tool.Name != "acu-image" && len(disabled) > 0) || (tool.Name == "acu-image" && (len(disabled) != 1 || disabled[0] != "generate_video"))
			}
			view.Tools = append(view.Tools, tool)
			if tool.Name == "acu-free-search" && len(tool.Agents) > 0 {
				view.FreeSearchConfigured = true
			}
		}
	}
	view.VideoBlocked = view.ImageGen == "off"
	if _, ok := prefs["videoGenModels"]; ok {
		view.VideoDefaultSupported = true
		view.VideoModels = []capabilityModel{}
		if err := json.Unmarshal(prefs["videoGenModels"], &view.VideoModels); err != nil {
			return view, nil, lib, errors.New("无法读取视频模型，请刷新重试")
		}
		json.Unmarshal(prefs["videoGenAuto"], &view.VideoAuto)
	} else {
		view.VideoModels, view.VideoAuto, view.VideoError = host.nativeVideoModels(ctx, provider)
	}
	view.FreeSearchAvailable = true
	var apis []struct {
		Vendor, URL string
		Ready, Off  bool
	}
	json.Unmarshal(prefs["searchAPIs"], &apis)
	for _, api := range apis {
		if api.Ready && !api.Off {
			view.SearchReady = true
		}
		if api.Vendor == "searxng" {
			view.SearchURL = api.URL
		}
	}
	var searcher string
	json.Unmarshal(prefs["searcher"], &searcher)
	view.SearchReady = view.SearchReady || (searcher != "" && searcher != "off")
	if !view.SearchReady {
		view.Messages = append(view.Messages, "搜索待配置")
	}
	if view.Vision == "" && view.VisionAuto == "" && len(view.VisionModels) == 0 {
		view.Messages = append(view.Messages, "暂无识图模型")
	}
	if view.ImageGen == "" && view.ImageGenAuto == "" && len(view.ImageModels) == 0 {
		view.Messages = append(view.Messages, "暂无生图模型")
	}
	return view, prefs, lib, nil
}

func (host *server) capabilityApply(ctx context.Context, input capabilityInput) (capabilityView, error) {
	view, prefs, lib, err := host.capabilityRead(ctx, input.Provider)
	if err != nil {
		return view, err
	}
	var choice *connectionChoice
	connection := host.connection(ctx)
	for i := range connection.Choices {
		if connection.Choices[i].ID == input.Provider {
			choice = &connection.Choices[i]
		}
	}
	if choice == nil {
		return view, errors.New("请选择可用的 ACU Key")
	}
	if input.VideoReadingOnly {
		if input.VideoReading == nil || input.ModelsOnly || input.VideoEnabled != nil || input.Vision != nil || input.ImageGen != nil || input.VideoGen != nil || input.FreeSearch != nil || input.SearchURL != nil {
			return view, errors.New("请单独保存视频读取设置")
		}
		if err := host.setVideoReadingEnabled(ctx, input.Provider, input.Agents, *input.VideoReading); err != nil {
			return view, err
		}
		view, _, _, err = host.capabilityRead(ctx, input.Provider)
		return view, err
	}
	if input.VideoEnabled != nil {
		if input.ModelsOnly || input.Vision != nil || input.ImageGen != nil || input.VideoGen != nil || len(input.Agents) > 0 || input.FreeSearch != nil || input.SearchURL != nil || input.VideoReading != nil {
			return view, errors.New("请单独保存视频工具设置")
		}
		if err := host.setVideoToolEnabled(ctx, lib, *input.VideoEnabled); err != nil {
			return view, err
		}
		view, _, _, err = host.capabilityRead(ctx, input.Provider)
		return view, err
	}
	if input.SearchURL != nil && *input.SearchURL != "" {
		return view, errors.New("请在高级搜索设置中配置搜索服务")
	}
	if input.VideoGen != nil {
		if !input.ModelsOnly {
			return view, errors.New("请在模型设置中保存默认视频模型")
		}
		if !view.VideoDefaultSupported {
			return view, errors.New("当前内核不支持默认视频模型，请更新 Runtime")
		}
		if *input.VideoGen != "" && !slices.ContainsFunc(view.VideoModels, func(m capabilityModel) bool { return m.ID == *input.VideoGen }) {
			return view, errors.New("视频模型不可用，请刷新后重新选择")
		}
	}
	if input.ModelsOnly && (len(input.Agents) > 0 || input.SearchURL != nil || input.FreeSearch != nil || input.VideoReading != nil) {
		return view, errors.New("模型设置不能同时修改工具或搜索服务")
	}
	// Saving shared model picks must never prepare dependencies or rewrite MCP
	// assignments. Validate and change only the fields the user selected.
	if input.ModelsOnly {
		entries := []struct {
			pick   *string
			models []capabilityModel
			field  string
		}{{input.Vision, view.VisionModels, "vision"}, {input.ImageGen, view.ImageModels, "imageGen"}, {input.VideoGen, view.VideoModels, "videoGen"}}
		for _, entry := range entries {
			if entry.pick == nil {
				continue
			}
			if *entry.pick != "" && *entry.pick != "off" && !slices.ContainsFunc(entry.models, func(m capabilityModel) bool { return m.ID == *entry.pick }) {
				return view, errors.New("模型不可用，请刷新后重新选择")
			}
		}
		for _, entry := range entries {
			if entry.pick == nil {
				continue
			}
			if err := host.saveKernelSetting(ctx, entry.field, *entry.pick); err != nil {
				return view, err
			}
		}
		view, _, _, err = host.capabilityRead(ctx, input.Provider)
		return view, err
	}
	state, err := host.kernel.readState(ctx)
	if err != nil {
		return view, err
	}
	var agents []setupAgent
	json.Unmarshal(state["agents"], &agents)
	for _, id := range input.Agents {
		if !slices.ContainsFunc(supportedAgents, func(a struct{ ID, Name, Config string }) bool { return a.ID == id }) || !slices.ContainsFunc(agents, func(a setupAgent) bool { return a.ID == id && !a.CLIMissing }) {
			return view, errors.New("所选 Agent 未检测到")
		}
	}
	for _, entry := range []struct {
		pick   *string
		models []capabilityModel
		field  string
	}{{input.Vision, view.VisionModels, "vision"}, {input.ImageGen, view.ImageModels, "imageGen"}} {
		if entry.pick != nil && *entry.pick != "" && *entry.pick != "off" && !slices.ContainsFunc(entry.models, func(m capabilityModel) bool { return m.ID == *entry.pick }) {
			return view, fmt.Errorf("%s 模型不可用，请刷新后重新选择", entry.field)
		}
	}
	defs := []struct{ name, path string }{{"acu-vision", "vision"}, {"acu-image", "image"}}
	if view.SearchReady || (input.SearchURL != nil && *input.SearchURL != "") {
		defs = append(defs, struct{ name, path string }{"acu-search", "web-search"})
	}
	wantFree := input.FreeSearch == nil || *input.FreeSearch
	needsFree := wantFree && !view.SearchReady && (input.SearchURL == nil || *input.SearchURL == "") && len(input.Agents) > 0
	if needsFree {
		defs = append(defs, struct{ name, path string }{"acu-search", "web-search"})
	}
	var partial error
	for _, def := range defs {
		for _, t := range lib.Servers {
			if t.Name == def.name && t.Note != capabilityOwner {
				err := fmt.Errorf("已有同名工具 %s，未覆盖", def.name)
				if !input.SkipVideo {
					return view, err
				}
				partial = errors.Join(partial, err)
				if def.name == "acu-search" {
					needsFree = false
				}
			}
		}
	}
	if !input.SkipVideo && len(input.Agents) > 0 && (input.VideoReading == nil || *input.VideoReading) {
		for _, tool := range lib.Servers {
			if tool.Name == videoReadingName && tool.Note != capabilityOwner {
				return view, errors.New("已有同名视频工具 acu-video-reader，未覆盖")
			}
		}
	}
	if len(input.Agents) > 0 {
		// Some kernels expose supported candidates but no automatic pick.
		// Use their first candidate, never a model-name capability table.
		for _, entry := range []struct {
			field, current, auto string
			models               []capabilityModel
			pick                 *string
		}{
			{"vision", view.Vision, view.VisionAuto, view.VisionModels, input.Vision},
			{"imageGen", view.ImageGen, view.ImageGenAuto, view.ImageModels, input.ImageGen},
		} {
			if entry.current == "" && entry.auto == "" && entry.pick == nil && len(entry.models) > 0 {
				if err = host.saveKernelSetting(ctx, entry.field, entry.models[0].ID); err != nil {
					if !input.SkipVideo {
						return view, err
					}
					partial = errors.Join(partial, err)
				}
			}
		}
	}
	if len(input.Agents) > 0 {
		if needsFree {
			added, err := host.ensureNativeSearch(ctx, prefs)
			if err != nil {
				if !input.SkipVideo {
					return view, err
				}
				partial = errors.Join(partial, err)
			}
			if added {
				view, prefs, lib, err = host.capabilityRead(ctx, input.Provider)
				if err != nil {
					return view, err
				}
				needsFree = !view.SearchReady
			}
		}
	}
	if needsFree {
		defs = slices.DeleteFunc(defs, func(d struct{ name, path string }) bool { return d.path == "web-search" })
	}
	// Explicit picks alone are written; the kernel chooses automatic fallbacks.
	for _, entry := range []struct {
		field, current string
		pick           *string
	}{{"vision", view.Vision, input.Vision}, {"imageGen", view.ImageGen, input.ImageGen}} {
		value := entry.current
		if entry.pick != nil {
			value = *entry.pick
		}
		if entry.pick != nil && value != entry.current {
			if err := host.saveKernelSetting(ctx, entry.field, value); err != nil {
				return view, err
			}
		}
	}
	if input.SkipVideo {
		defs = slices.DeleteFunc(defs, func(def struct{ name, path string }) bool {
			return slices.ContainsFunc(lib.Servers, func(t capabilityTool) bool { return t.Name == def.name && t.Note != capabilityOwner })
		})
		if err := host.assignNativeTools(ctx, defs, input.Agents); err != nil {
			// Native bulk operations are idempotent; retry individually only
			// when one failure may have kept other tools from being assigned.
			for _, def := range defs {
				partial = errors.Join(partial, host.assignNativeTool(ctx, def.name, def.path, input.Agents))
			}
		}
	} else if err := host.assignNativeTools(ctx, defs, input.Agents); err != nil {
		return view, err
	}
	if err := host.assignImageGuidance(ctx, input.Agents); err != nil {
		if !input.SkipVideo {
			return view, err
		}
		partial = errors.Join(partial, err)
	}
	if !input.SkipVideo && ((input.VideoReading == nil && view.VideoReadingEnabled) || (input.VideoReading != nil && *input.VideoReading)) {
		if err := host.assignVideoReading(ctx, input.Agents); err != nil {
			return view, fmt.Errorf("其他工具已配置，视频读取需要重试：%w", err)
		}
		if slices.Contains(choice.Models, "gemini-3.5-flash-lite") && len(input.Agents) > 0 {
			if err := host.configureVideoAudio(ctx, input.Provider); err != nil {
				return view, fmt.Errorf("视频画面已配置，音频接入需要重试：%w", err)
			}
		}
	}
	if err := host.prepareAgentComponents(input.Agents); err != nil {
		if !input.SkipVideo {
			return view, fmt.Errorf("工具已配置，PDF 组件路径同步失败：%w", err)
		}
		partial = errors.Join(partial, fmt.Errorf("PDF 组件路径同步失败：%w", err))
	}
	latest, _, _, err := host.capabilityRead(ctx, input.Provider)
	if input.SkipVideo && partial != nil {
		if err == nil {
			view = latest
		}
		return view, &partialToolSetup{errors.Join(partial, err)}
	}
	return latest, err
}

type partialToolSetup struct{ error }

func (host *server) capabilities(w http.ResponseWriter, r *http.Request) {
	host.capabilityMu.Lock()
	defer host.capabilityMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Minute)
	defer cancel()
	var view capabilityView
	var err error
	if r.Method == "GET" {
		view, _, _, err = host.capabilityRead(ctx, r.URL.Query().Get("provider"))
	} else {
		var input capabilityInput
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		d.DisallowUnknownFields()
		if d.Decode(&input) != nil {
			host.json(w, 400, map[string]string{"error": "无法读取能力配置"})
			return
		}
		view, err = host.capabilityApply(ctx, input)
	}
	if err != nil {
		host.json(w, 400, map[string]string{"error": err.Error()})
		return
	}
	host.json(w, 200, view)
}

func (host *server) refreshCapabilityModels(w http.ResponseWriter, r *http.Request) {
	host.capabilityMu.Lock()
	defer host.capabilityMu.Unlock()
	var input struct {
		Provider string `json:"provider"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || input.Provider == "" {
		host.json(w, 400, map[string]string{"error": "请选择 ACU 模型来源"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	// Native refresh persists the vendor's media catalog. Reading settings
	// alone only sees the last fetched list, including for existing users.
	if err := host.checkProvider(ctx, input.Provider); err != nil {
		host.json(w, 400, map[string]string{"error": "模型列表未更新，请重试"})
		return
	}
	view, _, _, err := host.capabilityRead(ctx, input.Provider)
	if err != nil {
		host.json(w, 400, map[string]string{"error": "无法读取更新后的模型列表，请重试"})
		return
	}
	host.json(w, 200, view)
}
