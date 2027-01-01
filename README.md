Release **0.1.126** reconciles unsuccessful Codex CLI exits against explicitly requested fields before deciding success or rollback. Success still requires restored gateway, native Codex validation and unchanged auth; arbitrary catalog failures remain failures. Completed rollback uses a terminal message, not "restoring". Retains **0.1.125** latest flagships, GPT-6/6.1 compatibility, superseded-model migration and **0.1.122** GPT-6.2 price references. The bundled ACU内核 **v0.1.4350** remains unmodified.

Retains 0.1.89's sequential TapNow setup, automatic address/directory copying, native clipboard fallback and receipt-confirmed completion. Same-version setup goes directly to connection. Shared workbenches and GPT-6.1 Sol remain included. See [ACCEPTANCE-0188.md](ACCEPTANCE-0188.md) and the [worktree closeout](INTEGRATION-0190.md).

TapNow uses collapsed Other Agents / Install Other Agents, verified ZIP download/extraction, automatic ACU configuration over Chrome Native Messaging, and receipt-confirmed setup. Chrome Web Store is not required. First unpacked loading and update reload require Chrome user confirmation. See [TAPNOW.md](TAPNOW.md) for verification boundaries.

# ACU Runtime

Wails 原生应用 + 独立内核服务，不需要浏览器。关闭窗口驻留托盘，再次启动唤醒同一实例。

## 安装与使用

一键配置、换模型和断开调用ACU内核原生接口。先完成各应用的接入，再补充推荐模型和工具，单项失败不撤销已完成的接入。已运行的客户端可能在下次打开时才读取新的模型列表。

