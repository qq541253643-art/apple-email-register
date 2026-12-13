// Package account 实现多账号管理器。
//
// 负责账号 CRUD、Cookie 解析(Header String / JSON)、持久化到 accounts.json,
// 以及创建 HME 客户端和邮件客户端。对应原 Python 项目 account_manager.py。
package account

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"icloud_distribution/internal/hme"
	"icloud_distribution/internal/mail"
)

// Account 描述一个 iCloud 账号。
type Account struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	RealEmail      string            `json:"real_email"`
	ICloudEmail    string            `json:"icloud_email"`
	Cookies        map[string]string `json:"cookies"`
	Host           string            `json:"host"`
	Proxy          string            `json:"proxy,omitempty"` // HTTP/SOCKS5 代理
	AppPassword    string            `json:"app_password,omitempty"`
	IMAPConfigured bool              `json:"imap_configured"`
	Status         string            `json:"status"` // active / error
	AliasTotal     int               `json:"alias_total"`
	AliasActive    int               `json:"alias_active"`
	LastValidated  string            `json:"last_validated"`
	LastError      string            `json:"last_error,omitempty"`
	CreatedAt      string            `json:"created_at"`
}

// gatewayTTL mccgateway URL 缓存有效期。
const gatewayTTL = time.Hour

// gatewayEntry 缓存的 mccgateway 地址。
type gatewayEntry struct {
	url       string
	expiresAt time.Time
}

// imapConn 一个账号的复用 IMAP 连接。
// mu 串行化该连接上的所有操作 (go-imap 客户端非并发安全)。
type imapConn struct {
	mu     sync.Mutex
	client *mail.Client
}

// Manager 管理多个 iCloud 账号,线程安全。
type Manager struct {
	mu           sync.Mutex
	accounts     map[string]*Account
	gatewayCache map[string]gatewayEntry
	imapPool     map[string]*imapConn
	dataDir      string
	dataFile     string
}

// NewManager 创建管理器。dataDir 用于存放 accounts.json。
func NewManager(dataDir string) (*Manager, error) {
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return nil, err
	}
	m := &Manager{
		accounts:     make(map[string]*Account),
		gatewayCache: make(map[string]gatewayEntry),
		imapPool:     make(map[string]*imapConn),
		dataDir:      dataDir,
		dataFile:     filepath.Join(dataDir, "accounts.json"),
	}
	if err := m.load(); err != nil {
		return nil, err
	}
	return m, nil
}

// DataDir 返回数据目录 (batch_jobs.json 等状态文件也放这里)。
func (m *Manager) DataDir() string { return m.dataDir }

// Reload 重新加载 accounts.json 配置文件。
func (m *Manager) Reload() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.load()
}

