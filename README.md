# iCloud 隐藏我的邮件管理面板

一个本地运行的 iCloud「隐藏我的邮件」(Hide My Email) 管理面板，基于 [paipaiio/iCloud_Distribution](https://github.com/paipaiio/iCloud_Distribution) 二次开发。它把 HME 别名的创建、停用、收信、验证码识别和分享放在一个 Web UI 里，适合管理自己名下的 Apple ID。

> 仅用于个人自用，请遵守 Apple 的服务条款，保持低频。项目不会注册新的 Apple ID；「隐藏我的邮件」需要 iCloud+。

## 功能

- 自动授权：SRP 登录 + 双重认证（设备推送 / 短信），Cookie 自动保存，密码不落盘
- 别名管理：创建、批量创建、停用、启用、删除、标签和搜索
- 邮件读取：IMAP（App 专用密码，优先）+ Web API（Cookie，回退），扫描 INBOX 和 Junk
- 验证码识别：中英文关键词 + 6–8 位数字回退，邮件详情可直接复制
- 分享链接：为单个别名生成免登录只读链接，可随时吊销
- 多账号：icloud.com.cn / icloud.com，支持 HTTP/SOCKS5 代理
- 本地面板鉴权：首次访问创建管理员账号，bcrypt + HMAC 会话
- 限频调度：单账号低频创建，默认每 10–15 分钟 1 个、每天最多 20 个
- Docker 单容器部署

## 快速开始

### Docker（推荐）

~~~bash
git clone https://github.com/qq541253643-art/apple-email-register.git
cd apple-email-register/iCloud_Distribution
docker compose up -d --build
~~~

打开 http://127.0.0.1:8081 ，首次访问会引导创建管理员用户名和密码。数据保存在 iCloud_Distribution/data/。

docker-compose.yml 默认只绑定本机 127.0.0.1，避免把面板暴露到局域网。如果 8081 被占用，改成 127.0.0.1:18081:8081，访问 18081。

常用命令：

~~~bash
docker compose ps
docker compose logs -f --tail=100
docker compose restart
docker compose down
~~~

### 本机构建

前置要求：Go 1.26+、Node.js 18+（推荐 20 LTS）。

~~~bash
cd iCloud_Distribution/web
npm ci
npm run build
cd ..
go build -o icloud_distribution .
./icloud_distribution -addr 127.0.0.1:8081 -data ./data
~~~

Windows 使用：

~~~powershell
cd iCloud_Distribution\web
npm ci
npm run build
cd ..
go build -o icloud_distribution.exe .
.\icloud_distribution.exe -addr 127.0.0.1:8081 -data .\data
~~~

## 首次配置

1. 打开 http://127.0.0.1:8081 ，创建本地面板的管理员账号。不要复用 Apple ID 密码。
2. 进入「账号」添加 Apple ID：中国区选 icloud.com.cn，其他区选 icloud.com；需要代理就填 HTTP/SOCKS5。
3. 点「自动授权」，输入 Apple ID 密码并完成双重认证（设备推送或短信）。密码只进入本地面板，不会落盘。
4. 去 https://appleid.apple.com 生成 App 专用密码（名称可写 hme-local），回到面板填入 iCloud 邮箱和这个密码，保存并测试 IMAP。
5. 在账号页把「转发地址」切到你的 iCloud 邮箱。HME 别名邮件只有转发到 iCloud 邮箱，面板的 IMAP 才能读到。
6. 手动创建一个别名，用另一个邮箱发测试邮件，在「邮件」里检查 INBOX 和 Junk，确认验证码能识别。

## 安全

- data/accounts.json 含账号 Cookie 和 App 专用密码，data/admin.json 含本地面板密码哈希，data/shares.json 含分享 token。不要打包、截图、上传网盘或提交 Git。
- 面板默认是 HTTP，只适合本机或内网。不要直接把 8081 暴露到公网；需要远程访问时用 SSH 隧道或带 TLS 和认证的反向代理。
- 分享链接等于「免登录查看该别名邮件」，只发给可信的人，用完及时吊销。
- 只使用自己名下的 Apple ID，保持低频。不要批量注册账号，不要绕过 Apple 的限制；收到限流提示就停下来。

## 目录结构

~~~text
├── iCloud_Distribution/   # Go 后端 + React 前端 + Dockerfile
├── tools/                 # 单账号限频调度器
├── deploy/                # Docker 代理/镜像配置示例
├── DEPLOY.md              # 部署、IMAP、验证码、调度器说明
└── UPSTREAM.md            # 相对上游的本地改动记录
~~~

## 上游与许可

- 上游：https://github.com/paipaiio/iCloud_Distribution ，MIT License，版权归 paipaiio
- 本项目在其基础上增加了验证码识别、限频调度、批量任务、通知等功能，详见 UPSTREAM.md
- 根目录 LICENSE 为 MIT；上游原始许可保留在 iCloud_Distribution/LICENSE

本项目按「现状」提供，不提供任何担保。使用前请确认符合你所在地区的法律和 Apple 的服务条款。
