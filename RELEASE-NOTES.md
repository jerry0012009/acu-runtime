# ACU Runtime 0.1.219

- Runtime 启动时就会在后台准备并预热 Paseo 对话服务，打开「ACU 对话」时直接复用已启动的服务，不再从点击时才开始冷启动。
- Windows 等较慢设备的首次启动会自动恢复一次短暂失败，用户不需要手动点击重试。

# ACU Runtime 0.1.218

- ACU 对话直接使用本机 Codex 和 Claude Code 的配置与历史。在「导入会话」里选择原对话即可继续，无需再点「发现本机历史」或授权目录。
- 可以在命令行和 ACU 对话之间接续同一条会话。切换前请先结束原客户端对该会话的占用，不支持两边同时发送。

# ACU Runtime 0.1.217

- ACU 对话本机历史继续跟随当前系统用户，退出或切换 ACU 账号时撤销 Paseo 远程设备凭据与未使用邀请，保留本机工作区和消息数据库，避免旧设备授权跨账号继承。
- 旧版 Paseo 数据库迁移在 `paseo.db`、WAL/SHM 和元数据未完整复制前不会标记完成；中断后可安全重试，保留原始资料且不覆盖新资料。
- 本机 Codex、Claude Code 历史继续通过官方 Paseo 原生导入和续聊机制接入；WorkBuddy 仍不宣称支持 Paseo 原生历史导入。

# ACU Runtime 0.1.216

- 恢复 0.1.196 等旧版的一键更新。Windows x64 和 Mac 两种架构的标准包保留 Runtime 与配套内核，无需先安装中间版本。旧版若误报「更新包缺少可信校验信息」，请重新检查更新。
- 官网和新版应用内下载优先使用北京阿里云 OSS，保留备用下载源。标准包启动后在后台自动准备并校验 ACU 对话组件，可先使用工作台。需要离线安装对话组件时，选用文件名带 `Offline` 的 Windows 安装器或 Mac 应用 ZIP。
- 保留 0.1.215 的账号与本地对话持久化修复。Windows 便携安装、未移入可写应用目录的 Mac 以及不支持应用内更新的早期版本，可从官网下载安装。

# ACU Runtime 0.1.215

- 修复 ACU 对话在 Runtime 更新、重启或官网登录自动恢复后打开新空工作区的问题。云账号资料现在按官方确认的账号 ID 稳定归属，不受临时登录 nonce、凭据刷新或 Key 掩码变化影响；不同账号仍保持隔离，手动 API Key 继续独立隔离。
- 旧版产生的无法可靠确认账号归属的历史目录不会被删除、覆盖或按时间自动合并；请先备份 `office-v1` 原目录，再按账号和 Key 逐一核对后恢复。更新不会上传或合并本地对话。

# ACU Runtime 0.1.214

- 在「ACU对话 → 对话内设置 → 设备」可手动开启第三方 Paseo 中继，点「连接其他设备」，用另一台设备上的 Paseo 扫码或打开一次性邀请链接。配对授予主机所有者权限，只给自己的可信设备使用，不要分享二维码或链接。无需输入本机密码。
- 默认关闭。关闭中继立即断开中继连接，但会保留设备授权；要取消授权，请在设备旁点「登出」，未使用的邀请可点「撤销」。切换账号或完全退出后重新启动，需再次手动开启中继。最小化到托盘不会退出。
- 恢复被误隐藏的工具、项目和工作区等原生设置。保留中文、自动配置、回环监听及本地认证，不启用外部 MCP 服务。

# ACU Runtime 0.1.213

- 修复在 Agent 高级配置中折叠侧栏后窗口黑屏的问题。折叠、展开和拖动侧栏不再重载 Magpie 页面，保留正在编辑的内容和侧栏宽度。
- Windows 发布检查改用上一正式版 0.1.210 实测升级，区分旧版安装超时和安装器错误。

# ACU Runtime 0.1.210

- Windows 新装与更新统一使用适配系统明暗、屏幕缩放的安装进度窗口，保留解压校验、进程交接和回滚。
- 工作台连接就绪后在空闲时预载本地 ACU 对话，切换栏目保留原生页面和草稿。启动不再自动安装 Codex，也不要求已安装 Codex 才能使用 Pi。
- 一键配置改用深橙底白字，改善按钮、开关、模型标签和窄窗导航，合并重复提示。

