package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/proxy"
)

type notifyConfig struct {
	Enabled       bool   `json:"enabled"`
	BotToken      string `json:"bot_token"`
	ChatID        string `json:"chat_id"`
	FeishuWebhook string `json:"feishu_webhook,omitempty"`
	Proxy         string `json:"proxy,omitempty"`
	ProgressEvery int    `json:"progress_every"`
	NotifyErrors  bool   `json:"notify_errors"`
}

type notifier struct {
	mu   sync.Mutex
	path string
	cfg  notifyConfig
}

func newNotifier(dataDir string) *notifier {
	n := &notifier{
		path: filepath.Join(dataDir, "notify.json"),
		cfg:  notifyConfig{ProgressEvery: 10, NotifyErrors: true},
	}
	raw, err := os.ReadFile(n.path)
	if err == nil {
		var cfg notifyConfig
		if json.Unmarshal(raw, &cfg) == nil {
			n.cfg = cfg
		}
	}
	if n.cfg.ProgressEvery <= 0 {
		n.cfg.ProgressEvery = 10
	}
	return n
}

func (n *notifier) snapshot() notifyConfig {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg
}

func (n *notifier) update(cfg notifyConfig, clearToken, clearFeishu bool) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if clearToken {
		n.cfg.BotToken = ""
	} else if cfg.BotToken != "" {
		n.cfg.BotToken = strings.TrimSpace(cfg.BotToken)
	}
	if clearFeishu {
		n.cfg.FeishuWebhook = ""
	} else if strings.TrimSpace(cfg.FeishuWebhook) != "" {
		n.cfg.FeishuWebhook = strings.TrimSpace(cfg.FeishuWebhook)
	}
	n.cfg.Enabled = cfg.Enabled
	n.cfg.ChatID = strings.TrimSpace(cfg.ChatID)
	n.cfg.Proxy = strings.TrimSpace(cfg.Proxy)
	n.cfg.NotifyErrors = cfg.NotifyErrors
	if cfg.ProgressEvery > 0 {
		n.cfg.ProgressEvery = cfg.ProgressEvery
	}
	if n.cfg.ProgressEvery <= 0 {
		n.cfg.ProgressEvery = 10
	}
	if n.cfg.ProgressEvery > 100 {
		n.cfg.ProgressEvery = 100
	}
	raw, err := json.MarshalIndent(n.cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(n.path, raw, 0600)
}

func (n *notifier) send(text string) error {
	cfg := n.snapshot()
	if !cfg.Enabled {
		return fmt.Errorf("通知未启用")
	}
	telegramOK := cfg.BotToken != "" && cfg.ChatID != ""
	feishuOK := strings.TrimSpace(cfg.FeishuWebhook) != ""
	if !telegramOK && !feishuOK {
		return fmt.Errorf("请先配置 Telegram Bot Token/Chat ID 或飞书机器人 Webhook")
	}
	bodyText := text
	if len(bodyText) > 3800 {
		bodyText = bodyText[:3800] + "…"
	}
	var errs []error
	sent := 0
	if telegramOK {
		client, err := notifyHTTPClient(cfg.Proxy)
		if err != nil {
			errs = append(errs, err)
			log.Printf("通知发送失败: %v", err)
		} else {
			apiURL := "https://api.telegram.org/bot" + cfg.BotToken + "/sendMessage"
			form := url.Values{}
			form.Set("chat_id", cfg.ChatID)
			form.Set("text", bodyText)
			form.Set("disable_web_page_preview", "true")
			resp, err := client.PostForm(apiURL, form)
			if err != nil {
				err = fmt.Errorf("Telegram 请求失败: %w", err)
				errs = append(errs, err)
				log.Printf("通知发送失败: %v", err)
			} else {
				_, _ = io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					err = fmt.Errorf("Telegram HTTP %d", resp.StatusCode)
					errs = append(errs, err)
					log.Printf("通知发送失败: %v", err)
				} else {
					sent++
				}
			}
		}
	}
	if feishuOK {
		if err := sendFeishuText(cfg.FeishuWebhook, bodyText); err != nil {
			errs = append(errs, err)
			log.Printf("飞书通知失败: %v", err)
		} else {
			sent++
		}
	}
	if sent > 0 {
		return nil
	}
	return errors.Join(errs...)
}

func sendFeishuText(webhook, text string) error {
	payload := map[string]any{
		"msg_type": "text",
		"content":  map[string]string{"text": text},
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, webhook, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("飞书 Webhook 无效")
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("飞书请求失败: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("飞书 HTTP %d", resp.StatusCode)
	}
	var result struct {
		Code          *int   `json:"code"`
		StatusCode    *int   `json:"StatusCode"`
		Msg           string `json:"msg"`
		StatusMessage string `json:"StatusMessage"`
	}
	if err := json.Unmarshal(respBody, &result); err == nil {
		if result.Code != nil && *result.Code != 0 {
			return fmt.Errorf("飞书返回错误: %s", result.Msg)
		}
		if result.StatusCode != nil && *result.StatusCode != 0 {
			return fmt.Errorf("飞书返回错误: %s", result.StatusMessage)
		}
	}
	return nil
}

func notifyHTTPClient(proxyURL string) (*http.Client, error) {
	tr := &http.Transport{}
	if proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("代理地址无效")
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https":
			tr.Proxy = http.ProxyURL(u)
		case "socks5", "socks5h":
			var auth *proxy.Auth
			if u.User != nil {
				pw, _ := u.User.Password()
				auth = &proxy.Auth{User: u.User.Username(), Password: pw}
			}
			d, err := proxy.SOCKS5("tcp", u.Host, auth, proxy.Direct)
			if err != nil {
				return nil, fmt.Errorf("SOCKS5 代理失败: %w", err)
			}
			tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				return d.Dial(network, addr)
			}
		default:
			return nil, fmt.Errorf("代理只支持 http:// 或 socks5://")
		}
	}
	return &http.Client{Transport: tr, Timeout: 15 * time.Second}, nil
}

