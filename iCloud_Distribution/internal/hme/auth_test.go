package hme

import (
	"encoding/hex"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

func TestAuthBaseByHost(t *testing.T) {
	tests := []struct {
		host       string
		wantBase   string
		wantOrigin string
	}{
		{"icloud.com.cn", "https://idmsa.apple.com.cn/appleauth/auth", "https://idmsa.apple.com.cn"},
		{"icloud.com", "https://idmsa.apple.com/appleauth/auth", "https://idmsa.apple.com"},
	}
	for _, tt := range tests {
		c, err := NewClient(nil, tt.host, "", false)
		if err != nil {
			t.Fatalf("NewClient(%s): %v", tt.host, err)
		}
		if got := c.authBase(); got != tt.wantBase {
			t.Errorf("authBase(%s) = %q, want %q", tt.host, got, tt.wantBase)
		}
		if got := c.authOrigin(); got != tt.wantOrigin {
			t.Errorf("authOrigin(%s) = %q, want %q", tt.host, got, tt.wantOrigin)
		}
	}
}

func TestDeriveSRPPasswordProtocols(t *testing.T) {
	salt := []byte("0123456789abcdef")
	tests := []struct {
		protocol string
		wantHex  string
	}{
		{"s2k", "bb4620783d5c4424b807c8e1a84276144c9209443b9af083049d1b3771fd1ddc"},
		{"s2k_fo", "bb19ca0eb4b5fad38cd69980ed9e179b21a459c46d104b4218099e23418ea52f"},
	}
	for _, tt := range tests {
		got, err := deriveSRPPassword("test-password", salt, 2, tt.protocol)
		if err != nil {
			t.Fatalf("deriveSRPPassword(%s): %v", tt.protocol, err)
		}
		if gotHex := hex.EncodeToString(got); gotHex != tt.wantHex {
			t.Errorf("deriveSRPPassword(%s) = %s, want %s", tt.protocol, gotHex, tt.wantHex)
		}
	}
	if _, err := deriveSRPPassword("test-password", salt, 2, "unknown"); err == nil {
		t.Error("unknown protocol should return an error")
	}
}

func TestUpdateAuthHeadersRegionalAndFrameTag(t *testing.T) {
	tests := []struct {
		host       string
		wantOrigin string
		wantRedir  string
	}{
		{"icloud.com.cn", "https://idmsa.apple.com.cn", "https://www.icloud.com.cn"},
		{"icloud.com", "https://idmsa.apple.com", "https://www.icloud.com"},
	}
	for _, tt := range tests {
		c, err := NewClient(nil, tt.host, "", false)
		if err != nil {
			t.Fatalf("NewClient(%s): %v", tt.host, err)
		}
		state := &authState{frameId: "frame-1", clientId: OAuthClientID}
		h := c.updateAuthHeaders(make(http.Header), state)
		if got := h.Get("Origin"); got != tt.wantOrigin {
			t.Errorf("%s Origin = %q, want %q", tt.host, got, tt.wantOrigin)
		}
		if got := h.Get("Referer"); got != tt.wantOrigin+"/" {
			t.Errorf("%s Referer = %q, want %q", tt.host, got, tt.wantOrigin+"/")
		}
		if got := h.Get("X-Apple-OAuth-Redirect-URI"); got != tt.wantRedir {
			t.Errorf("%s redirect = %q, want %q", tt.host, got, tt.wantRedir)
		}
		if got := h.Get("X-Apple-Frame-Id"); got != "auth-frame-1" {
			t.Errorf("%s X-Apple-Frame-Id = %q", tt.host, got)
		}
		if got := h.Get("X-Apple-OAuth-State"); got != "auth-frame-1" {
			t.Errorf("%s X-Apple-OAuth-State = %q", tt.host, got)
		}
	}
}

func TestFormatAuthCompleteError20283(t *testing.T) {
	body := []byte("{\"serviceErrors\":[{\"code\":\"-20283\",\"message\":\"请检查输入的账户信息并重试。\"}]}")
	err := formatAuthCompleteError(401, body)
	if err == nil {
		t.Fatal("expected an error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "-20283") || !strings.Contains(msg, "App 专用密码") {
		t.Fatalf("unexpected error message: %s", msg)
	}
}
