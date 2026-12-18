# AI Space Manager

**Windows 10 / 11 (x64) 本地 AI 项目扫描与安全清理工具。单 exe、WebView2 原生窗口（缺失时回退默认浏览器）、离线可用、不调用大模型、无遥测。**

> A local-first Windows 10 / 11 (x64) utility that scans common folders for AI projects, classifies them using explicit file markers, and offers guarded cleanup with lock, recycle bin, and manual confirmation. Single exe, WebView2 native window with system browser fallback, no network calls, no LLM usage, no telemetry.

> 本项目是个人维护的小工具，不是生产级/企业级软件。当前支持 Windows 10 / 11 (x64)：Windows 11 默认自带 WebView2 Runtime；Windows 10 若未安装 WebView2 Runtime，可一键回退到系统默认浏览器打开，也可用 `--browser` 直接以浏览器模式启动。

## 功能

- 扫描本地固定磁盘或自定义目录中的 AI 相关项目，显示占用空间、最近修改时间、闲置状态与分类标签
- 按文件标记识别 DSH、WorkBuddy、Claude Code、Cursor、Codex、Gemini 等迹象
- 支持带 `PROJECTS.md` 的工作区台账展开；工作区容器与内部项目分别展示
- 项目锁定、受保护路径、二次确认删除、默认回收站与还原
- 浏览 DSH（zstd JSONL）、WorkBuddy（JSONL）及自定义 JSONL/NDJSON 会话目录
- 搜索、筛选、排序、详情抽屉、JSON / Markdown 导出、动态仪表与响应式界面
- 首页动态横条（861–1360px 宽度显示，两端淡出，reduce-motion 下隐藏）

## 项目简介来源

程序**不调用大模型，也不联网**。项目简介按以下优先级生成：

1. 数据目录 `descriptions.json` 中按项目路径配置的人工描述
2. 项目目录 `PROJECTS.md` 中可选的“简介/描述”列（工作区台账）
3. 项目 `README` / `AGENTS` 中的中文首段自动提取
4. 基于识别到的 AI 标记生成规则模板说明

## 安全边界

- 扫描阶段只读；用户不点击不会自动扫描
- 删除必须输入完整项目名；永久删除/清空回收站需要额外勾选确认
- 默认移入工具回收站，可还原；还原时原位置冲突会拒绝覆盖
- 受保护路径、系统/用户外壳目录、AI 状态目录、程序/数据目录、符号链接/联接、包含其他项目的父目录、扫描中的项目、锁定项目不可删除
- 本地 HTTP 服务仅监听 `127.0.0.1`，默认使用系统分配的空闲端口
- 服务校验 Host 与 Origin，仅接受回环访问；GET 首页时签发 HttpOnly + SameSite=Strict 的会话 Cookie，所有 `/api/*` 请求必须携带该 Cookie 或 `X-ASM-Token` 请求头
- 不联网、无遥测；不读取浏览器配置

> 本工具不能替代备份。任何删除操作前请确认目标并自行备份重要数据。

## 系统要求与快速开始