func (s *Server) accountLabel(id string) string {
	acc, ok := s.mgr.GetAccount(id)
	if !ok {
		return id
	}
	if acc.RealEmail != "" {
		return acc.RealEmail
	}
	if acc.ICloudEmail != "" {
		return acc.ICloudEmail
	}
	if acc.Name != "" {
		return acc.Name
	}
	return id
}

func (s *Server) sendNotify(text string, requireErrors bool) {
	if s.notify == nil {
		return
	}
	cfg := s.notify.snapshot()
	if !cfg.Enabled || (requireErrors && !cfg.NotifyErrors) {
		return
	}
	go func() {
		if err := s.notify.send(text); err != nil {
			log.Printf("通知发送失败: %v", err)
		}
	}()
}

func (s *Server) notifyProgress(job *batchJob) {
	if s.notify == nil {
		return
	}
	cfg := s.notify.snapshot()
	if !cfg.Enabled || cfg.ProgressEvery <= 0 {
		return
	}
	v := job.view()
	if v.Succeeded == 0 || v.Succeeded%cfg.ProgressEvery != 0 {
		return
	}
	remaining := v.TargetTotal - v.AccountTotal
	if remaining < 0 {
		remaining = 0
	}
	text := fmt.Sprintf("✅ iCloud 别名进度\n账号: %s\n总数: %d / %d\n今日: %d / %d\n24小时有效尝试: %d / %d\n剩余: %d",
		s.accountLabel(job.accountID), v.AccountTotal, v.TargetTotal, v.Today, v.DailyMax, v.Rolling24h, v.RollingMax, remaining)
	s.sendNotify(text, false)
}

func (s *Server) notifyError(job *batchJob, text string) {
	s.sendNotify("⚠️ iCloud 任务提醒\n账号: "+s.accountLabel(job.accountID)+"\n"+text, true)
}

func (s *Server) getNotifySettings(c *gin.Context) {
	cfg := s.notify.snapshot()
	masked := ""
	tokenSet := cfg.BotToken != ""
	if tokenSet {
		if len(cfg.BotToken) > 8 {
			masked = cfg.BotToken[:4] + "…" + cfg.BotToken[len(cfg.BotToken)-4:]
		} else {
			masked = "已配置"
		}
	}
	webhookSet := strings.TrimSpace(cfg.FeishuWebhook) != ""
	webhookMasked := ""
	if webhookSet {
		webhookMasked = "已配置"
	}
	ok(c, gin.H{
		"enabled":                cfg.Enabled,
		"bot_token_set":          tokenSet,
		"bot_token_masked":       masked,
		"chat_id":                cfg.ChatID,
		"feishu_webhook_set":     webhookSet,
		"feishu_webhook_masked":  webhookMasked,
		"proxy":                  cfg.Proxy,
		"progress_every":         cfg.ProgressEvery,
		"notify_errors":          cfg.NotifyErrors,
	})
}

type notifyUpdateReq struct {
	Enabled            bool   `json:"enabled"`
	BotToken           string `json:"bot_token"`
	ChatID             string `json:"chat_id"`
	FeishuWebhook      string `json:"feishu_webhook"`
	Proxy              string `json:"proxy"`
	ProgressEvery      int    `json:"progress_every"`
	NotifyErrors       bool   `json:"notify_errors"`
	ClearToken         bool   `json:"clear_token"`
	ClearFeishuWebhook bool   `json:"clear_feishu_webhook"`
}

func (s *Server) updateNotifySettings(c *gin.Context) {
	var req notifyUpdateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "参数错误: "+err.Error())
		return
	}
	cfg := notifyConfig{
		Enabled:       req.Enabled,
		BotToken:      req.BotToken,
		ChatID:        req.ChatID,
		FeishuWebhook: req.FeishuWebhook,
		Proxy:         req.Proxy,
		ProgressEvery: req.ProgressEvery,
		NotifyErrors:  req.NotifyErrors,
	}
	if err := s.notify.update(cfg, req.ClearToken, req.ClearFeishuWebhook); err != nil {
		fail(c, http.StatusInternalServerError, "保存通知配置失败: "+err.Error())
		return
	}
	ok(c, gin.H{"saved": true})
}

func (s *Server) testNotify(c *gin.Context) {
	if err := s.notify.send("iCloud Distribution 测试消息：通知配置正常。"); err != nil {
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	ok(c, gin.H{"sent": true})
}
