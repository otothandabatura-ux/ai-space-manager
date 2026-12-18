# 安全说明 / Security Policy

## 安全模型

- AI Space Manager 是纯本地运行的 Windows 工具，不联网、不调用大模型、无遥测，也不上传扫描结果。
- 本地 HTTP 服务只监听 `127.0.0.1`，默认使用系统分配的空闲端口；服务会校验 `Host` 与 `Origin`，仅接受回环地址访问。
- 首次打开页面时会签发 `HttpOnly`、`SameSite=Strict` 的 `asm_token` 会话 Cookie；所有 `/api/*` 请求都必须携带该 Cookie 或 `X-ASM-Token` 请求头，POST API 还要求 `Content-Type: application/json`。
- 扫描阶段只读。删除项目必须输入完整项目名；默认移入工具回收站，永久删除和清空回收站需要额外确认。受保护路径、锁定项目、包含其他项目的父目录、符号链接/联接点等均拒绝删除。
- 应用不会自动扫描：只有用户在界面确认扫描目录并点击「开始扫描」后，才会读取本地文件。

## 报告问题

- 请优先通过 GitHub Security Advisories 私下报告安全漏洞；如果仓库未启用 Security Advisories，可以提交仅包含脱敏信息的 Issue。
- 提交 Bug 或安全问题时，**请勿直接上传未脱敏的导出 JSON / Markdown**。这些文件可能包含本机绝对路径、项目名和会话首句等隐私信息；请先删除或替换为脱敏示例。
- 提交时请提供：应用版本（见页脚或关于信息）、Windows 版本、复现步骤、预期结果与实际结果；日志（`ai-space-manager.log`）和截图请先检查并移除个人信息。
- 请在修复发布前避免公开可直接利用的漏洞细节。

## 支持范围

- 当前支持 Windows 10 / 11 x64（优先使用系统 WebView2 Runtime；缺失时支持回退到本机默认浏览器，安全边界与回环鉴权机制保持不变）。
- 安全修复会尽量在最新 Release 中提供；旧版本可能不再单独维护。
- 这是一个个人维护的本地小工具，不提供企业级 SLA。

## 已知边界

- 项目与会话识别基于文件标记和目录结构，属于启发式判断，可能误判或漏判。
- 若使用自签名证书签名 Release，Windows 可能仍显示发布者未知或被 Smart App Control 拦截；请核对 Release 说明中的 SHA256。
- 更多功能与路径保护细节见项目 README。
