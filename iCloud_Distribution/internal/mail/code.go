package mail

import (
	"regexp"
)

// 验证码提取规则。优先匹配带关键词的上下文,再回退到独立 6-8 位数字。
// 这些规则只用于展示辅助,识别结果仍以邮件原文为准。
var (
	cnCodeRe = regexp.MustCompile(`(?:验证码|校验码|确认码|动态码|安全码|一次性密码|验证代码)[^0-9]{0,24}([0-9]{4,8})`)
	enCodeRe = regexp.MustCompile(`(?i)(?:verification\s*code|security\s*code|one[-\s]?time\s*(?:code|password)|passcode|otp|code)[^0-9]{0,24}([0-9]{4,8})`)
	standaloneRe = regexp.MustCompile(`(?:^|[^0-9])([0-9]{6,8})(?:[^0-9]|$)`)
)

// ExtractVerificationCode 从主题和正文中提取验证码。
func ExtractVerificationCode(subject, body string) string {
	sub := stripHTML(subject)
	txt := stripHTML(body)

	for _, s := range []string{sub, txt} {
		if m := cnCodeRe.FindStringSubmatch(s); len(m) > 1 {
			return m[1]
		}
		if m := enCodeRe.FindStringSubmatch(s); len(m) > 1 {
			return m[1]
		}
	}
	for _, s := range []string{sub, txt} {
		if m := standaloneRe.FindStringSubmatch(s); len(m) > 1 {
			return m[1]
		}
	}
	return ""
}