# ACU Runtime 0.1.209

- Refine the Runtime workbench around neutral Zinc layers with clearer light and dark theme contrast.
- Balance four-Agent desktop layouts in a compact 2×2 grid, reduce repeated connection status and excess header space, and improve narrow navigation.
- Keep route state available to assistive technology while avoiding a second visible connection badge in configured Agent cards.
- Keep Magpie, Paseo, Pi, and all native embedded pages unchanged; Runtime only adjusts its outer shell and integration framing.
- Preserve existing Agent, model, connection, settings, billing, and conversation behavior.

# ACU Runtime 0.1.206

- Office 不再捆绑第二份 Codex CLI；优先复用 Magpie 已管理的实际可执行文件（含非 GUI PATH 和 Windows/macOS 管理目录），缺失时交由 Magpie 原渠道安装，工作台与 ACU 对话共用同一份 CLI 和隔离配置。
- Magpie 启用的 ACU 模型会按 `acu-auto` 优先、其余稳定顺序同步到 Codex、Paseo 和 PI-Desktop；PI 原生提供商、模型别名和用户当前选择保持不变，重新配置账号、Key 或模型后可刷新。
- Windows 安装进度窗口改为高 DPI 适配的连续品牌进度条，Runtime 侧栏支持图标折叠、记忆宽度和拖动调宽；随包构建不再要求不存在的 Codex 文件。

# ACU Runtime 0.1.205

- ACU 对话沿用 Paseo 原生 Web UI，通过外围兼容层首次使用默认 `zinc` 主题并跳过新手引导；用户已有主题、工作区和设置保持不变。
- Windows 与 macOS 自动准备文档目录下的 `ACU对话` 工作区，默认启用 Paseo 工具组和内置技能，并支持 Runtime 左侧导航折叠且记住状态。
- Office 启动前递归创建隔离的 `CODEX_HOME`，同步 Codex 配置/凭据和 Pi 模型目录；完整 ACU 模型清单（含 GPT 系列）会同步到 Paseo/Pi 实际读取的位置。随包 Codex 缺失时改用系统 PATH，仍不可用则显示安装 Runtime 或安装 Codex CLI 后重试的明确提示。
- 增加跨平台默认目录、Codex/Pi 初始化、GPT 模型同步和 Paseo 兼容注入测试。

# ACU Runtime 0.1.204

- 修复 Windows 打开「ACU 对话」时随包 Paseo 服务因标准输出不可用或首次初始化超时而启动失败的问题。启动错误会在对话页面和 `runtime.log` 中显示，页面支持直接重试。
- Windows 安装及应用内更新现在显示原生进度窗口和「约需 1 分钟」提示。安装器解压并校验后直接移入 Office 目录，减少重复文件写入。

# ACU Runtime 0.1.203

ACU Runtime now includes ACU Office, an embedded local chat workspace powered by Paseo. Start conversations directly inside the Runtime window, switch between Codex and Claude Code, and keep history and attachments in the local Office profile without opening PI-Desktop.

Office uses Magpie's native agent configuration for each selected ACU model and keeps the Codex/Claude profiles isolated from the user's existing configuration. The macOS arm64/amd64 and Windows amd64 release packages include the tested Office runtime and its pinned dependencies.

Fixed macOS in-app updates for the full Office bundle: the ZIP can now expand to 2 GiB while release downloads remain capped at 512 MiB.

# ACU Runtime 0.1.201

更新 macOS DMG 安装界面：打开安装镜像后，按箭头将「ACU Runtime」拖入「应用程序」。首次启动若被 macOS 安全机制拦截，请先确认安装包来自官方发布，再前往「系统设置 → 隐私与安全性」，选择「仍要打开」。

# ACU Runtime 0.1.200

首次打开原版 PI-Desktop 且没有工作区或项目时，自动创建并设置 `ACU对话` 默认工作区；已有工作区和项目保持不变。工作区兜底失败不会阻断 ACU 模型同步或打开 PI-Desktop。

