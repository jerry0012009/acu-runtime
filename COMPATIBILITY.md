## Runtime 0.1.180 / Magpie 0.1.6525

Runtime 0.1.179 bundled Magpie v0.1.6466. The new pin is the official
[yetone/magpie v0.1.6525 stable release](https://github.com/yetone/magpie/releases/tag/v0.1.6525)
(published 2026-12-15T06:31:30Z; not a draft or pre-release; tag commit
`fa983f16e20a1e26fc7f3f6a4ad79ac23c7c05a4`). It was the latest stable release when pinned.

The Ed25519 signature in `SHA256SUMS.sig` verifies with the public key embedded in
[Magpie's release verifier](https://github.com/yetone/magpie/blob/v0.1.6525/internal/update/signed.go)
over `"magpie release 0.1.6525\n"` followed by the exact `SHA256SUMS` bytes (no `v` prefix).
All five CLI binaries downloaded from the release matched `SHA256SUMS`.

| Platform | Official CLI | SHA-256 |
| --- | --- | --- |
| Windows x64 | `magpie-cli-windows-amd64.exe` | `05f78729fef3d15ddc34a9389b749733746e9c1f11e316245fd62f6d6f86b91a` |
| Windows ARM64 fallback | `magpie-cli-windows-arm64.exe` | `8c40f4f0d6e7a28b1adfb036d8d1a1e20ac3f8516384a30f33bbba888c466641` |
| macOS Intel | `magpie-cli-darwin-amd64` | `c9f0673babf0db4e16052e328e190c99586ff541ad827003a98a8554750a99e9` |
| macOS Apple Silicon | `magpie-cli-darwin-arm64` | `fb376484e8f0805f0016ba3f8457bee88cccfc63dca6f429b1d21a7930600589` |

Local check with the Linux x64 kernel (`magpie-cli-linux-amd64`, same signed list):
`scripts/test-kernel-compatibility.py` reported runtime 0.1.180 / kernel 0.1.6525 with all four
Agents configured, existing MCP and catalog preserved, repeat setup without duplicates, and fresh
Codex using the API provider. Five official-kernel Go tests also passed. The packaged Windows and
macOS kernels are covered by the candidate workflow, not by this local check.

Codex login modes (kernel 0.1.6525, `login` field on the Codex Agent): `""` ChatGPT,
`chatgpt` Always ChatGPT, `api` kernel API, `gateway` Always kernel ("始终 ACU内核"). Runtime
shows these on the Codex card and writes the kernel value unchanged through `/api/set`, then
reads it back. Checked in an isolated HOME with the real Runtime and the 0.1.6525 kernel:
switching to `gateway` was echoed by `/api/set` and by `/api/state`. The connection-alert path was
checked with the Runtime status projection overridden to `needsRepair=true`; the real kernel did
not report drift for the two config edits tried, so the real alert trigger is not covered.

This is a kernel pin update, display-name changes and a login-mode entry. Choosing a login mode is
a user action that may help a given site; it is not a general fix for any new-chat missing-model or
connection alert.

## Runtime 0.1.179 / Magpie 0.1.6466

Runtime 0.1.178 bundled Magpie v0.1.6343. The new pin is the official
[yetone/magpie v0.1.6466 stable release](https://github.com/yetone/magpie/releases/tag/v0.1.6466)
(published 2026-12-14T19:00:46Z; not a draft or pre-release; the tag is a
lightweight tag on commit `0f39b02bce2909c0c68f716d1674a0bd7aa15c40`). It was
the latest stable release when pinned. v0.1.6464 and v0.1.6465 were checked
earlier and superseded the same day.

All four CLI binaries matched upstream `SHA256SUMS`. The Ed25519 signature in
`SHA256SUMS.sig` was verified with the public key embedded in
[Magpie's release verifier](https://github.com/yetone/magpie/blob/v0.1.6466/internal/update/signed.go),
over the message `"magpie release 0.1.6466\n"` followed by the exact
`SHA256SUMS` bytes (the version has no `v` prefix; the `v`-prefixed message
fails).

| Platform | Official CLI | SHA-256 |
| --- | --- | --- |
| Windows x64 | `magpie-cli-windows-amd64.exe` | `07f6460b6c16b75653819576651407dc5972f700e292ce4899a091c573a85aaf` |
| Windows ARM64 fallback | `magpie-cli-windows-arm64.exe` | `a3229918602230836705e07af56d65c0189ec61591aced92c1f411097135dce4` |
| macOS Intel | `magpie-cli-darwin-amd64` | `c9cedb9911c39c100f7925a31872abdb64b4cb11f957b5a45d6cdc9c6d81c458` |
| macOS Apple Silicon | `magpie-cli-darwin-arm64` | `a0343ef9dafcb2195a882dee8daa4cea9f8ef4362b3dba32e779731fbdd53754` |

v0.1.6465 to v0.1.6466 is 17 commits and 74 files. Its notes include
"Removed an unnecessary OpenAI authentication check on a T3 Code / Codex
instance". The source change (commit `9e4c1d6c`) adds
`model_providers.magpie.requires_openai_auth=false` to the launch arguments of
T3 Code's `magpie-codex` instance only (`internal/agent/t3code.go`). It does not
touch `internal/agent/codex.go`, which writes the Codex desktop configuration,
and no file in the diff covers the Codex login server or the OAuth callback.
Runtime has no reference to T3 Code or `launchArgs`. So this change is not a
ChatGPT Desktop login fix and, from the code read here, has no effect on
Runtime's glue. The other changes touch the Claude Code `/model` tier-row
toggle, gateway search/reader retries, usage heatmap caching, browser MCP wait
limits, WSL/Alma agent management and GUI pages.

This is a kernel upgrade only. It does not establish a fix for Windows ChatGPT
Desktop `failed to start login server` / `os error 10013`, and it does not prove
the account authorization step works. Those are tracked as separate items in
the PR description.

## Runtime 0.1.114 Mac Update Installation

Mac arm64/amd64 can check, download and install an architecture-matched official
app.zip after confirmation. Complete ZIP SHA256, application identity/version,
bundle signature integrity, Mach-O architecture and packaged kernel are checked
before quit. A detached helper waits for the exact old process, retains a full
backup, replaces the bundle on the same volume, then checks the new PID, app
version, ready state and serving kernel. Failed startup restores the old bundle.
Only writable real app locations are accepted; DMG/translocation paths fail
without changing the install. No password collection or permission bypass.
Older clients must manually install 0.1.114 once. See ACCEPTANCE-0114.md for
native platform evidence. Historical sections below retain their dated limits.

## Runtime 0.1.112 / Magpie 0.1.4350

The user-side package pins official Magpie 0.1.4350, with all four CLI hashes
and Windows GUI migration hashes from its official SHA256SUMS. Linux isolated
tests passed for all four Agent writers, model refresh, original MCP preservation,
shared image/video settings, default/explicit video routing and four MCP tool
lists. The release workflow repeats packaged-kernel compatibility natively on
Windows x64 and both Macs, and upgrades current Runtime 0.1.111 on clean Windows
while checking config/auth preservation and the actual serving kernel version.
See ACCEPTANCE-0112.md for final platform publication status and limitations.
Custom independent kernel installations are not overwritten or downgraded;
older running independent Mac gateways need their own update or explicit exit.

## Historical Runtime 0.1.84 / Magpie 0.1.4248

The default video model is the native `videoGen` setting, shared with the kernel
settings page and CLI. Runtime reads native videoGenModels/videoGenAuto and writes
only videoGen via the existing native settings command. Candidates include all
enabled providers, not just ACU. A named MCP/API video model overrides the default;
key/model permissions remain native. Older kernels expose status but cannot save
this setting. No kernel fork, new MCP or parallel preference file was added.

Linux isolated checks verified all four Agent writers, another provider's default
clip-a versus explicit clip-b, unchanged saved default, no Agent-file changes on
model-only save, and native reset to automatic. Paid MCP acceptance verified a
saved Grok video 1.5 default and an explicit ordinary Grok override, both producing
downloadable videos. Platform-native checks are run by the release workflow.

## Historical Runtime 0.1.72 / Magpie 0.1.4096

That paired kernel was official v0.1.4096. Runtime preserves the native login
policy rather than forcing API-only mode; historical auth.json does not require
account/read to return an account. ACU display branding changes only provider
name, not ID. Native MCP definitions remain native stdio servers. See
ACCEPTANCE-0172.md and the release workflow for current platform evidence.
Windows upgrade acceptance starts with Runtime 0.1.70 / Magpie 0.1.3940 and
checks both the new serving version and configuration/auth preservation.

The sections below are historical evidence, not current configuration guidance.

## Windows Runtime 0.1.55 candidate / Magpie 0.1.3935

The known desktop failure involves both a prefixed model absent from the effective catalog and the upstream gateway ending ChatGPT's hosted app-server on route changes. Windows configuration now sets native Magpie API routing, validates retained ChatGPT identity and actual model visibility, and changes routes with the owned idle gateway stopped. The existing desktop is left running until the user reopens it. Snapshot rollback includes native ownership metadata and catalogs; cancellation does not leave the gateway stopped. Advanced model/disconnect routes use the same transaction. Headless validators/configuration commands use owned Windows jobs, never a broad process-name kill.

The official 0.1.3935 assets are pinned for all four kernel targets. Windows isolated native acceptance includes an actual signed-in profile copy. This candidate still requires the requested real desktop user test before formal publication; see ACCEPTANCE-0155.md. macOS retains its existing integration behavior and needs separate native acceptance.

# Runtime 0.1.51 / Magpie 0.1.3909

本次配套内核为 v0.1.3909（2026-11-12 确认的上游最新正式版），固定 Windows/macOS amd64、arm64 官方摘要。保留独立安装和手动升级后的内核，不承诺所有未来版本未经测试即可兼容。

发布新增 `scripts/test-kernel-compatibility.py`：使用打包内核和 Runtime，在临时 HOME、Agent 配置与随机回环端口中验证自动更新设置命令、四 Agent 接入与模型写入、共享识图/生图设置、三 MCP HTTP 工具清单、重复配置无重复项、原有 MCP 保留及仅保存共享模型不重写 Agent 文件。使用假 Key，不验证真实推理、登录或外部搜索服务效果。各平台通过情况以对应发行流水线结果为准。

发布平台：Windows 10/11 x64、macOS 12+ Apple Silicon / Intel。macOS 通过对应架构 GitHub runner 原生构建（desktop,production + CGO），不再将服务端交叉编译作为桌面包。

发布流水线对每个平台执行 Go 测试、原生 desktop/production 测试、vet 与前端测试；macOS 另检查应用 Info.plist、ad-hoc 签名、原生桌面进程启动及本地界面。安装包附带固定摘要校验的 Magpie v0.1.3909，路径为 Windows 的应用目录 `kernel/acu-kernel.exe` 或 macOS `.app/Contents/MacOS/kernel/acu-kernel`。

Windows x64 继续支持应用内更新。macOS 通过 DMG 或 ZIP 替换 Applications 内应用；不支持应用内安装。Windows ARM64 尚未发布安装包。当前没有 Windows 代码签名、Apple Developer ID 签名与公证。CI 启动检查不等于真实账号登录、全部 Agent 与多模态业务验收。

下面保留历史验证记录，其范围和版本以各节文字为准。

验证日期：2026-11-06。源码、备用内核与安装包一起升级；不自动采用未经验证的上游 latest。

| 平台 | Runtime 构建 | 官方内核完整下载及 SHA-256 | 运行验证 |
| --- | --- | --- | --- |
| Windows amd64 | 原生桌面成功 | 通过 | 本机覆盖安装、启动、API；隔离备用 CLI 启动与鉴权通过 |
| Windows arm64 | 原生桌面交叉编译成功 | 通过，Go 元数据为 windows/arm64、0.1.3150 | 尚无 ARM64 实机验证 |
| macOS amd64 | 服务端交叉编译成功 | 通过，Go 元数据为 darwin/amd64、0.1.3150 | 尚无 macOS 实机与原生桌面验证 |
| macOS arm64 | 服务端交叉编译成功 | 通过，Go 元数据为 darwin/arm64、0.1.3150 | 尚无 macOS 实机与原生桌面验证 |

校验值固定在 `kernel_install.go`；来自官方 Release 的 SHA256SUMS，并对完整二进制再次计算。不能把交叉编译成功当作其他操作系统上的运行验收。

## 本轮回归

- Go 测试、Windows desktop/production 测试及 vet。
- 78 项前端测试。
- 使用 0.1.3150 原版界面资源完成隔离浏览器回归：模型切换、还原预览、取消零写入、断开确认、首页刷新、托盘三页、展开控件和系统主题。
- Windows 安装器隔离安装成功；安装目录备用内核摘要等于官方 x64 CLI 摘要。
- 本机覆盖安装后 Runtime 报告 0.1.14、ready=true，继续连接独立安装的 Magpie。
- 备用 CLI 在隔离用户目录中启动，管理接口鉴权及 `/api/state` 读取成功；未发送收费推理请求。
- 回归测试覆盖旧备用内核替换、用户文件保留，以及校验失败时原安装不变。
- 应用内更新只下载仓库的正式版本，核验 GitHub Release SHA-256，安装器核验随包内核版本及摘要，等待 Runtime 退出后更新并重启；覆盖回滚、版本选择、平台资产与前端控制测试。

## 更新边界

安装包每次都更新自己的备用内核，不再因检测到外部 Magpie 而跳过。现有外部 Magpie、Key 与 Agent 配置不由安装器改写。Runtime 的外部内核选择仍遵循原有发现规则；显式 ACU_KERNEL_PATH 也保留。

当前应用内安装包只支持 Windows x64。macOS 使用 0.1.32 新增的独立 DMG / ZIP 安装包，应用内不会执行下载安装；Windows ARM64 尚无对应安装包。独立 Magpie 不由 Runtime 安装器覆盖或降级。0.1.39 起连接前使用内核 update auto off notify 和 settings set autoRestart off 关闭自动更新；手动升级保留。

更新网络：优先使用显式 HTTP(S)_PROXY/NO_PROXY 环境设置，否则读取 Windows 手动系统代理。PAC 自动代理与国内镜像尚未接入。无法访问 GitHub 时保留现有安装，可稍后重试。

## 0.1.16 在线更新验收

- 本机真实 0.1.15 安装经正式 GitHub Release 检查、下载、校验后更新到 0.1.16；旧进程退出，新进程自动启动并返回 ready=true。
- 更新后的 Runtime 可执行文件与发布构建摘要一致，备用内核摘要对应 Magpie 0.1.3150。
- 更新前后 Codex、Claude、Magpie providers/settings 共 4 个关键配置文件 SHA-256 不变。
- 旧版测试进程临时设置 HTTPS_PROXY 以使用本机已有代理；0.1.16 随后在无此临时环境变量的新进程中，通过 Windows 手动系统代理完成检查并报告 current。
- Windows ARM64 桌面和 macOS amd64/arm64 服务端交叉编译通过；不代表其他平台的实机运行验收。
- 0.1.15 已发布但不读取 Windows 手动系统代理，建议新用户安装 0.1.16。国内无 GitHub 网络的用户仍需后续官方镜像；当前未接入公共代理或镜像。


## 0.1.17 公开代理自动备用

检查版本依次尝试 GitHub、gh-proxy.com，每条线路最多 12 秒。自 Runtime 0.1.134 起，下载安装包依次尝试官网同款 cdn.gh-proxy.com、GitHub（最多 45 秒）、ghfast.top（镜像每条最多 5 分钟）。失败或摘要不符自动换线；所有线路均验证同一 SHA-256，安装器继续验证内核摘要。仅访问公开发布资源，不传递用户 Key 或 GitHub 凭据。未引入签名清单或自建镜像。已有系统代理支持保留。

测试覆盖主线路失败、版本查询备用、下载备用、错误内容被拒绝以及取消后不再换线。


### 0.1.34 图片与搜索

- 通过固定内核 v0.1.3150 的共享设置和 Library API 配置；未修改内核或全局 MCPHub。
- Windows 隔离配置目录中实测四个 Agent 写入（无搜索后端时仅添加免费搜索 MCP，不添加无后端的 ACU 搜索 MCP）：Claude `.claude.json`、Codex `config.toml`、Hermes `config.yaml`、WorkBuddy `mcp.json`。重复配置无重复条目，原有 MCP、共享显式模型、禁用工具与 hub 选项保留；共享模型切换成功。
- DuckDuckGo MCP 0.7.0 `[browser]` 通过 stdio 初始化、tools/list 和真实搜索，返回 Python 官网文档结果。GitHub 项目 2026-11-08 查询约 1,572 stars，MIT 许可。安装包附带经过 SHA-256 校验的官方固定 uv 0.13.7，缺少环境时自动准备，无需用户手动安装；需要网络，尚未完成每个平台每个 Agent 的交互调用验收。
- 新增官方运行环境压缩包 SHA-256 校验、ZIP / tar.gz 限定可执行文件解压、缺包拒绝测试；前端新增默认启用 / 取消、只提交显式选模、失败重试测试。Go 覆盖模型、域名和所有权校验、部分写入失败、Key 隔离与重复配置。浏览器检查深色和 390px 浅色布局、保存及模型选择。
- ACU SearXNG 服务无已上线地址，不能标为已可用。服务须支持 SearXNG JSON 和 Bearer ACU Key。无付费推理自动测试；工具注册不代表所有模型或完整 PDF 能力验收通过。

- 无 uvx 的 Windows 新配置目录验收：包内校验解压私有运行环境、自动下载 MCP 依赖、四 Agent 分配、重复执行和模型切换全链路通过。Python 运行版本固定为 3.12，由 uv 自动准备，避免系统 Python 版本差异。


### 0.1.36 配置交互

- 模型单独保存模式不读取 Agent 状态、不依赖网关、不下载搜索环境、不重写 MCP；只写选中的字段。禁止混合工具配置请求。
- 重复一键配置的 preserve 模式保留已接入应用主模型和可见性；首次接入仍按推荐配置，用户可显式选择替换。
- UI 覆盖已配置状态无开关、模型 / 工具操作隔离、失败刷新和定向重试、高级搜索跳转内核与自定义标记。
- 浏览器验证 1280px 深色、390px 浅色、小高度窗口、模型保存和一键配置选择，底部按钮可访问。


### 0.1.37 独立管理页

- 图片与搜索改为独立页；模型局部表单与高级入口分离，合并同页内核设置入口。
- 前端测试覆盖离开时保存 / 放弃 / 继续编辑、恢复原值消除修改、保存失败保留草稿与跳转隔离。
- 浏览器验证真实点击保存后进入内核、返回重新读取、侧栏导航放弃修改、390px 浅色布局与独立模型表单结构。


### 0.1.38 统一工具检查

- 通用工具统一检查，取消逐应用常驻配置按钮；单独重试仅限本次检查失败应用。
- 前端覆盖逐应用请求、失败原因展示、成功保留、定向重试、重试成功移除按钮与共享模型草稿保留。

## 0.1.39 内核复用与更新

优先读取 Magpie web-page.json 的已启用管理服务，在回环地址鉴权并验证 /api/state 后复用。未开启或连接失败时才启动原生 web 控制进程；原生内核复用已运行的推理网关。支持 web 命令返回已有服务链接后正常退出的场景，不记录管理密钥。退出只终止自己启动的控制进程。

自动更新开关通过 Magpie 原生命令修改，保留其余设置。独立安装保持原路径和版本，不自动降级。该策略不保证用户手动升级后的新版本兼容。已在更新前下载暂存的升级不由 Runtime 清除。

0.1.39 本机隔离实测：已有管理服务时 ready=true、Runtime 常驻 Magpie 子进程为 0；无管理服务时 ready=true、控制子进程为 1。两条路径均确认 noAutoUpdate=true、noAutoDownload=true、autoRestart=false。测试没有发送收费推理请求。

## 0.1.41 后台可见性与路由说明

Windows 后台进程设置 HideWindow 与 CREATE_NO_WINDOW，保留其余进程属性。随包内核官方 CLI 的 Go 构建标签为 nogui；不启动 gui/tray、不创建 Magpie 快捷方式或桌面自启。隔离配置使用随包 CLI 实测：管理服务复用时无常驻子进程，备用控制路径一个子进程且 MainWindowHandle=0、ready=true。本机已有独立桌面 Magpie 保留。

路由跟踪确认原生 OpenAI 与 ACU 请求属于不同 session；一键配置不重写已存在的聊天选模。推荐预览与路由页说明保留聊天选模及按模型来源路由的行为。


## 0.1.51 本地验证（2026-11-12）

- Windows x64 官方 CLI v0.1.3909 完整下载摘要为 `4764c41e57da50371ba8b664f5b387a2b17fb26deac0937725fd9674789ae2cf`，与 GitHub 官方 release 元数据一致。其余平台固定官方摘要，仍需对应 runner/设备验证。
- 新内核 `optionLists/options` 索引已在 Runtime 内部展开，原生界面仍读取自己的格式；模型选择、四 Agent 配置、重复 MCP 保留、仅存共享模型不改 Agent 文件的隔离测试通过。无 ChatGPT 账号的隔离 Codex 配置确认使用 magpie provider 且无 auth.json。
- 官方 ChatGPT x64 MSIX 版本 26.1106.6628.0，SHA-256 `785189c1960a47db3c241b9bb84c4a4979c26b79329af5c0019afb016f1e56a3`，本机 Windows 验签 Valid，发布者与 OpenAI.Codex 架构验证通过。此摘要仅为本次下载证据；官方 URL 指向 latest，运行时依靠 Windows 签名与身份验证。未替换本机正在使用的 ChatGPT。
- 包清单无外部 framework 依赖，含 CodexSandboxService，需要 Windows 系统安装权限。安装器保留 UAC，不强停已有应用、不降级。干净 Windows 部署与 API 实际任务已验收，完整 GUI 点击任务尚未验收。
- 首页通知与更新确认、CLI 更新、失败保留、批量更新后再升级 Runtime 均有前端回归；macOS Runtime 自动安装更新尚未提供，Mac ChatGPT DMG 验签与架构判断尚无实机验收。

## 0.1.51 发布验收补充

- 2026-11-12 关闭代理从 AgentsMirror latest 下载完整 Windows x64 包，1,057,680,859 字节，22.5 秒，SHA-256 与官方包一致；随后通过 Windows 官方签名、发布者、身份和架构检查。此网络结果只代表本机线路。
- 一次性 Windows runner 完成 ChatGPT 官方完整包首装，安装后 Get-AppxPackage 确认官方应用注册；另从正式 Setup 首装 Runtime，原生进程 ready=true，版本正确，已提供本地会话界面。
- 桌面包自带 app-server 在隔离目录中通过 Magpie / ACU 创建线程并完成真实推理，返回 ACU_ACCOUNTLESS_OK。account/read 返回 account=null、requiresOpenaiAuth=false，模型清单可用，任务前后均未生成 auth.json。没有读取或改写真实 ChatGPT 登录凭据。
- 完整 GUI 点击任务尚未验收。新用户目录的应用启动日志确认读到本地配置，云端账户路由不可用是 API 模式的功能边界；不能据此宣称所有云端功能可用。
- 镜像版本滞后、摘要错误、版本不符、过期离线清单、越界重定向均有拒绝回归。WorkBuddy 首装查询官方更新 API 后使用对应架构及 SHA-256。


用量与费用、云端历史账单及重启自动恢复登录的验证见 BILLING.md。Windows 隔离原生退出重启、Cookie 保留、Key 保留及零 Provider 写入已通过。


Windows Runtime rejects Codex route/model/restart writes while the OpenAI.Codex Store app is open (409), before forwarding to Magpie. Unknown process state also blocks these writes. Read-only requests and other agents remain available. This prevents Runtime-triggered app-server termination and hosted identity/relaunch failures; it does not change independent Magpie automation.


## 0.1.57 release integration

The user confirmed the repaired Windows build fixed the desktop crash loop. Windows route writes now stop only the verified owned idle watcher, verify Codex identity/config/model, and restart the watcher on the complete route; failures restore the original files. Advanced restart/catalog-write endpoints cannot bypass this path. Packaged Magpie is pinned to 0.1.3940 for all four kernel architectures. Runtime installer manifests derive from the actual payload and are executed in verify-only mode during packaging. CI installs published 0.1.56, hands off by PID to the new setup, checks ready/version and the actual serving kernel, and verifies existing Codex config/auth digests are unchanged.

Local 0.1.3940 isolated native routing passed initial configuration, invalid-model rollback, cancellation and disconnect. Initial parse/model configuration measured 6.8 seconds before final release runs; this excludes downloads, account sign-in and remote latency. Three-platform package acceptance is recorded in the release workflow, not inferred from local Windows tests.
# Runtime 0.1.79 Media Access

Video candidates and the automatic model are read from the pinned native image
MCP's `tools/list` schema, without a generation request. Enabling video changes
only `generate_video` in the existing managed server's disabled-tools list via
the native Library API; other disabled tools, assignments and custom launcher
options remain intact. That paired kernel had no persisted video-default setting,
so Runtime did not offer a persistent video-default picker. Version 0.1.81
removes the trial prompt and its model picker; native MCP calls remain unchanged.

Release compatibility fixtures now list video models and exercise an old disabled
video tool across all four Agent configuration writers. Browser checks cover
light/dark, desktop/mobile, new model recommendations and explicit video enable.

## Runtime 0.1.135 / Magpie 0.1.4667

The packaged gateway is pinned to the official binary digests. The desktop
Responses WebSocket ends at the local gateway; the managed ACU upstream uses
HTTP/SSE. The release checks that a 744 KB synthetic history and its next
incremental turn both produce text and `response.completed`, and that the
upstream receives the full history without a local `previous_response_id`.

Linux checks passed with the official 0.1.4501 and 0.1.4667 binaries. With a
dedicated test Key and `gpt-6.1-sol`, the candidate completed a short turn, a
full-history turn and an incremental turn through both `console.acucompute.com`
and `acu.best`. The old binary also passed the same live sequence through
Console. This does not reproduce or establish a fix for a specific Windows
ChatGPT Desktop session or network path. The release workflow adds the
isolated Responses regression to the native Windows and macOS checks.

### Image-heavy Codex history (2026-11-22)

New turns on the same key and model completed, but a resumed chat replayed
8.9 MB of JSON, including about 8.4 MB across eleven `input_image` blocks inside
tool results. In one attempt the ingress body read alone took 260 seconds; the
request then reached model routing before the caller canceled. Other retries
ended during the body read. The UI's context token meter does not measure bytes
uploaded. No request contents were needed for this diagnosis.

To resume affected work on Runtime 0.1.135, after stopping the current retry,
open **Manage saved keys and model providers**, edit ACU, and in **Advanced >
Images per request** add `gpt-6.2-sol=2` (use the model actually selected in the
affected chat). Leave any unrelated settings as they are. This opt-in Magpie
setting replaces oldest images in the request with text markers; it does not
edit the transcript, and it protects the latest user message's images. Clear
the model's entry to restore the original behavior. Compact the chat first if
the desktop exposes `/compact` and can complete it; that avoids a persistent
image limit.

The packaged-kernel fixture covers twelve synthetic inline images (eleven tool
results plus the latest user message). Both streams completed locally. The
per-model limit lowered the upstream HTTP upload from 9.6 MB to 1.6 MB, left
tool call/output pairs intact and preserved the latest user image. This does
not change any defaults or establish throughput on the affected Windows link.
## Runtime 0.1.176 / Magpie 0.1.6343

Runtime 0.1.175 bundled Magpie v0.1.5546. The new pin is the official
[yetone/magpie v0.1.6343 stable release](https://github.com/yetone/magpie/releases/tag/v0.1.6343).
All four CLI binaries matched upstream `SHA256SUMS`. Its Ed25519 signature
was verified with the embedded public key and version-prefixed format in
[Magpie's release verifier](https://github.com/yetone/magpie/blob/v0.1.6343/internal/update/signed.go).
The tagged source commit is `3e5d6c017baca9132da41f349a7cca3a47e0c835`.

| Platform | Official CLI | SHA-256 |
| --- | --- | --- |
| Windows x64 | `magpie-cli-windows-amd64.exe` | `7e31bf89382c5b2ddb6a793dba50e1d16405f7c341908e02b136df7763c8fdb5` |
| Windows ARM64 fallback | `magpie-cli-windows-arm64.exe` | `dc1b5711e3e7e98b2aab609befbd151fa08c63839c7f56012437b4816c504bac` |
| macOS Intel | `magpie-cli-darwin-amd64` | `7195e67beec1ae7455a5b1ff2253991ca093e6fc11522f7b139aaa3baf291c1d` |
| macOS Apple Silicon | `magpie-cli-darwin-arm64` | `ae49aafe9cdfc509cfb19081dd002d07056f12dc10f6f817cbfac5e1d08ce54b` |

`--kernel-release-json` feeds both native packaging scripts and uses the same
pin as managed fallback downloads. Windows includes the verified executable in
the setup payload. macOS verifies before signing the app and includes the CLI
in both the app ZIP and DMG. GitHub's release lane builds Windows x64 and both
Mac architectures.

Both recommendations use the ACU IDs `gemini-4-neon` and `gpt-6.3-astra`.

| Entry | Protocol | Existing configuration |
| --- | --- | --- |
| ChatGPT desktop / Codex CLI | Responses through Magpie | Native picker and Runtime recommendation group use the enabled source catalog. |
| Claude Code | Anthropic Messages through Magpie | Native picker uses the enabled source catalog. Existing auxiliary roles stay selected. |
| WorkBuddy | Chat Completions through Magpie | Native synchronization writes the per-task picker. A running client may need to reopen. |
| Hermes | Chat Completions for these picks through Magpie | Native synchronization writes the provider and preserves the current default unless explicitly changed. |
| TapNow Companion | Responses preferred, Chat Completions fallback | The picker follows the enabled Key catalog. An explicit configuration applies a new model to the extension. Sources with only Messages are ineligible. |
| TapNow Backup | Asset backup | This flow has no model field or inference. |
| Native advanced Agent catalog, including Gemini CLI and OpenCode | Magpie-native | Runtime forwards the native UI and model options. Availability is determined by Magpie's per-Agent catalog. Runtime one-click recommendations cover the four workbench Agents. |

Models already enabled and visible appear under recommendations after Runtime
updates. When the saved ACU source still has an old explicit model list, use
Magpie's **Fetch models** and enable the two entries on that source first.
Magpie can refresh on an existing user-configured schedule and include new
models matching the user's existing rules. Agent-specific visibility remains
in effect. Runtime leaves those settings alone. The native fixture covers a
refresh that discovers the IDs while preserving provider picks, explicit
enablement, Agent selection and generated configuration, and loopback requests.