- Windows 10 / 11 (x64)（优先使用系统 WebView2 Runtime；Windows 11 默认自带；Windows 10 若未安装 WebView2 Runtime，启动时会询问是否改用系统默认浏览器打开，也可用 `--browser` 直接以浏览器模式启动）
- 下载 Release 中的 `AI Space Manager.exe`，放到可写目录后双击
- 首次启动不会自动扫描，确认扫描目录后点击「开始扫描」
- 数据默认写入 exe 同目录的 `data\`；不可写时回退到 `%APPDATA%` / `%LOCALAPPDATA%` / `%TEMP%`
- 关闭窗口即退出；浏览器模式下会显示运行提示窗口，点击「确定」或关闭提示窗口即停止本地服务；也可用 `--no-browser` 只启动本地 HTTP 服务

## 命令行参数

```text
AI Space Manager.exe [--port 0] [--no-browser] [--browser] [--portable] [--data-dir <目录>]
```

- 默认端口为 0（由系统分配空闲端口），实际地址写入数据目录的 `ai-space-manager.log`
- `--port <端口>` 可指定端口；`--portable` 保留兼容性，数据默认就在 exe 同目录 `data\`
- `--data-dir` 显式指定可写目录；路径包含空格时加引号
- `--browser`：跳过 WebView2 窗口，直接用系统默认浏览器打开（适用于没有 WebView2 Runtime 的 Windows 10 或需要外部浏览器的环境）
- `--no-browser`：只启动本地 HTTP 服务，不创建 WebView2 窗口

## 数据目录

数据目录包含：`config.json`、`cache.json`、`locks.json`、`trash.json`、可选的 `descriptions.json`、`ai-space-manager.log`（超过 1MB 自动轮换为 `.log.old`）和 `webview2\`。

## 识别规则与限制

- 扫描深度最多 5 层，跳过隐藏目录、符号链接/联接及 `node_modules`、`vendor`、`dist`、`build`、`target`、`.venv`、缓存目录、系统目录等噪音
- 项目标记：`.git`、`PROJECTS.md`、`AGENTS.md`、`CLAUDE.md`、常见语言/框架清单（`package.json`、`pyproject.toml`、`requirements.txt`、`go.mod`、`Cargo.toml`、`*.csproj` 等）
- AI 迹象：`.claude`、`.cursor`、`.codex`、`.workbuddy`、`.dsh`、`.gemini`、`.kimi`、`prompts/`、`skills/`、`CLAUDE.md`、`AGENTS.md`、OpenAI/Anthropic/Gemini SDK 依赖等
- 工作区容器：带 `PROJECTS.md` 的目录会读取「位置」列登记的项目路径作为独立项目展示，并继续发现带标记的子项目；包含其他项目的父目录受保护、不可删除
- 会话来源：自动检测 `~/.dsh/sessions`（可用 `DSH_HOME` 覆盖）与 `~/.workbuddy/projects`（可用 `WORKBUDDY_HOME` 覆盖）；支持自定义 DSH / WorkBuddy / 通用 JSONL、NDJSON 会话目录
- 大文件保护：会话 zstd 文件压缩上限 32MB、解压上限 64MB；通用 JSONL 文件上限 64MB；超限会记录解析错误而不会静默截断

检测是启发式规则，可能把普通项目标为 AI 相关，也可能漏掉没有标记的 AI 项目；详情抽屉会列出识别标记与原因。

## 构建与测试

需要 Go 1.24+：

```powershell
go test ./...
go vet ./...
node --check public/app.js
```

重新生成 Windows 资源（可选，仓库已带 `rsrc_windows_amd64.syso`）：

```powershell
rsrc -ico assets\app.ico -o rsrc_windows_amd64.syso
go build -ldflags "-H=windowsgui -s -w" -o "AI Space Manager.exe" .
```

## 已知限制

- 仅构建并验证 Windows amd64；界面目前为中文
- 项目与会话识别是启发式规则，可能误判或漏判
- 会话支持 DSH、WorkBuddy 与通用 JSONL/NDJSON；专有数据库或二进制格式暂不支持
- 不内嵌 Chromium，默认依赖系统 WebView2 Runtime；缺失时回退系统默认浏览器（提示并确认），也可用 `--browser` 直接启动浏览器模式
- 首次扫描大目录可能耗时；可取消扫描或关闭应用
- 无自动更新、无多实例协调
- Release 中的 exe 可能未经过受信任 CA 签名，Windows 可能显示未知发布者；请核对 Release 中的 SHA256

## 许可证与素材

- **源代码**：采用 [MIT License](./LICENSE) 开源。
- **界面装饰素材**：`public/assets/ai-girls-strip-small.webp` 为项目所有者制作的二创非商业装饰素材，仅保留用于本开源项目的界面展示，**不包含在 MIT 协议授权范围内**；如需二次分发或商业使用，请自行替换该素材。

## 依赖与致谢

- `github.com/jchv/go-webview2`（MIT）
- `github.com/jchv/go-winloader`（MIT）
- `github.com/klauspost/compress`（BSD-3-Clause；部分子包包含 Apache-2.0 / MIT，发布时请按上游各自 LICENSE 文件保留声明）
- `golang.org/x/sys`（BSD-3-Clause）

发布前请按各仓库实际 LICENSE 文件核对并保留版权声明。