# ACU Runtime 0.1.199

Runtime 安装包恢复为精简包，不再内置 PI-Desktop，确保旧版 Runtime 也能可靠完成一键更新。首次启动在后台准备官方 PI-Desktop v0.25.2，安装完成后自动同步 ACU 配置；准备过程不阻塞启动或工作台一键配置，打开「ACU对话」时会沿用实时进度，失败可直接重试。

应用更新和 PI-Desktop 下载继续优先使用阿里云北京 OSS，并在每条线路执行固定 SHA-256 校验；构建脚本限制发布包大小，避免再次超过旧版客户端的更新上限。

# ACU Runtime 0.1.198

Runtime 安装包内置官方 PI-Desktop v0.25.2。Windows 使用 Portable 包部署，macOS 直接包含对应架构的应用；首次打开无需再次下载或经过第二个安装向导，已有 PI 会话和用户数据继续保留。工作台一键配置会在检测到本机已有 PI 时顺手同步模型配置，不触发下载。

Runtime 与 PI 下载优先使用阿里云 OSS，失败后依次尝试 `cdn.gh-proxy.com`、`gh-proxy.com` 和 GitHub 官方地址；所有线路继续执行固定 SHA-256 校验。

「ACU对话」改为打开原版 PI-Desktop 独立窗口，可拖入 PPT 等文件，使用历史会话、文件树、插件及原版局域网和远控功能。图片生成、视频生成仍在页面顶部。

先在工作台登录 ACU 或配置 API Key，再点击「打开对话工作区」。Runtime 会复用随包提供或已有的 PI-Desktop，更新或重开 Runtime 不需要重装。

启动时自动同步 ACU 模型，不用在 PI-Desktop 再填 Key。已有其他默认模型的用户可在原版窗口选择 ACU。若窗口已打开，切换账号或模型后请先完全退出 PI-Desktop，再从这里打开。旧版内嵌聊天数据留在本机，不自动导入原版客户端。对话和选中的文件内容可能随任务发给模型。

# ACU Runtime 0.1.196

左侧「ACU对话」直接打开主窗口里的本地聊天框。沿用工作台已连接的 ACU 和推荐模型，可切换模型、选择工作目录、确认文件操作、停止回复或新建对话。图片和视频生成保留独立快捷入口。

首次进入自动下载并校验约 45–50 MB 的 PI-Desktop 组件，以后复用本地缓存。只需安装对应平台的 ACU Runtime，发布页的 PI-Chat 组件和 PI-Desktop 源码无需手动下载。对话通过本机 ACU 内核调用模型，选中的文件内容可能随任务发给模型。仅在信任操作时批准。

# ACU Runtime 0.1.195

未登录 ACU 或未配置 API Key 时，明确提示「请登录ACU或配置api key」并保留 HTTP 状态码。

# ACU Runtime 0.1.194

内置 ACU 内核已升级至 Magpie v0.1.7559。

# ACU Runtime 0.1.193

修复 Windows「设置 → 应用更新」中点击「更新并重启」后可能无响应的问题。确认后会显示下载进度。校验通过后，Runtime 会启动安装程序，并在退出前显示正在更新和重启。更新失败时会显示具体原因。

WorkBuddy 桌面端的更新进度显示在工作台的 WorkBuddy 卡片中。更新完成并确认已是最新版本后，旧的更新入口和完成提示会自动收起。WorkBuddy 正在安装时，手动更新 Runtime 会提示等待安装完成。

# ACU Runtime 0.1.192

应用内更新优先使用与官网相同的下载镜像 `cdn.gh-proxy.com`。首选镜像和 GitHub 原址下载失败时，会先尝试新增的备用线路 `gh-proxy.com`，再尝试 `ghfast.top`。各线路的安装包均须通过 SHA-256 校验。

更新入口为「设置 → 应用更新 → 检查更新」。发现新版后，选择「更新并重启」，也可下载对应平台的安装包覆盖安装。

# ACU Runtime 0.1.191

ACU内核已升级至 Magpie v0.1.6682。

更新入口为「设置 → 应用更新 → 检查更新」。发现新版后，选择「更新并重启」，也可下载对应平台的安装包覆盖安装。

