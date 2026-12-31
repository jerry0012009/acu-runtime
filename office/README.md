# ACU Office preview

基于 Runtime 0.1.201、Magpie 0.1.7559 和 Paseo 0.23.2。此分支只做独立预览。不要直接打正式标签。现有生产安装脚本不会自动装入 office 目录。恢复主线构建即可回退，保留本地会话文件。

## 使用和边界

- 工作台登录或配置 ACU，打开「ACU对话」。新建会话时选择助手和已启用的模型，发送后会话固定该组合。一次最多 6 个附件，共 12 MiB。文件可从「查看文件」打开。最近一页显示最多 160 条事件。
- Runtime 调用 Magpie 原生 agent config，生成本次配置。聊天使用隔离的 HOME，不改写用户原来的 Claude Code / Codex 配置。Paseo 只在回环地址使用随机密码，不启用中继、远程控制、语音自动下载或 Web 客户端。退出登录后关闭本地桥。登录身份发生变化后，历史对话可能不再显示。
- 默认数据位于系统用户配置目录的 ACURuntime/office-v1。消息、附件和本机代理会话为本地明文。独立目录不构成操作系统安全沙箱。预览请使用测试账号和非敏感材料，核对工具授权后再放行。模型处理需要把内容发至所选供应商。
- Paseo 代码采用 Apache-2.0。打包的 Agent、SDK、内核等依各自许可。正式商用分发前核对第三方授权、模型服务协议和二进制分发许可。

## 构建

使用仓库 go.mod 指定的 Go，Node 24 和 npm。macOS 在配有 Xcode 的 Apple Silicon 上运行 `ACU_OFFICE_PREVIEW=1 bash scripts/build-macos.sh`。输出到 dist/release，沿用现有安装窗口和 ad-hoc 签名。普通发布 100 MiB 上限维持原样，完整预览包另计。

Windows x64 在仓库根目录用 Git Bash 构建便携版。将 kernel_install.go 对应版本并通过 SHA-256 校验的 magpie-cli-windows-amd64.exe 放在 dist/preview/kernel/acu-kernel.exe。

```bash
mkdir -p dist/preview/{office,kernel}
go build -trimpath -tags desktop,production -ldflags "-s -w -H windowsgui" -o "dist/preview/ACU Runtime.exe" .
cp web/THIRD-PARTY-NOTICES.txt dist/preview/
cp office/package*.json dist/preview/office/
(cd dist/preview/office && npm ci --ignore-scripts --no-audit --no-fund && node ../../../office/stage.mjs)
```

## 验收与后续

1. 运行 `go test -short .` 和 `PLAYWRIGHT_MODULE=playwright node scripts/test-conversation-navigation.cjs`。后者使用模拟的 Runtime 接口。测试覆盖 390 和 1440 像素视口、未登录、附件、发送、历史和原有媒体入口。
2. Linux 隔离环境可运行 `bash scripts/test-office-local.sh`。需传入绝对路径 ACU_KERNEL_PATH 和 ACU_OFFICE_DIR，后者包含 worker.mjs、node_modules、bin/node、bin/codex 和 Claude SDK 原生程序。测试使用本机模拟模型和管理端，真实 Magpie、Paseo、Claude Code、Codex，禁止使用生产账户。
3. 在干净的 Windows 和 macOS 电脑测试启动、无额外下载、中文路径、拒绝工具授权、停止任务、关闭重启、切换账号、打开生成文件。用已授权的测试账号各执行一次真实文档任务，核对路由、余额和账单。先创建会话、再发送首条消息，以免自动生成工作区标题产生额外调用。测试要求两种助手各两轮共四次模型 POST。工具、多步任务和重试仍可能增加调用。
4. 另行验证签名公证、更新、回滚和包体积。手机联动需要配对、撤销、权限和跨设备鉴权测试。本版未开放网络入口。
