# 部署与使用说明

## Docker 部署

~~~bash
cd iCloud_Distribution
docker compose up -d --build
docker compose ps
~~~

打开 http://127.0.0.1:8081 。首次访问创建管理员用户名和密码。数据目录是 iCloud_Distribution/data/，重启不会丢。

docker-compose.yml 默认只绑定 127.0.0.1。如果 8081 被占用，把 ports 改成 127.0.0.1:18081:8081，访问 18081。

查看日志和状态：

~~~bash
docker compose logs -f --tail=100
curl -s http://127.0.0.1:8081/api/ui/status
~~~

## 本机构建

前置要求：Go 1.26+、Node.js 18+（推荐 20 LTS）。

~~~bash
cd iCloud_Distribution/web
npm ci
npm run build
cd ..
go build -o icloud_distribution .
./icloud_distribution -addr 127.0.0.1:8081 -data ./data
~~~

新克隆的仓库里没有 web/dist，必须先构建前端，否则 go build 会报 pattern all:web/dist: no matching files found。

## 首次配置

1. 打开 http://127.0.0.1:8081 ，创建管理员用户名和密码。这个账号只用于访问本地面板。
2. 进入「账号」，添加你的 Apple ID：
   - 名称随意；
   - 中国区 Apple ID 选 icloud.com.cn，其他区选 icloud.com；
   - 如果本机需要代理才能访问 iCloud，填 HTTP/SOCKS5 代理。
3. 点「自动授权」，输入 Apple ID 密码，按提示完成双重认证（受信任设备推送或短信）。
   授权成功后 Cookie 会自动保存，密码不会落盘。
4. 设置 App 专用密码（IMAP 读信要用）：
   - 浏览器打开 https://appleid.apple.com ，登录同一个 Apple ID；
   - 进入「登录与安全」→「App 专用密码」，生成一个，名称可写 hme-local；
   - 回到面板账号页，填入 iCloud 邮箱和应用专用密码，保存后面板会测试 IMAP 连接。
5. 在账号页把「转发地址」切到你的 iCloud 邮箱。
   HME 别名收到的邮件只有转发到 iCloud 邮箱，面板的 IMAP 才能读到；转发到 Gmail 等外部地址时面板看不到。
6. 点「创建」手动建一个别名测试，或按下面的调度器低频创建。

## IMAP 说明

- 服务器：imap.mail.me.com:993，SSL，由面板内部处理。
- 登录账号是 iCloud 邮箱地址，密码必须是 App 专用密码，不是 Apple ID 密码。
- 面板会扫描 INBOX 和 Junk；iCloud 有时把别名邮件判为垃圾邮件。
- 读取是面板按需发起的出站连接，不需要在路由器上开放端口。
- 账号页和邮件页出现 IMAP 标签，说明走的是 App 专用密码通道；显示 Web API 说明还在用 Cookie 回退。

## 验证码提取

打开某个别名的「邮件」，点开一封邮件，详情顶部会显示「识别到验证码」，旁边可直接复制。

提取逻辑在 iCloud_Distribution/internal/mail/code.go：

- 先匹配中文关键词（验证码、校验码、确认码、动态码、安全码、一次性密码）；
- 再匹配英文关键词（verification code、security code、passcode、OTP 等）；
- 最后回退到独立的 6–8 位数字。

这是辅助识别，遇到邮件模板特殊或没有关键词时，以原文为准。

## 限频调度器

调度器只调用本地面板的 /api/create，每次创建一个，不使用批量接口。

~~~bash
cp tools/scheduler.env.example tools/scheduler.env
chmod 600 tools/scheduler.env
# 编辑 tools/scheduler.env，填写 HME_USERNAME / HME_PASSWORD
python3 tools/alias_scheduler.py --check
python3 tools/alias_scheduler.py --dry-run
python3 tools/alias_scheduler.py --status
~~~

常驻运行：

~~~bash
nohup python3 tools/alias_scheduler.py >> state/scheduler.log 2>&1 &
~~~

停止：

~~~bash
pkill -f alias_scheduler.py
~~~

默认行为：

- 每 10–15 分钟随机创建 1 个；
- 每天最多 20 个，达到后休眠到第二天 00:05 左右；
- 状态保存在 state/scheduler_state.json，重启不会重复计数；
- 创建失败会记日志并等 5 分钟重试，不会跳过间隔连续请求。

可用参数覆盖：--min-interval 10 --max-interval 15 --daily-limit 20。
如果删除 state/scheduler_state.json，当天的计数会归零。

## Cookie 获取方式

优先用面板自带的「自动授权」：添加账号填 Apple ID，点自动授权，输入密码并完成双重认证，Cookie 会自动保存。

需要手动导入时：

1. 浏览器登录 https://www.icloud.com/ （中国区用 https://www.icloud.com.cn/）；
2. F12 打开开发者工具 → Network，勾选 Preserve log；
3. 打开「隐藏邮件地址」页面；
4. Network 过滤 maildomainws，找到 /v2/hme/list 或 /v1/hme/ 请求；
5. 右键请求 → Copy → Copy as cURL；从里面取出 Cookie 请求头；
6. 回到面板账号页，粘贴 Cookie Header String 或 Cookie-Editor 导出的 JSON。
   也可以直接粘贴 Chrome「Copy as cURL」的整段文本（-b/--cookie 或 Cookie 请求头均可）。

Cookie 等同于账号访问权限，不要发给别人，也不要提交到 Git。

## 安全注意

- iCloud_Distribution/data/ 里的 accounts.json、admin.json 含敏感凭证，权限由面板以 0600 写入；不要打包、截图或提交。
- 面板默认是 HTTP，只适合本机或内网。不要直接把 8081 暴露到公网；需要远程访问时用 SSH 隧道或带 TLS 和认证的反向代理。
- 建议只用自己名下的单个 Apple ID，保持低频，不要切回批量创建接口。

## 常见问题

| 现象 | 处理 |
| --- | --- |
| permission denied ... docker.sock | 当前用户不在 docker 组，用 sudo docker ...，或把用户加入 docker 组后重新登录 |
| 8081 被占用 | 运行容器时改成 -p 127.0.0.1:18081:8081，访问 localhost:18081 |
| IMAP 登录失败 | 确认用的是 App 专用密码，账号填的是 iCloud 邮箱，不是 Apple ID 登录名 |
| 邮件页只有摘要 | 还没配置 App 专用密码，面板退回了 Web API |
| 收不到验证码邮件 | 检查别名转发目标是否为 iCloud 邮箱，以及 Junk 文件夹 |
| 自动授权 2FA 不弹 | 在面板里选择短信通道，或手动导入 Cookie |