# ACU Runtime 0.1.189

工作台 → 其他 Agent → TapNow 副驾驶的安装教程支持直接点选任意步骤，也可用 Tab 选中后按 Enter 或空格。查看说明会保留安装进度，连接成功后仍会显示完成提示。

在工作台点击用户名打开「管理连接」，可使用紧凑的「切换登录」按钮，或单独选择「退出登录」。确认退出后，仅撤销 Runtime 当前的官网登录会话，本机已保存的 API Key 和历史会保留。退出后可从工作台重新登录。

更新入口为「设置 → 应用更新 → 检查更新」。发现新版后，选择「更新并重启」，也可下载对应平台的安装包覆盖安装。

# ACU Runtime 0.1.187

TapNow 副驾驶发起非流式模型审阅时，Runtime 等待云端完整响应的上限延长至 325 秒，Chrome 原生消息宿主等待本机 Runtime 响应的上限延长至 335 秒，给接近服务端截止时间的审阅留出接收结果的时间。

# ACU Runtime 0.1.186

Runtime 官方直连下载线路的单次等待时间延长至 180 秒；镜像下载和回退顺序不变。

# ACU Runtime 0.1.184

在工作台切换登录后，自动连接新账号的可用默认 Key，没有默认 Key 时使用首个可用 Key。连接失败时，请在工作台选择可用 Key。

TapNow 副驾驶接入时无需选模型。首次接入优先使用可用的 GPT-6.3 Astra，模型设置移至 Chrome 插件。

# ACU Runtime 0.1.183

点击首页用户名，选择“切换登录”。若当前网页登录已登录，点“退出当前账号并切换”后再登录新账号；本机 Key 不变。

TapNow 副驾驶更新后，点击“复制地址并打开 Chrome”，在地址栏粘贴并回车。点击 TapNow Companion 卡片上的重新加载按钮，再刷新画布。

# ACU Runtime 0.1.182

TapNow 副驾驶在同一账号、Key 和模型设置下保留有效配对。已就绪时不再提示重复配置。更新插件文件后，请在 Chrome 扩展页重新加载副驾驶。切换账号或配对失效后，请重新连接。

首次配置时优先选择 ACU内核已启用的 GPT-6.3 Astra，保留已选的可用模型。

# ACU Runtime 0.1.181

Windows 升级时，安装程序会自动关闭当前安装中占用待更新文件的进程。文件替换失败或新版启动后立即退出时，安装程序会尝试恢复旧版。

ACU内核改进了 Codex 默认登录方式下的桌面接入兼容性。本地代理的默认显示名改为 ACU，已有的自定义名称和真实账号信息保持不变。

使用兼容版 TapNow 扩展时，登录并保持 Runtime 运行，即可在扩展中一键连接，减少反复重连。

# ACU Runtime 0.1.180

ACU内核已升级至 v0.1.6525。Runtime 的界面、提示和内嵌的内核页面，以及相关说明文档，统一把内核称为“ACU内核”。更新后，原有配置、模型选择和 ACU 接入设置保持不变。

Codex 卡片在“高级配置”旁新增“登录方式”，可在 ACU内核提供的几种登录方式之间选择，确认后才会切换，并显示切换结果。Codex 出现接入异常提示时，也可以从提示打开同一入口，并可自行尝试“始终 ACU内核”；Runtime 不会自动更改登录方式。

# ACU Runtime 0.1.179

ACU内核已升级至 v0.1.6466。更新后，原有配置和 ACU 接入设置保持不变。

# ACU Runtime 0.1.178

Runtime 价格页现在直接消费 Router 公共 pricing 的 `capability_benchmark` 字段。随包不再维护第二份 AA 评分表，GPT-6.3 Astra 的 v5.0.2 六档评分、来源和观测日期由当前 Router 生产价目表提供。

# ACU Runtime 0.1.177

模型价格页补充 GPT-6.3 Astra 的 Artificial Analysis v5.0.2 能力评分和各推理配置成绩，官方价对照同步显示该能力参考。能力排序按评测版本分组，组内按最高公开配置分数排序。

# ACU Runtime 0.1.176

