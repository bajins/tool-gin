// verify.go 实现 webhook 事件类型与签名的校验逻辑。
// 兼容 Gitea、Gogs 与 GitHub 的事件头及签名头：事件头按 Gitea → Gogs → GitHub
// 顺序取第一个非空值；签名头按 GitHub SHA-256 → GitHub SHA-1 → Gitea → Gogs
// 顺序取第一个非空值，命中即按对应格式校验，失败不回退到后续头，避免降级绕过。
package webhook

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"net/http"
	"strings"
)

// eventHeaders 是各平台事件头名称，按优先级从高到低排列。
var eventHeaders = []string{"X-Gitea-Event", "X-Gogs-Event", "X-GitHub-Event"}

// VerifyEvent 校验请求是否由指定事件类型触发。
// header 是 webhook 请求头；event 是期望的事件名（如 "push"）。
// 依次读取 Gitea、Gogs、GitHub 事件头，取第一个非空值判断是否等于 event；
// 事件头全部缺失或不匹配时返回 false。
func VerifyEvent(header http.Header, event string) bool {
	for _, name := range eventHeaders {
		if value := headerFirstValue(header, name); value != "" {
			return value == event
		}
	}
	return false
}

// VerifySignature 校验 webhook 请求体的 HMAC 签名。
// header 是 webhook 请求头；body 是原始请求体字节；secret 是仓库配置的密钥。
// 按 GitHub SHA-256、GitHub SHA-1、Gitea、Gogs 签名头的顺序取第一个非空值，
// 命中后按对应格式校验，失败即返回 false 且不回退到其他签名头；
// 所有签名头均缺失时返回 false。
func VerifySignature(header http.Header, body []byte, secret string) bool {
	// GitHub 新版签名头带 "sha256=" 前缀，优先级最高。
	if sig := headerFirstValue(header, "X-Hub-Signature-256"); sig != "" {
		hexSig, ok := cutSignature(sig, "sha256")
		return ok && verifyPlainSignature(hexSig, sha256.New, body, secret)
	}
	// 旧版 GitHub 签名头带 "sha1=" 前缀，仅在 SHA-256 头缺失时生效。
	if sig := headerFirstValue(header, "X-Hub-Signature"); sig != "" {
		hexSig, ok := cutSignature(sig, "sha1")
		return ok && verifyPlainSignature(hexSig, sha1.New, body, secret)
	}
	// Gitea 与 Gogs 签名头为纯 hex 的 HMAC-SHA256。
	if sig := headerFirstValue(header, "X-Gitea-Signature"); sig != "" {
		return verifyPlainSignature(sig, sha256.New, body, secret)
	}
	if sig := headerFirstValue(header, "X-Gogs-Signature"); sig != "" {
		return verifyPlainSignature(sig, sha256.New, body, secret)
	}
	return false
}

// headerFirstValue 按名称读取请求头的第一个值，匹配时忽略大小写。
// header 是请求头集合；name 是头名称。
// 标准库会把入站请求头规范化为 X-Github-Event 等规范形式，而手工构造的
// http.Header 可能保留 X-GitHub-Event 等原始大小写，因此精确查找未命中时
// 再遍历键做大小写折叠匹配。头不存在或无值时返回空串。
func headerFirstValue(header http.Header, name string) string {
	if values := header[name]; len(values) > 0 {
		return values[0]
	}
	for key, values := range header {
		if len(values) > 0 && strings.EqualFold(key, name) {
			return values[0]
		}
	}
	return ""
}

// cutSignature 从 "算法=<hex>" 形式的签名头中取出 hex 摘要部分。
// sig 是完整的签名头值；prefix 是期望的算法前缀（如 "sha256"）。
// 缺少等号或前缀不匹配时第二个返回值返回 false。
func cutSignature(sig, prefix string) (string, bool) {
	gotPrefix, hexSig, found := strings.Cut(sig, "=")
	if !found || gotPrefix != prefix {
		return "", false
	}
	return hexSig, true
}

// verifyPlainSignature 以常量时间比较头中给出的 hex 摘要与期望的 HMAC 摘要。
// gotHex 是请求头中给出的 hex 签名；newHash 是签名使用的哈希构造函数；
// body 是参与签名的原始请求体；secret 是签名密钥。两者相等时返回 true。
func verifyPlainSignature(gotHex string, newHash func() hash.Hash, body []byte, secret string) bool {
	mac := hmac.New(newHash, []byte(secret))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(gotHex), []byte(expected))
}