func (m *Manager) load() error {
	raw, err := os.ReadFile(m.dataFile)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var wrapper struct {
		Accounts map[string]*Account `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &wrapper); err != nil {
		return err
	}
	m.accounts = wrapper.Accounts
	if m.accounts == nil {
		m.accounts = make(map[string]*Account)
	}
	return nil
}

func (m *Manager) save() error {
	wrapper := struct {
		Accounts  map[string]*Account `json:"accounts"`
		UpdatedAt string              `json:"updated_at"`
	}{
		Accounts:  m.accounts,
		UpdatedAt: time.Now().Format(time.RFC3339),
	}
	raw, err := json.MarshalIndent(wrapper, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.dataFile, raw, 0600)
}

// ParseCookieInput 解析 Cookie 输入,支持三种格式:
//   - 浏览器 Copy as cURL 的整段文本
//   - Header String: "name1=value1; name2=value2; ..."
//   - JSON: {"name1":"value1","name2":"value2"}
//
// 空输入返回错误。
func ParseCookieInput(raw string) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("空白输入 — 请粘贴整段 cURL、Cookie Header String 或 JSON")
	}

	// 浏览器 Copy as cURL 的整段文本。只从 -b/--cookie 或 Cookie: 请求头里取值,
	// 绝不把整段命令按分号拆开——URL、accept-language 等参数里也有分号。
	if strings.Contains(strings.ToLower(raw), "curl") {
		cookies := parseCurlCookies(raw)
		if len(cookies) == 0 {
			return nil, fmt.Errorf("cURL 中没有找到 Cookie — 请在 Network 面板右键请求选择 Copy → Copy as cURL,或直接粘贴 Cookie Header String")
		}
		return cookies, nil
	}

	// JSON 格式
	if strings.HasPrefix(raw, "{") {
		var cookies map[string]string
		if err := json.Unmarshal([]byte(raw), &cookies); err == nil && cookies != nil {
			out := make(map[string]string, len(cookies))
			for k, v := range cookies {
				if v != "" {
					out[k] = v
				}
			}
			if len(out) > 0 {
				return out, nil
			}
		}
	}

	// Header String 格式（允许带 "Cookie:" 前缀）
	if strings.HasPrefix(strings.ToLower(raw), "cookie:") {
		raw = raw[len("cookie:"):]
	}
	cookies := parseCookieHeader(raw)
	if len(cookies) == 0 {
		return nil, fmt.Errorf("无法解析 Cookie 输入,请提供 cURL、Header String 或 JSON 格式")
	}
	return cookies, nil
}

// cookieNameRe 只接受 RFC 6265 的 token 字符。cURL 里的 URL、header 片段
// 一旦被误拆成 "键" 会带空格、引号或反斜杠,这里直接丢弃。
var cookieNameRe = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")

// parseCurlCookies 从 Copy as cURL 文本中提取所有 Cookie 来源。
// Chrome 用 -b/--cookie 传 Cookie jar,也兼容 -H 'cookie: ...' 和 Windows 的转义写法。
func parseCurlCookies(raw string) map[string]string {
	cookies := make(map[string]string)
	for _, header := range curlCookieHeaders(raw) {
		for name, value := range parseCookieHeader(header) {
			cookies[name] = value
		}
	}
	return cookies
}

// curlCookieHeaders 扫描 cURL 命令,返回 Cookie 参数的原始值。
func curlCookieHeaders(raw string) []string {
	lower := strings.ToLower(raw)
	var headers []string
	for i := 0; i < len(lower); i++ {
		if lower[i] == '-' {
			switch {
			case strings.HasPrefix(lower[i:], "--cookie"):
				after := lower[i+len("--cookie"):]
				if after != "" && !isShellSpace(after[0]) && after[0] != '=' {
					continue // --cookie-jar 等其它参数
				}
				if v, ok := shellArg(raw[i+len("--cookie"):]); ok {
					headers = append(headers, v)
				}
				i += len("--cookie") - 1
			case strings.HasPrefix(lower[i:], "-b") && (i == 0 || isShellSpace(lower[i-1])):
				after := lower[i+2:]
				if after == "" || isShellSpace(after[0]) || after[0] == '=' {
					if v, ok := shellArg(raw[i+2:]); ok {
						headers = append(headers, v)
					}
					i++
				}
			}
			continue
		}
		if strings.HasPrefix(lower[i:], "cookie:") {
			// 只认前面是引号或空白的 Cookie: 头,避免误命中 URL 参数。
			if i > 0 && !isShellSpace(lower[i-1]) && lower[i-1] != '\'' && lower[i-1] != '"' {
				continue
			}
			if v, ok := cookieHeaderValue(raw, i); ok {
				headers = append(headers, v)
			}
			i += len("cookie:") - 1
		}
	}
	return headers
}

// cookieHeaderValue 读取 Cookie: 后面的请求头值。Cookie 头本身包含空格
// (多个 cookie 用 "; " 分隔),不能按空白截断;有外层引号时读到对应引号,
// 没有外层引号时读到行尾。
func cookieHeaderValue(raw string, cookieStart int) (string, bool) {
	start := cookieStart + len("cookie:")
	if start >= len(raw) {
		return "", false
	}
	if cookieStart > 0 && (raw[cookieStart-1] == '\'' || raw[cookieStart-1] == '"') {
		return readQuoted(raw[start:], raw[cookieStart-1])
	}
	end := start
	for end < len(raw) && raw[end] != '\n' && raw[end] != '\r' {
		end++
	}
	value := strings.TrimSpace(raw[start:end])
	value = strings.TrimSuffix(value, "\\")
	return strings.TrimSpace(value), value != ""
}

// shellArg 读取一个 shell 参数:支持 '...'、"..."(处理 \" 与 ^" 转义)、
// 以及不带引号的值(遇到空白或行尾的续行反斜杠结束)。
func shellArg(s string) (string, bool) {
	s = strings.TrimLeft(s, " \t")
	s = strings.TrimPrefix(s, "=")
	s = strings.TrimLeft(s, " \t")
	if s == "" {
		return "", false
	}
	switch s[0] {
	case '\'':
		for i := 1; i < len(s); i++ {
			if s[i] == '\'' {
				return s[1:i], true
			}
		}
		return s[1:], true
	case '"':
		return readQuoted(s[1:], '"')
	default:
		for i := 0; i < len(s); i++ {
			c := s[i]
			if isShellSpace(c) || (c == '\\' && i+1 < len(s) && (s[i+1] == '\n' || s[i+1] == '\r')) {
				return s[:i], i > 0
			}
		}
		return s, true
	}
}

// readQuoted 读到未转义的结束引号,并把 \"、\\ 和续行反斜杠还原。
func readQuoted(s string, quote byte) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			n := s[i+1]
			switch n {
			case quote, '\\':
				b.WriteByte(n)
				i++
				continue
			case '\n':
				i++
				continue
			case '\r':
				i++
				if i+1 < len(s) && s[i+1] == '\n' {
					i++
				}
				continue
			}
		}
		if c == '^' && i+1 < len(s) && (s[i+1] == quote || s[i+1] == '^') {
			b.WriteByte(s[i+1])
			i++
			continue
		}
		if c == quote {
			return b.String(), true
		}
		b.WriteByte(c)
	}
	return b.String(), true
}

func isShellSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

func parseCookieHeader(raw string) map[string]string {
	cookies := make(map[string]string)
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		idx := strings.Index(part, "=")
		if idx <= 0 {
			continue
		}
		name := strings.TrimSpace(part[:idx])
		value := strings.TrimSpace(part[idx+1:])
		if !cookieNameRe.MatchString(name) {
			continue
		}
		// net/http 会丢弃含反斜杠或换行的 Cookie 值,提前过滤避免发出残缺请求。
		if strings.ContainsAny(value, "\\\r\n") {
			continue
		}
		cookies[name] = value
	}
	return cookies
}

// AddAccount 添加一个账号。cookieInput 可为空,后续可通过 /login 获取。
//
// cookieInput 支持 Header String 或 JSON。校验失败仍会保存账号(status=error),
// 方便用户后续修正 Cookie 后重新校验。
func (m *Manager) AddAccount(name, cookieInput, host, proxy string) (*Account, error) {
	var cookies map[string]string
	if cookieInput != "" {
		var err error
		cookies, err = ParseCookieInput(cookieInput)
		if err != nil {
			return nil, err
		}
	} else {
		cookies = make(map[string]string)
	}
	if host == "" {
		host = "icloud.com"
	}

	acc := &Account{
		ID:        "acc_" + uuid.New().String()[:8],
		Name:      name,
		Cookies:   cookies,
		Host:      host,
		Proxy:     proxy,
		Status:    "pending", // 无 Cookie 时为 pending
		CreatedAt: time.Now().Format(time.RFC3339),
	}

	// 有 Cookie 才校验会话
	if len(cookies) > 0 {
		client, err := hme.NewClient(cookies, host, proxy, false)
		if err != nil {
			return nil, err
		}
		if err := client.ValidateSession(); err != nil {
			acc.Status = "error"
			acc.LastError = truncate(err.Error(), 300)
		} else {
			acc.Status = "active"
			if info := client.AccountInfo(); info != nil {
				acc.RealEmail = firstNonEmpty(info.AppleID, info.PrimaryEmail)
				acc.ICloudEmail = deriveICloudEmail(info)
			}
			if aliases, err := client.ListAliases(); err == nil {
				acc.AliasTotal = len(aliases)
				for _, a := range aliases {
					if a.Active {
						acc.AliasActive++
					}
				}
			}
			acc.LastValidated = time.Now().Format(time.RFC3339)
		}
	}

	m.mu.Lock()
	m.accounts[acc.ID] = acc
	saveErr := m.save()
	m.mu.Unlock()
	if saveErr != nil {
		return nil, saveErr
	}
	return acc, nil
}

// RemoveAccount 删除账号。
func (m *Manager) RemoveAccount(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.accounts[id]; !ok {
		return false
	}
	delete(m.accounts, id)
	_ = m.save()
	return true
}

// GetAccount 返回账号副本。
func (m *Manager) GetAccount(id string) (*Account, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	acc, ok := m.accounts[id]
	if !ok {
		return nil, false
	}
	cp := *acc
	return &cp, true
}

// ListAccounts 返回所有账号(脱敏,不含 Cookies),按活跃状态排序。
func (m *Manager) ListAccounts() []*Account {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Account, 0, len(m.accounts))
	for _, acc := range m.accounts {
		cp := *acc
		cp.Cookies = nil
		cp.AppPassword = "" // 不下发密码,只下发是否已配置
		cp.IMAPConfigured = acc.AppPassword != ""
		out = append(out, &cp)
	}
	return out
}

// HMEClient 为指定账号创建一个新的 HME 客户端。
// 必须有有效的 Cookie 才能使用 HME 功能。
func (m *Manager) HMEClient(id string, verbose bool) (*hme.Client, error) {
	m.mu.Lock()
	acc, ok := m.accounts[id]
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("账号不存在: %s", id)
	}
	if len(acc.Cookies) == 0 {
		return nil, fmt.Errorf("账号未配置 Cookie，无法使用 HME 功能")
	}
	return hme.NewClient(acc.Cookies, acc.Host, acc.Proxy, verbose)
}

// NewLoginClient 为指定账号创建一个无 Cookie 的 HME 客户端用于密码登录。
// 返回客户端和登录邮箱 (优先 ICloudEmail,回退 RealEmail)。
// 登录成功后应调用 UpdateCookies 持久化 Cookie 并刷新账号状态。
func (m *Manager) NewLoginClient(id string) (*hme.Client, string, error) {
	m.mu.Lock()
	acc, ok := m.accounts[id]
	m.mu.Unlock()
	if !ok {
		return nil, "", fmt.Errorf("账号不存在: %s", id)
	}

	email := acc.ICloudEmail
	if email == "" {
		email = acc.RealEmail
	}
	if email == "" {
		return nil, "", fmt.Errorf("账号未设置邮箱地址,请先通过 Cookie 添加账号或设置 iCloud 邮箱")
	}

	client, err := hme.NewClient(nil, acc.Host, acc.Proxy, false)
	if err != nil {
		return nil, "", err
	}
	return client, email, nil
}

// SetLoginEmail 设置账号的登录邮箱 (Apple ID),用于两段式密码登录。
// 用户显式指定的邮箱优先,始终覆盖已有值。自动去除首尾空白并转小写
// (SRP 用户名哈希对输入格式敏感)。
func (m *Manager) SetLoginEmail(id, email string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	acc, ok := m.accounts[id]
	if !ok {
		return fmt.Errorf("账号不存在: %s", id)
	}
	acc.RealEmail = strings.ToLower(strings.TrimSpace(email))
	return m.save()
}

// MailClient 为指定账号创建 IMAP 邮件客户端。
// 需要事先设置 iCloud 邮箱和 App 专用密码。
func (m *Manager) MailClient(id string) (*mail.Client, error) {
	m.mu.Lock()
	acc, ok := m.accounts[id]
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("账号不存在: %s", id)
	}
	imapEmail := acc.ICloudEmail
	if imapEmail == "" {
		imapEmail = acc.RealEmail
	}
	if !isICloudDomain(imapEmail) {
		return nil, fmt.Errorf("账号未设置 iCloud 邮箱 (当前: %s)", imapEmail)
	}
	if acc.AppPassword == "" {
		return nil, fmt.Errorf("账号未设置 App 专用密码")
	}
	return mail.NewClient(imapEmail, acc.AppPassword), nil
}

// AcquireIMAP 获取账号的复用 IMAP 连接。
//
// 每次请求新建连接要付出 TCP+TLS+登录数秒的开销,池化后只有首次付费。
// 返回的 mutex 已锁定——调用方持有期间独占连接,用完必须 Unlock。
// 连接失效时自动重建。
func (m *Manager) AcquireIMAP(id string) (*mail.Client, *sync.Mutex, error) {
	m.mu.Lock()
	acc, ok := m.accounts[id]
	if !ok {
		m.mu.Unlock()
		return nil, nil, fmt.Errorf("账号不存在: %s", id)
	}
	imapEmail := acc.ICloudEmail
	if imapEmail == "" {
		imapEmail = acc.RealEmail
	}
	appPassword := acc.AppPassword
	conn, ok := m.imapPool[id]
	if !ok {
		conn = &imapConn{}
		m.imapPool[id] = conn
	}
	m.mu.Unlock()

	if !isICloudDomain(imapEmail) {
		return nil, nil, fmt.Errorf("账号未设置 iCloud 邮箱 (当前: %s)", imapEmail)
	}
	if appPassword == "" {
		return nil, nil, fmt.Errorf("账号未设置 App 专用密码")
	}

	conn.mu.Lock()
	// 健康检查: 连接不存在或 NOOP 失败则重建
	if conn.client != nil {
		if err := conn.client.Noop(); err == nil {
			return conn.client, &conn.mu, nil
		}
		conn.client.Disconnect()
		conn.client = nil
	}

	client := mail.NewClient(imapEmail, appPassword)
	if err := client.Connect(); err != nil {
		conn.mu.Unlock()
		return nil, nil, err
	}
	conn.client = client
	return client, &conn.mu, nil
}

// DropIMAP 移除并关闭账号的池化连接 (改密码/换 Cookie 后调用)。
func (m *Manager) DropIMAP(id string) {
	m.mu.Lock()
	conn, ok := m.imapPool[id]
	if ok {
		delete(m.imapPool, id)
	}
	m.mu.Unlock()
	if ok {
		conn.mu.Lock()
		if conn.client != nil {
			conn.client.Disconnect()
		}
		conn.mu.Unlock()
	}
}

// WebMailClient 为指定账号创建 Web 邮件客户端。
// 使用 Cookie 认证，无需 App Password。
// mccgateway URL 按账号缓存 1 小时,避免每次读邮件都重新 validate (秒级)。
func (m *Manager) WebMailClient(id string) (*mail.WebClient, error) {
	m.mu.Lock()
	acc, ok := m.accounts[id]
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("账号不存在: %s", id)
	}
	if len(acc.Cookies) == 0 {
		return nil, fmt.Errorf("账号未配置 Cookie，无法读取邮件")
	}
	// 从 cookies 中获取 dsid
	dsid := parseDSID(acc.Cookies["X-APPLE-WEBAUTH-USER"])

	wc := mail.NewWebClient(acc.Cookies, dsid, acc.Host)

	// 注入缓存的网关地址 (首次解析后由 CacheGateway 回填)
	m.mu.Lock()
	if gw, ok := m.gatewayCache[id]; ok && time.Now().Before(gw.expiresAt) {
		wc.SetGatewayURL(gw.url)
	}
	m.mu.Unlock()
	return wc, nil
}

// parseDSID 从 X-APPLE-WEBAUTH-USER 的 "v=1:s=1:d=12345678901" 中取 dsid。
// 浏览器 Cookie 值带双引号,mccgateway 会把引号当作查询参数的一部分返回 400。
func parseDSID(userCookie string) string {
	value := strings.TrimSpace(strings.Trim(userCookie, "\""))
	idx := strings.LastIndex(value, ":d=")
	if idx < 0 {
		return ""
	}
	dsid := value[idx+len(":d="):]
	for i, r := range dsid {
		if r < '0' || r > '9' {
			return dsid[:i]
		}
	}
	return dsid
}

// CacheGateway 缓存账号已解析的 mccgateway URL (由 server 在读邮件成功后调用)。
func (m *Manager) CacheGateway(id, url string) {
	if url == "" {
		return
	}
	m.mu.Lock()
	m.gatewayCache[id] = gatewayEntry{url: url, expiresAt: time.Now().Add(gatewayTTL)}
	m.mu.Unlock()
}

// SetAppPassword 设置 iCloud 邮箱和 App 专用密码,并测试 IMAP 连接。
func (m *Manager) SetAppPassword(id, icloudEmail, appPassword string) error {
	m.mu.Lock()
	acc, ok := m.accounts[id]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("账号不存在: %s", id)
	}
	if icloudEmail == "" {
		return fmt.Errorf("iCloud 邮箱不能为空")
	}
	icloudEmail = strings.ToLower(strings.TrimSpace(icloudEmail))
	if appPassword == "" {
		return fmt.Errorf("App 专用密码不能为空")
	}

	// 测试连接
	mc := mail.NewClient(icloudEmail, appPassword)
	if err := mc.Connect(); err != nil {
		return err
	}
	count, err := mc.InboxCount()
	mc.Disconnect()
	if err != nil {
		return err
	}

	m.mu.Lock()
	acc.ICloudEmail = icloudEmail
	acc.AppPassword = appPassword
	err = m.save()
	m.mu.Unlock()
	m.DropIMAP(id) // 密码变了,丢弃旧连接
	if err != nil {
		return err
	}
	_ = count
	return nil
}

// SaveCookies 保存指定账号的最新 Cookie（HMEClient 操作后刷新的 token）。
// 用于客户端 validate/操作过程中从 Set-Cookie 获取了新 token 后持久化。
func (m *Manager) SaveCookies(id string, cookies map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	acc, ok := m.accounts[id]
	if !ok {
		return fmt.Errorf("账号不存在: %s", id)
	}
	acc.Cookies = cookies
	return m.save()
}

// SetAliasStats 写回账号的别名统计,供首页列表展示。
func (m *Manager) SetAliasStats(id string, total, active int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	acc, ok := m.accounts[id]
	if !ok {
		return fmt.Errorf("账号不存在: %s", id)
	}
	acc.AliasTotal = total
	acc.AliasActive = active
	return m.save()
}

// UpdateCookies 更新指定账号的 Cookie,并自动校验会话有效性。
func (m *Manager) UpdateCookies(id string, cookies map[string]string) error {
	if len(cookies) == 0 {
		return fmt.Errorf("cookies 不能为空")
	}
	m.mu.Lock()
	acc, ok := m.accounts[id]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("账号不存在: %s", id)
	}

	// 自动校验 Cookie 是否有效
	acc.Cookies = cookies
	if acc.Host == "" {
		acc.Host = "icloud.com"
	}
	client, err := hme.NewClient(cookies, acc.Host, acc.Proxy, false)
	if err != nil {
		m.mu.Lock()
		acc.Status = "error"
		acc.LastError = "创建客户端失败: " + err.Error()
		m.accounts[id] = acc
		_ = m.save()
		m.mu.Unlock()
		return err
	}
	if err := client.ValidateSession(); err != nil {
		acc.Status = "error"
		acc.LastError = "Cookie 校验失败: " + err.Error()
	} else {
		acc.Status = "active"
		acc.LastValidated = time.Now().Format(time.RFC3339)
		acc.LastError = ""
		if info := client.AccountInfo(); info != nil {
			acc.RealEmail = firstNonEmpty(info.AppleID, info.PrimaryEmail)
			if acc.ICloudEmail == "" {
				acc.ICloudEmail = deriveICloudEmail(info)
			}
		}
	}

	m.mu.Lock()
	m.accounts[id] = acc
	saveErr := m.save()
	m.mu.Unlock()
	return saveErr
}

// ---- 辅助函数 ----

// deriveICloudEmail 从账号身份推导 iCloud 邮箱地址(用于 IMAP 登录)。
//
// 规则:
//  1. primaryEmail 是 @icloud.com/@me.com/@mac.com → 直接用
//  2. appleId 是上述域名 → 直接用
//  3. appleId 是第三方邮箱(如 @qq.com) → 取 local part 拼 @icloud.com
func deriveICloudEmail(info *hme.AccountInfo) string {
	primary := strings.TrimSpace(info.PrimaryEmail)
	appleID := strings.TrimSpace(info.AppleID)

	if isICloudDomain(primary) {
		return primary
	}
	if isICloudDomain(appleID) {
		return appleID
	}
	if strings.Contains(appleID, "@") {
		local := strings.SplitN(appleID, "@", 2)[0]
		return local + "@icloud.com"
	}
	return firstNonEmpty(primary, appleID)
}

func isICloudDomain(email string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	return e != "" && (strings.HasSuffix(e, "@icloud.com") ||
		strings.HasSuffix(e, "@me.com") ||
		strings.HasSuffix(e, "@mac.com"))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