ACU内核更新至 v0.1.6343。Codex、Claude Code、WorkBuddy 和 Hermes 的一键配置推荐新增 Gemini 4 Neon 与 GPT-6.3 Astra，沿用所选 ACU Key 和 Agent 的原生模型清单。TapNow 副驾驶也会在相同 Key 的可选模型中推荐这两款。现有默认值和已选模型保留。

# ACU Runtime 0.1.175

模型价格目录按已发布配置的逐模型显示开关实时更新。旧配置缺少该字段时继续展示模型，保留已有客户端可见状态。

# ACU Runtime 0.1.174

「我的偏好」右上角使用一个按钮切换版本：原版显示「切换新版」，新版显示「切换原版」。

# ACU Runtime 0.1.173

模型价格优先展示相对厂商官价的倍率，并标注结算倍率。Embedding 价格默认可见，仅显示输入单价。修复 Windows 发布验证中的 ZIP 解压命令。

# ACU Runtime 0.1.172

模型价格优先展示相对厂商官价的倍率，并标注结算倍率。Embedding 价格默认可见，仅显示输入单价。

# ACU Runtime 0.1.171

模型价格页不再隐藏已发布的 Gemini 4 Carbon。Gemini 4 系列的单价和固定结算倍率均以云端当前价目表为准，不影响模型路由或实际扣费。

# ACU Runtime 0.1.170

「我的偏好」新增版本切换。新版按项目分别展示偏好与事实、方法与流程、案例与过程，支持目录、分类搜索及相关条目跳转。

# ACU Runtime 0.1.169

模型价格和模型选择列表采用 ACU 当前结算价目表的固定倍率。价格页同时显示实付单价和对应价格版本。

# ACU Runtime 0.1.168

WorkBuddy 的「重新启用自定义模型」区分已清除本地标记和未发现可清除标记的结果；自定义模型整组受限时，提示在普通首页对照或联系管理员，不覆盖应用及企业策略。

桌面发布仅在 WorkBuddy 集成或相关安装代码变更时下载官方 WorkBuddy 做干净安装测试，并保留每次发布的隔离配置兼容测试。

# ACU Runtime 0.1.167

工作台 → WorkBuddy → 查看全部模型新增「重新启用自定义模型」。仅在用户点击时清除本机ACU内核条目已有的禁用标记，保留模型名、路由、Key、上下文和其他来源；未找到可清除标记时不写文件。不修改 WorkBuddy 的运行时或企业策略。

ACU内核更新至 v0.1.5546。已有独立ACU内核继续按原规则复用。

# ACU Runtime 0.1.165

设置 → 网络新增「原生 GPT 兼容代理」，默认关闭。开启时查找并验证现有配置、环境变量或 Clash Verge Rev 提供的本地 HTTP / Mixed 代理，只为经ACU内核转发的当前 ChatGPT 账号配置代理。找不到可用代理时不会应用。关闭时只撤回此开关写入的设置，保留用户手动更改。ACU 模型、系统代理、Codex 配置和随包ACU内核版本不变。

# ACU Runtime 0.1.164

倍率仅在 Runtime 内显示，不再为 Agent 菜单改写共享模型名，也不自动清理已有别名。ChatGPT／Codex
通过ACU内核的原生 Agent 设置保留「· ACU」来源后缀；一键配置无需等待后缀同步，失败也不影响接入。
WorkBuddy、模型 ID、路由、扣费和随包ACU内核版本均不变。

工作台模型清单与配置选项显示相对官方价的静态倍率，例如「GPT-6.2 Sol · ACU · x0.05」。
进入页面或打开配置时读取一次价目。没有单一可比倍率时保留原名；图片和视频按价目表的对应
单位比较，估算值标为约数。标签不改变模型 ID、ACU内核配置、路由或扣费。

一键配置直接使用ACU内核的原生接入结果。去掉 Runtime 的重复核验和等待，原生诊断不会
阻断推荐清单和工具配置。只有ACU内核明确报告本机网关被代理拦截时，才在 Codex 自己的
启动环境中补本机直连例外。保留现有代理设置、模型和 Key，不强制重启客户端；运行中的
客户端何时加载配置以原生行为为准。推荐名单、显隐规则和随包ACU内核版本不变。

