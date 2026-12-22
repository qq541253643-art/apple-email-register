# 上游项目

- 仓库: https://github.com/paipaiio/iCloud_Distribution
- 许可证: MIT（见 `iCloud_Distribution/LICENSE`）
- 基线提交: `4a95c51ae78b301a948dadb2db2c4648ef84d20e`
- 获取时间: 2026-12-03

本地在其基础上增加了：

- `internal/mail/code.go`：从邮件主题/正文提取验证码的规则
- `internal/mail/client.go`：邮件详情返回 `verification_code` 字段
- `web/src/components/MailReader.tsx`：在邮件详情中展示可复制的验证码
- `tools/alias_scheduler.py`：单账号限频创建调度器（调用本地 API）
- `internal/account/manager.go`：Cookie 导入支持带 `-b/--cookie` 或 `-H 'cookie: ...'` 的整段 cURL，兼容 Windows 的 `\"` 转义，并过滤被分号误拆的请求头片段
- `internal/account/manager.go`：从 `X-APPLE-WEBAUTH-USER` 提取 dsid 时去掉浏览器 Cookie 的双引号，避免 mccgateway `thread/search` 返回 400
- `internal/server/handlers_alias.go`：创建、停用、启用、删除别名后回写账号的别名统计，首页不再显示旧数量
- `internal/server/batch_job.go`：批量创建改为服务端后台任务，按间隔逐个执行，支持进度查询和停止；连续失败 5 次自动停
- `internal/server/batch_job.go`：任务按滚动 30 分钟最多 5 个、北京时间自然日最多 50 个、单账号总数最多 700 个调度；支持目标总数，状态落盘 `data/batch_jobs.json` 并在重启后自动恢复
- `internal/server/batch_job.go`：识别 Apple 的 `reached the limit` 限流响应，按 2h/4h/8h/12h 冷却重试，不占用每日额度
- `internal/server/batch_job.go`：保守节奏为 12–25 分钟随机间隔、任意 30 分钟最多 3 个、每成功 4 个休息 40–80 分钟；批量任务单次创建不再内部重试
- `internal/hme/auth.go`：国区账号改走 `idmsa.apple.com.cn`（含 Origin/Referer/Cookie 域），按 Apple `signin/init` 返回的 `s2k`/`s2k_fo` 协议派生密码密钥，统一 Frame ID 前缀，并细化 `-20283` 错误提示
- `internal/account/manager.go`：自动授权登录邮箱优先使用 Apple ID（`RealEmail`），再回退 iCloud 邮箱
- `internal/hme/auth_test.go`：补充认证域、SRP 协议派生、认证头和错误解析测试
- `web/src/utils/clipboard.ts` 及 `AccountDetail.tsx`、`ShareModal.tsx`：局域网 HTTP 下复制邮箱/分享链接自动降级到 `execCommand`，并按实际复制结果提示成功或失败

上游为 MIT 许可，保留原始版权与许可声明。
