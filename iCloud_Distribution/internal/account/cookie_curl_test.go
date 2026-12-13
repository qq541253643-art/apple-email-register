package account

import (
	"strings"
	"testing"
)

func TestParseCookieInputCurl(t *testing.T) {
	raw := `curl 'https://p217-maildomainws.icloud.com.cn/v2/hme/list?clientId=abc' \
  -H 'Cookie: X-APPLE-WEBAUTH-USER="v=1:s=abc"; X-APPLE-DS-WEB-SESSION-TOKEN="tok"; X-APPLE-WEBAUTH-TOKEN="t2"'`
	got, err := ParseCookieInput(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got["X-APPLE-WEBAUTH-USER"] != `"v=1:s=abc"` {
		t.Fatalf("user cookie = %q", got["X-APPLE-WEBAUTH-USER"])
	}
	if got["X-APPLE-DS-WEB-SESSION-TOKEN"] != `"tok"` {
		t.Fatalf("session cookie = %q", got["X-APPLE-DS-WEB-SESSION-TOKEN"])
	}
	if len(got) != 3 {
		t.Fatalf("cookie count = %d, want 3", len(got))
	}
}

func TestParseCookieInputChromeCookieFlag(t *testing.T) {
	// Chrome 的 Copy as cURL 也会把 Cookie jar 放在 -b 参数里；
	// URL 和 accept-language 中的分号不能污染 Cookie 键。
	raw := `curl --url 'https://p208-maildomainws.icloud.com.cn/v2/hme/list?clientId=abc' \
  --compressed \
  -H 'accept: */*' \
  -H 'accept-language: zh-CN,zh;q=0.8' \
  -b 'X-APPLE-WEBAUTH-USER="v=1:s=1:d=1"; X-APPLE-WEBAUTH-TOKEN="v=2:t=abc"; X-APPLE-DS-WEB-SESSION-TOKEN="tok"' \
  -H 'content-type: text/plain'`
	got, err := ParseCookieInput(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("cookie count = %d (%v), want 3", len(got), cookieKeys(got))
	}
	if got["X-APPLE-WEBAUTH-TOKEN"] != `"v=2:t=abc"` {
		t.Fatalf("token = %q", got["X-APPLE-WEBAUTH-TOKEN"])
	}
	for name := range got {
		if strings.ContainsAny(name, " \"'\\") {
			t.Fatalf("junk cookie name %q", name)
		}
	}
}

func TestParseCookieInputWindowsEscapedHeader(t *testing.T) {
	// Windows PowerShell 风格：双引号包裹参数，内部引号写成 \".
	raw := `curl --url "https://p208-maildomainws.icloud.com.cn/v2/hme/list?clientId=abc" -H "cookie: X-APPLE-WEBAUTH-USER=\"v=1:s=1:d=1\"; other=\"plain\""`
	got, err := ParseCookieInput(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got["X-APPLE-WEBAUTH-USER"] != `"v=1:s=1:d=1"` {
		t.Fatalf("user = %q", got["X-APPLE-WEBAUTH-USER"])
	}
	if got["other"] != `"plain"` {
		t.Fatalf("other = %q", got["other"])
	}
}

func TestParseCookieInputCurlWithoutCookie(t *testing.T) {
	raw := `curl 'https://example.com/api' -H 'accept: */*'`
	if _, err := ParseCookieInput(raw); err == nil {
		t.Fatal("expected error for cURL without cookie")
	}
}

func cookieKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
