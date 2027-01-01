# ACU Office

基于 Runtime 0.1.206、Magpie 0.1.7559 和 Paseo 0.23.2。Office 随 macOS arm64/amd64 和 Windows amd64 正式安装包发布，保留本地会话文件。

## 使用和边界

- 工作台登录或配置 ACU，打开「ACU对话」。新建会话时选择助手和已启用的模型，发送后会话固定该组合。一次最多 6 个附件，共 12 MiB。文件可从「查看文件」打开。最近一页显示最多 160 条事件。
- Runtime 通过本地兼容层启动 Paseo 原生 Web UI 和 daemon，使用隔离的 HOME、随机回环密码和服务端 bearer 反代，不改写用户原来的 Claude Code / Codex 配置。Codex 复用 Magpie 管理的本机 CLI，并将当前 Magpie 已启用模型写入隔离的 `model_catalog_json`。中继、MCP、语音自动下载和远程入口默认关闭；ACU 网关地址以受控环境变量注入 Paseo agent。退出登录后关闭本地 daemon。
- 默认数据位于系统用户配置目录的 ACURuntime/office-v1。消息、附件和本机代理会话为本地明文。独立目录不构成操作系统安全沙箱。预览请使用测试账号和非敏感材料，核对工具授权后再放行。模型处理需要把内容发至所选供应商。
- Paseo 代码采用 Apache-2.0。打包的 Agent、SDK、内核等依各自许可，Codex CLI 由 Magpie 原渠道管理。正式商用分发前核对第三方授权、模型服务协议和二进制分发许可。

## 构建

使用仓库 go.mod 指定的 Go、Node 22.16 以上版本和 npm。macOS 在配有 Xcode 的对应架构 runner 上运行 `bash scripts/build-macos.sh`；Windows x64 运行 `scripts/build-windows.ps1`。Office 会进入 `.app` 或 Windows installer，并沿用现有安装窗口、卷名和签名。完整安装包上限为 512 MiB，与应用内更新校验一致。

## 验收与后续

1. 运行 `go test -short .` 和 `PLAYWRIGHT_MODULE=playwright node scripts/test-conversation-navigation.cjs`。后者使用模拟的 Runtime 接口。测试覆盖 390 和 1440 像素视口、未登录、附件、发送、历史和原有媒体入口。
2. Linux 隔离环境可运行 `ACU_OFFICE_DIR=/absolute/path/to/office bash scripts/test-office-local.sh`。测试启动隔离 Paseo daemon，检查随机 bearer 反代、原生 Web UI、品牌外挂和关闭流程；正式设备再用测试账号验证真实模型任务。
3. 在干净的 Windows 和 macOS 电脑测试启动、无额外下载、中文路径、拒绝工具授权、停止任务、关闭重启、切换账号、打开生成文件。用已授权的测试账号各执行一次真实文档任务，核对路由、余额和账单。先创建会话、再发送首条消息，以免自动生成工作区标题产生额外调用。测试要求两种助手各两轮共四次模型 POST。工具、多步任务和重试仍可能增加调用。
4. 另行验证签名公证、更新、回滚和包体积。手机联动需要配对、撤销、权限和跨设备鉴权测试。本版未开放网络入口。