一键配置会按 Agent 收敛并排序实际 ACU 模型清单。WorkBuddy 通过原生接口生成
模型文件，Runtime 回读ACU内核的 Agent 清单核对显隐和顺序。已运行的
WorkBuddy 可能需要重开。一键配置也会清理从旧目录继承的勾选项，包括已运行过
0.1.156 迁移的安装。「只显示我勾选的模型」中的现有条目不等于逐项手选；无独立
选择记录、未在使用且不在推荐范围内的 ACU 模型会移到「其他可选」，仍可手动
重新启用。已记录的选择、现用模型、关闭的推荐、原生模型和其他来源仍保留。

一键配置保留 Codex 模型的来源后缀，ACU 模型可按「模型名 · ACU」和
ChatGPT 原生模型区分。显示名取自ACU内核的来源设置，模型 ID 和路由保持原样。
发布校验修订：补齐 14 项推荐候选、推荐/其他可选分组及 Agent 级同步的 Playwright 全矩阵验收。

精简一键配置推荐模型，默认保留 14 个常用候选：`acu-auto`、GPT-6.2
Sol/Astra、GPT-6.1 Terra、GPT-6 Luna、Claude Opus 5.5、Claude Fable 5.2、
Claude Haiku 5.5、DeepSeek V4.1 Flash、DeepSeek V4 Pro、Gemini 4 Hydrogen、GLM 5.3、
Kimi K3.1 Pro 和 Grok 4.7。GPT-6.1 Sol 退出默认推荐；同产品线旧版本
仍留在其他可选模型中。

一键配置仅调整所选 Agent 的列表，不停用服务端模型或 Provider；清单未变化时不会
重复写入。旧版归属记录可能混合同步推断和显式选择，两者无法事后区分，已有记录
保守保留。新版不会把正在使用或仅仅可见的模型自动记成手动选择。

模型管理弹窗默认将推荐模型置于上方，并按模型 ID 排序；其他可选模型置于
下方。现有 Agent 的配置、主模型和辅助模型不会因重复同步被替换。

修复 Mac 应用内更新：下载遵循 macOS 手动配置的系统代理及其例外列表；已成功启动并连上控制通道的 Runtime 不会仅因独立ACU内核尚未升级而回滚。更新包校验和启动失败回滚仍然保留。

无法就地替换时，应用会尝试下载并打开已校验的 DMG；退出旧版后将新版拖入「应用程序」即可。若新版启动失败，恢复旧应用，并在 Finder 显示已验证的新版应用。

模型价格新增图片、视频的官方价对照和实付倍率。按对应计费单位比较，可展开查看官方原价、汇率和规格。按官方计算器估算的单张价格标为约数，不改变扣费规则。

修复「用量与费用 → 模型价格」中图片和视频报价显示为空的问题。图片按张或按百万图片输出 tokens 显示，视频显示每秒基础费率；现有扣费规则不变。

一键配置、手动换模型和断开均交给ACU内核原生接口。运行中的独立ACU内核优先复用；支持自动更新时由ACU内核在后台更新，不支持时仍可继续使用。

先接入所有勾选的应用，再按上述规则同步模型并补充工具。一项失败不会撤销已完成的接入。

Mac 0.1.112 及更早版本，或当前版本的应用内更新失败时，请退出旧版，从本次正式版下载对应的 DMG（Apple 芯片选 arm64，Intel 选 amd64），将应用替换到可写的「应用程序」目录后打开。不要直接从 DMG 运行。已保存的 Key 和 Agent 配置不需要重新设置。
Release **0.1.198** bundles the official PI-Desktop v0.25.2 client into the
Windows and macOS Runtime packages. The Runtime installer deploys the client
without a second setup wizard, reuses existing PI data, and the conversation
workspace is ready to open directly. Homepage setup also performs a best-effort
local PI model sync when the client is already present; it never downloads PI as
part of one-click setup. Runtime and PI downloads prefer the Beijing OSS mirror,
then `cdn.gh-proxy.com`, `gh-proxy.com`, and GitHub, with the same pinned
SHA-256 verification on every route.