官网下载：[Windows x64](https://acu.best/api/acu-runtime/download/windows)、[Mac Apple Silicon](https://acu.best/api/acu-runtime/download/mac-arm)、[Mac Intel](https://acu.best/api/acu-runtime/download/mac-intel)。官网优先使用北京阿里云 OSS。[GitHub Releases](https://github.com/jerry0012009/acu-runtime/releases/latest) 同时提供备用下载和文件名带 `Offline` 的完整包。完整安装说明见 [RELEASE-NOTES.md](RELEASE-NOTES.md)。

| 平台 | 安装包 | 安装 |
| --- | --- | --- |
| Windows 10/11 x64 | `ACU-Runtime-<版本>-windows-amd64-Setup.exe` | 双击安装到当前用户目录，开始菜单打开；无需管理员权限 |
| macOS 12+ Apple Silicon | `ACU-Runtime-<版本>-macos-arm64.dmg` | 将 ACU Runtime 拖入 Applications |
| macOS 12+ Intel | `ACU-Runtime-<版本>-macos-amd64.dmg` | 将 ACU Runtime 拖入 Applications |

Windows 依赖 Microsoft Edge WebView2 Runtime。macOS 同时提供 `.app.zip`。应用尚无 Windows 代码签名及 Apple Developer ID 公证；首次打开的系统提示及处理方式见安装说明。macOS 使用 ad-hoc 签名。Windows ARM64 暂未提供安装包。

安装包自带固定官方摘要的ACU内核 CLI。已有独立ACU内核在运行时，Runtime 优先复用，无需先升级。较旧的独立ACU内核如果允许自动更新且提供原生管理接口，Runtime 委托它检查并等空闲安装；否则可继续使用现有版本，并通过ACU内核设置更新。Runtime 不替换或终止独立ACU内核。

老用户可以在“设置 → 应用更新”一键检查并更新。Runtime 从 ACU Runtime 正式版读取发布信息；下载与安装包的 SHA-256 相符才继续。确认后安装器等待当前进程退出，一起更新 Runtime 与它管理的备用内核，再自动重启。失败时保留或恢复旧程序和内核；Key、Agent 与本地配置保留。每个 Runtime 发行版固定经过检查的备用内核版本，详细验证范围见 [COMPATIBILITY.md](COMPATIBILITY.md)。

打开后自动连接，无需找路径、选择管理端口或确认启动。优先通过ACU内核的本机浏览器访问记录连接已运行的管理服务；服务未开启或不可用时，才启动必要的 web 控制进程。ACU内核原生逻辑复用已有推理网关，控制进程不等于第二套推理网关；没有网关运行时才接管。失败才显示原因及“重试”。从托盘退出只停止本次启动的管理进程，不停止复用的外部服务或原有ACU内核。

## 已接入

- ACU对话：在 Runtime 内打开 Paseo 工作区，复用 Magpie 管理的 Codex CLI 或 Claude Code，保留本地会话与附件。顶部另有图片、视频生成入口。

- 托盘快捷面板：单击右下角 ACU 图标弹出原生无边框窗口，复用内核的 Agent / 用量 / 路由三页；点外部收起，右键菜单打开主窗口或退出。面板内“打开主窗口”进入对应详情，窗口操作不会发送给原有内核 GUI。
- 工作台：新用户同时看到三步引导和 Agent 工作台；已有连接直接显示完成状态。登录、Key 选择和连接管理在同一页，账号与手动 Key 管理按需展开。
- 主界面：导航只保留工作台、用量、请求记录、设置。Agent 状态按原生配置、ACU 路由、应用内选模和重启要求表达；单个 Agent 接入先确认再写入。
- 单 Agent 接入：卡片直接打开该应用的推荐配置，兼容模型中优先选 acu-auto；查看默认路由、原有与 ACU 模型、能力影响后确认。只写入所选 Agent，不重复选择应用，也不展示辅助模型同步开关。WorkBuddy 不设默认模型，保留任务内选择。顶部入口命名为“推荐配置”，按推荐值完成首次接入；需要细调时再进入“高级配置”。
- 接入开关：卡片上方的大开关管理整个 Agent 的本地接入，不代表所有模型都交给 ACU。WorkBuddy 管理附加模型列表；关闭时按内核预览移除其管理的附加项，可能包括其他来源，不宣称只移除 ACU。失败留在弹窗，不退出应用。
- 模型清单：四个 Agent 用同一张连续清单表达 `角色 → 模型`、`＋新增模型`、`原生保留`，默认模型直接在箭头行切换。不再分多个说明区块。详情支持搜索，来源标识与候选点击具体行才展开；尚未接入显示“可添加”，未知原生信息不填解释性占位。模型显示开关、批量显示、排序和当前模型保护直接复用内核原组件。
- Codex 边界：固定内核在 ChatGPT 登录模式下使用统一本地入口，再区分原来源与自定义模型；不是每个模型分别绕过网关。API 接入 / 账号用尽回退的行为不同，不承诺原生模型一直可用。这个结论不泛指 ChatGPT 桌面应用。
- 推荐预览：模型来自内核的 Agent 选项与当前 Key 的交集；WorkBuddy 使用来源模型并说明实际列表遵循已有开关。图片与搜索读取内核现有共享配置并显示具体来源、关闭、缺失或读取失败；不把“已有配置”当成“已验证可用”。默认由ACU内核 Library 添加识图、生图及可配置的搜索 MCP，可取消。共享模型保持用户显式选择；首次推荐当前 Key 下的 GPT-6.1 Sol 和 Sunburst。工作台「图片与搜索」可随时更换。
- Agent 日常管理：展开原版 Agent 行，切换模型 / 推理强度、接入或断开；可看到重启提醒。沿用原版选项、写入、还原预览与确认，不另写备份 / 还原逻辑，也不停止其他 Agent 或全局网关。WorkBuddy 等保留应用内选模，原版折叠列表可展开其余 Agent。
- 用量 / 路由：直接读取内核原生统计、图表和请求轨迹；可能包含本机会话日志和其他来源。费用是估算，不代表 ACU 账单或节省金额；不推断 acu-auto 云端最终模型。
- ACU 连接：已有 Key 不强制登录；可网页登录 / 注册并选择账号 Key，也可直接粘贴 Key。官网撤销 Key 每 30 秒检查一次，配置前再次检查，不发收费推理请求。
- 账号登录：在独立原生窗口打开 `console.acucompute.com`，保留网站安全验证；登录后自动返回并连接第一个可用 Key，窗口隐藏后负责后台续期。首页可切换 Key，未自动返回时可点击窗口底部“立即连接”。不收集密码。
- 账号登录：新登录固定使用 `acucompute.com`（实际安全登录页为 `console.acucompute.com`），不再让用户选择站点；首页 Key 管理保持内联。
- 准备模型：只读取可用模型列表，复用内核保存 Chat / Responses / Messages 三种入口；不会自动发收费测试请求，也不会在连接账号时直接修改 Agent 文件。
- Agent 配置：由 Runtime 按 Agent 打开原生模型配置，并直达图片、联网搜索及 MCP 工具模块；选择、配置、还原预览和统计仍由内核原生组件完成。
- 设置：仅保留系统主题、托盘行为和退出入口。第三方许可文件随安装保存在本机，不在用户界面展示。
- 外观：ACU 黑 / 琥珀黄 / 白；外壳、弹窗与内核模块实时跟随系统明暗，不改内核保存的主题。

Windows 已验证真实 acu.best 会话回传、账号 Key 读取、默认 Key 入核；另有隔离原生测试验证 Key 切换。未完成：console.acucompute.com 真实登录、ACU 云端推荐配置自动导入、CC Switch 检测、节省 / 纠偏数据、服务端控制更新、开机启动、签名 / 卸载、Mac 完整业务验收、异步视频。一键接入使用选定 ACU 来源的主模型；WorkBuddy 保留全部可选模型与应用内选择，不主动关闭其他来源。不等于已验证全部多模态能力。

账号访问令牌只保存在 Go 内存中，到期前两分钟通过隐藏的官网窗口自动续期；断网、限流和网站验证故障退避重试，不因短期令牌到期要求重新登录，也不重新选择或覆盖模型 Key。只有续期会话被确认失效、撤销或切换时才要求重新登录。续期 Cookie 仍由系统 WebView 管理，不读取或复制到 Go。登录后保存无令牌的账号与会话标识；重启时通过隐藏官网窗口自动恢复同一会话，不重复选择或覆盖 Key。旧版升级后需先登录一次。已保存的模型 Key 仍在内核中，无需重复连接。原生消息校验官方来源、窗口与随机状态，不经 URL、日志或跨站本机请求；刷新还校验账号与服务端会话一致。账号列表最多读取前 100 个 Key；无可用 Key 时保留手填兜底。

## 构建与测试

需要 Go 1.26 及以上。Windows 构建包含离线内核的开发安装包：

```powershell
.\scripts\build-windows.ps1
```

macOS 原生应用、DMG 与 ZIP（在对应架构 Mac 上运行，需要 Xcode 命令行工具）：

```sh
bash scripts/build-macos.sh
```

GitHub Actions 在推送 `v版本号` 标签后构建 Windows x64、macOS arm64 / amd64，全部检查通过再发布含 SHA-256 清单的 Release。推送新标签时在发布主机运行 `python3 scripts/mirror-release.py v版本号`，用本机同步工具在草稿阶段优先上传官网安装器、更新 ZIP 和对话组件到北京 OSS，最后同步 `SHA256SUMS.txt`。工作流最多给镜像三分钟，超时仍提供 GitHub 和代理下载。不要将离线包改成标准文件名：旧版更新器只接受标准文件名，且会把超过 128 MiB 的包误报成摘要缺失。

标准安装包和更新 ZIP 包含 Runtime 与配套内核。启动后自动从北京 OSS 或备用源下载对应平台的 `ACU-Office` 包，按主程序内置的 SHA-256 验证并缓存，准备期间工作台可正常使用。`Offline` 安装器和 Mac 应用 ZIP 包含完整对话组件。Office 包含 Paseo 和 Claude Code 的固定依赖，Codex 复用 Magpie 管理的本机 CLI。

PI-Desktop v0.25.2（LGPL-3.0）作为独立可执行边界由 Runtime 在后台下载并安装。Runtime 通过客户端的 `pi-desktop-host-core` 协议 11 同步专属 ACU 服务及可用模型，不直接写 SQLite，不复制云端 Key。默认数据目录为 `~/.pi-desktop`，也识别原版设置迁移后的目录。已经运行时只唤起窗口，不并发启动第二个写入进程；要更新模型列表，请完全退出客户端后再打开。`ACU_PI_TEST_CORE=/path/to/pi-desktop-host-core go test -run '^TestPi' -v .` 使用临时数据目录验证配置和会话保留。

可选的 Linux 真窗口测试：解包官方 `.deb`，设置 `ACU_PI_TEST_DESKTOP` 指向其中的 `opt/PI-Desktop`，`ACU_PI_TEST_KERNEL` 指向 Magpie CLI（均为绝对路径）。在临时目录安装 `playwright` 和 `pptxgenjs`，设置 `NODE_PATH` 为其 `node_modules`，`PLAYWRIGHT_MODULE=playwright`，运行 `xvfb-run -a go test -count=1 -run '^TestPiDesktopWindow$' .`。测试将示例 PPT 拖入原版窗口，经真实本地网关请求模拟上游并检查回复。

只构建 Windows 原生应用：

```powershell
go build -tags desktop,production -ldflags '-H windowsgui' -o 'bin/ACU Runtime.exe' .
.\bin\ACU Runtime.exe
```

```sh
go test ./...
go test -tags desktop,production ./...
go vet -tags desktop,production ./...
node --test tests/*.test.cjs
```

Agent 路由界面集成测试（需工作区 `.build` 中已有 Playwright、Chrome 和缓存的原版内核界面资源；全部写入均指向隔离 API，不修改真实 Agent）：

```powershell
go build -o '../.build/acu-runtime-routing-web.exe' .
node scripts/test-agent-routing.cjs
```

Windows 隔离原生登录 / 续期测试（需工作区 `.build` 中已有 Playwright，先正常退出运行中的 Runtime）：

```powershell
go test -c -tags desktop,production -o '../.build/acu-runtime-native-login-smoke.exe'
node scripts/test-native-login.cjs
```

使用临时 WebView profile 和模拟账号验证 5 秒访问令牌到期、503 重试、后台续期及 Key 保持；不读取真实登录 Cookie、不写真实 Agent 配置。

不带 desktop 标签的构建只用于开发网页调试，不自动下载 / 启动内核。Mac 原生构建须在 Mac 上准备 Wails 所需的 Xcode 工具链，不能用 Windows 的服务交叉编译冒充。

## 开发约定

- **一键配置的职责边界**：Magpie 负责 Agent 接入、写入和生效，Runtime 直接消费原生返回，不另做接入轮询、文件哈希、进程或会话检查，也不把原生状态提示变成额外的通过条件或用户步骤。保留请求范围、明确选模和模型清单并发保护；真实原生错误照常报告。清单同步和可选工具各自报告结果，不反向否定已保存的接入。
- WorkBuddy 的「重新启用自定义模型」是独立的显式修复，不参与一键配置或普通同步：Magpie 原生接口会保留 WorkBuddy 本地禁用标记，因此此操作仅移除已确认指向当前本机 Magpie 的受管条目上的 `disabled: true`，不改目录、模型名、凭据或客户端策略。
- 桌面发布对比上一个已公开的正式版本，只有 WorkBuddy Native 集成或相关安装代码有变更时，才在干净运行器下载并安装官方 WorkBuddy；找不到基线时照常测试。可在手动运行发布工作流时指定 `workbuddy_install_smoke`。普通发布仍验证随包 Magpie 的 WorkBuddy 接入、模型文件修复和其他 Agent 接口，不依赖真实 WorkBuddy 安装包。
- `ACU_KERNEL_PATH` 可指定已有可执行文件；开发者使用 `--kernel-url` 连接已有本机管理接口，管理 Key 通过 `ACU_KERNEL_KEY`，不进入页面。不要把模型网关端口当管理端口。
- 管理服务只监听回环 IP；写入校验本机会话、Host / Origin / FetchSite。代理支持 SSE，前端不接触上游鉴权 Cookie。
- 原版 HTML / JS / CSS 由本地代理嵌入；本版本针对 Magpie `v0.1.3909` 做 API 与 Agent 模型目录兼容检查，不承诺任意版本 DOM 都兼容。升级内核须通过固定版本与校验清单发布，不直接跟随 latest。
- 安装、主题与嵌入测试使用隔离目录 / API，不发收费模型请求、不替用户应用推荐配置。配置入口不等于所有模型已经支持图片、PDF、搜索或视频。

需求与分工见上层 `ACU-Runtime-开发文档-v1.19.md`。开源许可见安装目录中的 `THIRD-PARTY-NOTICES.txt`。


应用更新网络：版本信息优先读取 GitHub 官方发布记录，不可用时尝试公开代理 gh-proxy.com。Runtime 安装包优先走阿里云 OSS，再回退 `cdn.gh-proxy.com`、`gh-proxy.com` 和 GitHub 原址。每个镜像最多可下载五分钟，保留 SHA-256 与随包内核校验。旧版本可通过官网下载新版安装包覆盖安装。

## 图片与搜索一键配置

「推荐配置」默认勾选「同时配置图片与搜索工具」。Runtime 仅调用ACU内核的 `/api/settings`、`/api/library/servers/save`，由内核处理 Codex、Claude Code、Hermes、WorkBuddy 的配置格式、备份与分配；不另建 MCP 服务或路由器。主界面和设置中的「图片与搜索」可更换识图 / 生图模型；模型设置由ACU内核共享。工具目录保留完整的工具开关、模型来源与路由调整能力。

首次识图优先推荐当前 ACU Key 提供的 `gpt-6.1-sol`，生图推荐 `gpt-image-2.5-sunburst-2026-09-08`（或其 Sunburst 别名）。已有选择及 `off` 保留。没有推荐候选时提示用户手选，不随意改用其他生图模型。配置状态不代表收费推理已验证成功；Agent 自己决定工具调用，不保证原生能力与 MCP 的固定优先级。

识图、生图和搜索复用ACU内核原生 MCP，应用内使用 `acu-vision`、`acu-image`、`acu-search` 名称。工具定义由原生目录安装，不再额外准备 uv、Python 或 DuckDuckGo MCP。模型候选与自动选择由内核提供，不维护型号专属的能力名单，也不以 Runtime 本地 profile 缺失禁用视觉输入。
未配置搜索来源时使用内核免 Key 搜索；已有来源和显式停用保留。旧版 Runtime 管理的搜索工具在原生工具成功接管后解除重复分配，原记录保留。自定义 MCP、禁用工具和高级选项不自动删除。

新增工具需重新打开 Agent，WorkBuddy 首次仍需信任。PDF 文件读取继续由 Agent 文件工具处理，扫描件需 OCR / 转换，HTTP 图片结果应及时保存；这些边界不因添加 MCP 自动消失。


### 0.1.52 简化日常配置

工作台「一键配置」默认只需选择应用，首次接入使用推荐模型并自动准备图片与搜索工具。调整模型和范围放在折叠项中；已接入应用默认保留主模型与可见性。想替换时须显式勾选。部分失败只重试未完成应用或工具。

「图片与搜索」用状态与按钮表达应用配置；保存模型设置通过独立模式只修改用户选中的共享模型字段，不安装依赖、不读写应用工具配置。重新配置工具保留显式共享模型和内核工具选项。搜索服务地址、模型来源、工具权限和分配在「高级设置」中直达内核相应模块。返回后重新读取内核当前设置。自定义工具选项以「自定义设置」提示；配置完成与实际推理连通性不混用。


### 图片与搜索管理页

常用模型、应用工具和高级设置使用独立区域；保存按钮只在模型表单内。高级设置合并为「模型与搜索设置」和「工具与应用分配」两个入口。返回工作台或进入高级设置时，只有实际模型修改未保存才弹出保存 / 放弃 / 继续编辑提示；保存失败保留修改并停留原页。从内核返回会重新读取当前设置。


### 通用工具统一检查

图片与搜索页面的「通用工具」仅提供一个「一键检查并补齐」按钮，按应用调用内核完成配置同步，保留已有模型和工具自定义选项。各应用正常时只显示接入状态，失败时才出现错误和单独重试。此操作不重置模型推荐、不发送付费推理请求，也不将配置写入成功等同于业务调用已验证。


### 0.1.42 验收修正

一键配置优先复用ACU内核内置的免 Key You.com 搜索（其免费额度和可达性由服务方决定），无需额外 Python/MCP 依赖。已有搜索来源及显式停用保留；现有 DuckDuckGo MCP 不删除，仍可在内核中调整。搜索可以使用应用原生服务或内核来源，不强制经过 ACU 上游。

ACU 的 `acu-auto` 目录尚未报告上下文时，通过 ACU内核原生 `provider set <id> context.acu-auto=922000` 补齐；其他模型沿用内核目录报告的各自窗口，显式用户覆盖保留。已确认修复后本机 Hermes 能启动并完成真实 ACU 请求；这不等于已发送 92 万 token 做压力验证。

WorkBuddy 桌面端 GPT-6.1 Sol 已实际调用官方 `workbuddy-pdf` 提取正文、转换页面并识图核对。组件发现偶有退出码 127，同一桌面新任务可成功，后续任务也出现过复发；不将单次成功视为组件稳定性已修复。Runtime 不另外安装 PDF 解析器，也不修改用户的应用权限。禁止本地命令的任务指令会限制其正常文件处理，正常只读解析可以使用现有工具。


推荐工具同时通过ACU内核技能库分发 `acu-image-tools`：普通生图请求优先发现并调用已配置的图片 MCP，未指定模型时沿用共享生图设置，不静默替换成消耗应用积分的原生 ImageGen。仅为调用指引，不能强制客户端工具选择；用户明确指定原生服务时尊重选择。工具可用性、首次信任与客户端技能加载仍需实际验收。已有同名用户技能和用户修改不覆盖。


### 0.1.43 组件发现与后台探测

Windows 没有注册 WSL 发行版时，通过 ACU内核原生 `settings set noWSLAgents on` 停止无用途的 WSL 探测；不调用 wsl.exe 判断安装状态。已有发行版及无法确认的环境保留设置。后续安装 WSL 的用户可在内核高级设置重新开启探测。

WorkBuddy 已安装官方 `external-packages/pdf-cli/workbuddy-pdf.exe` 时，一键配置及已接入用户的 Runtime 启动会补齐其官方启动器支持的 `env.WORKBUDDY_PDF`。不覆盖用户已有值（含显式空值），不修改内置技能或沙箱/审批，不安装其他 PDF 工具；组件尚未安装时保留原行为。现有 WorkBuddy 应用需重新打开或新建任务以加载配置。文本提取与扫描件页面渲染通过官方启动器验证，扫描件 OCR/识图仍使用应用现有能力。


### 没有 Agent 时安装并接入

工作台在未检测到任何 Agent 时显示“安装并配置 WorkBuddy”。用户先连接 ACU，再显式点击安装；运行时使用国内腾讯官方 download.codebuddy.cn 固定 5.9.3.42398134 的 Windows/macOS 架构包及官方 API 提供的 SHA-256，不需要境外镜像或额外包管理器。Windows 使用厂商 NSIS 静默安装并核验腾讯签名；Mac 使用官方 ZIP 校验签名，安装到 ~/Applications，不覆盖已有应用。第一次启动由官方客户端初始化目录，内核重新检测后复用现有配置接口；已有模型、共享工具选择和登录状态保留，新增工具可能需要保存工作后重开应用。WorkBuddy 是否要求账号由客户端决定，不绕过登录、协议或安全确认。

ChatGPT 使用 OpenAI 官方完整 MSIX（Windows x64/ARM64）或 DMG（macOS），直接下载 persistent.oaistatic.com，不再跳转 Microsoft Store 网页安装器。Windows 验证 Store 签名、固定发布者、OpenAI.Codex 身份和架构后交给 Add-AppxPackage；含系统服务，可能需要当前用户确认管理员权限。Mac 验证 Developer ID、公证与架构，安装到 ~/Applications，已有应用不覆盖。完整包约 1 GB，下载完成后保留在用户缓存 ACURuntime/agent-packages；也支持在 Runtime 可执行文件旁的 agent-packages 中预放原版官方包，每次使用仍验证签名。正式普通安装包尚未内含第三方客户端。

没有 ChatGPT 账号时，ACU内核 0.1.3909 根据客户端登录状态自动使用本地 API provider，ACU 复用此逻辑，不写入或伪造 auth.json、不清除已有登录。隔离测试确认 config.toml 指向 magpie，未要求 OpenAI 认证，未生成 auth.json；已有登录由内核保留。该模式提供本地 Agent 与所配置模型，云端账号功能仍需官方登录。没有账号的完整桌面交互仍需新用户设备验收。下载地址在本机关闭代理后 HEAD 可直达，但不能据此保证所有国内运营商可用。

安装流程后台状态支持页面重载恢复、避免重复并发安装。正常测试不安装第三方应用；发行 CI 在一次性 Windows/Mac runner 上显式执行 ACU_AGENT_INSTALL_SMOKE=1 的官方包安装检查。


### 0.1.52 首页更新与启动通知

桌面窗口启动后自动检查一次 Runtime 正式版；发现新版时显示确认弹窗，取消后首页仍保留入口。用户确认后才下载并校验 SHA-256。Windows 默认安装和 macOS 可写应用目录支持一起替换 Runtime 与配套内核并重启，已有 Key 和 Agent 配置保留。Mac 使用对应架构的 ZIP、完整应用验证及独立替换助手，启动验证失败恢复旧应用；DMG/隔离临时目录和不可写目录不强行覆盖。0.1.112 及更早的 Mac 客户端需先手动安装 0.1.114 一次，之后可应用内更新。配套内核固定为发行版验证版本，不盲目追踪上游 latest，不覆盖自定义独立ACU内核。

首页低强调更新栏提供检查更新和全部更新。Agent 卡片仅在ACU内核 `/api/agents/cli` 明确报告 `update=true` 时显示更新按钮，调用原生 `/api/agents/cli/{id}`，按原来的安装方式更新。Codex CLI 明确标注为 CLI，不能冒充 ChatGPT 桌面版本；WorkBuddy 桌面目前无此原生 CLI 更新接口，继续使用应用内更新。全部更新逐个处理可更新项，保留逐项结果；全成功后才更新 Runtime，失败时不自动退出掩盖错误。

Windows 首页及设置另有“更新 ChatGPT 桌面端”，用户确认后重新下载官方 latest 完整包，验证签名并使用系统部署，不降级已有更新版本。客户端自带更新保持开启。该入口不宣称提前检测到桌面新版；它与ACU内核的条件 CLI 更新按钮分开表达。


### 安装包大小与按需下载

默认只发布轻量 Runtime 安装器（本轮 Windows x64 构建约 62 MB），包含配套内核，不默认捆绑约 450 MB 的 WorkBuddy 与约 1.06 GB 的 ChatGPT。只有用户点击安装相应客户端时才下载该客户端；已安装应用直接复用。完整下载放在用户缓存中，每次安装前仍校验签名/摘要。ChatGPT 使用强 ETag + Range / If-Range 续传，同一版本中断后可续，latest 变更时重新下载，已完成且 ETag 未变时跳过重复下载。客户端自己的增量更新保留，Runtime 的完整包更新作为备用入口。

可选离线分发（不进入普通更新包）：先执行 build-windows.ps1，再将两个原版官方包放到指定目录，执行 `scripts/build-offline-windows.ps1 -PackageDirectory <目录>`。生成独立 ZIP，解压后安装器与 agent-packages 同级，安装时复制到本机，按需安装时重新验证。该包用于不能在线下载或集中部署的场景。


### 用量与费用

新增“本机用量 / ACU 账户 / 模型价格”三个子页。保留原生本机统计；账户页读取官网余额与全部 Key 的历史消费，支持 24 小时 / 7 天 / 30 天及分页，精确费用来自云端历史记录，旧记录明确标注额度换算。价格页支持搜索、单价排序、缓存与长上下文价格详情。无需修改 ACU frontend；数据范围、登录恢复和验证见 [BILLING.md](BILLING.md)。


### Windows ChatGPT 国内滚动线路

使用 https://codexapp.agentsmirror.com/latest/win-x64 （ARM64 对应 win-arm64），只允许该服务和已经核对的 IHEP 对象存储路径重定向；备用 OpenAI 官方完整包。每次在线安装读取镜像清单与官方 windows-store-update.json，官方明确更新时拒绝滞后镜像；官方暂不可达时只接受七天内镜像清单。镜像下载验证清单 SHA-256、大小和 Appx 版本，再验证官方签名及身份；这些检查不依赖镜像声称可信。普通缓存不能跳过 latest 查询，显式离线包另行处理。下载已在关闭代理的本机验证，不能承诺所有国内运营商时刻可用。没有改动或重启 ACU 生产 API。
