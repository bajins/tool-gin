// verify.go 实现 webhook 签名校验逻辑。
// 本任务覆盖 GitHub、Gitea、Gogs 与 Forgejo 的 HMAC 签名：
// GitHub 优先 X-Hub-Signature-256（sha256= 前缀），缺失时回退 X-Hub-Signature（sha1= 前缀）；
// Gitea、Gogs 分别为 X-Gitea-Signature、X-Gogs-Signature（纯 hex HMAC-SHA256）；
// Forgejo 优先 X-Forgejo-Signature，缺失时回退 X-Gitea-Signature（纯 hex HMAC-SHA256）。
// 签名头命中后失败即返回 false，不再回退到其他签名头，避免降级绕过。
package webhook

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"hash"
	"net/http"
	"strings"
	"time"
)

// VerifySignature 校验 webhook 请求体的签名。
// provider 是已识别的来源平台；header 是 webhook 请求头；body 是原始请求体字节；
// config 是仓库配置，校验使用其中的 Secret；now 是当前时间，
// 供带时间戳校验的平台（如 Gitee）使用，本任务覆盖的平台不读取。
// 签名头缺失、格式错误或不匹配时返回 false；暂未实现验签的平台一律返回 false。
func VerifySignature(provider Provider, header http.Header, body []byte, config RepositoryConfig, now time.Time) bool {
	switch provider {
	case ProviderGitHub:
		// 新版 SHA-256 头优先，命中后不因失败回退到 SHA-1，避免降级绕过。
		if sig := headerFirstValue(header, "X-Hub-Signature-256"); sig != "" {
			hexSig, ok := cutSignature(sig, "sha256")
			return ok && verifyPlainSignature(hexSig, sha256.New, body, config.Secret)
		}
		if sig := headerFirstValue(header, "X-Hub-Signature"); sig != "" {
			hexSig, ok := cutSignature(sig, "sha1")
			return ok && verifyPlainSignature(hexSig, sha1.New, body, config.Secret)
		}
		return false
	case ProviderGitea:
		sig := headerFirstValue(header, "X-Gitea-Signature")
		return sig != "" && verifyPlainSignature(sig, sha256.New, body, config.Secret)
	case ProviderGogs:
		sig := headerFirstValue(header, "X-Gogs-Signature")
		return sig != "" && verifyPlainSignature(sig, sha256.New, body, config.Secret)
	case ProviderForgejo:
		// Forgejo 自带签名头存在时以其为准，失败也不回退。
		if sig := headerFirstValue(header, "X-Forgejo-Signature"); sig != "" {
			return verifyPlainSignature(sig, sha256.New, body, config.Secret)
		}
		if sig := headerFirstValue(header, "X-Gitea-Signature"); sig != "" {
			return verifyPlainSignature(sig, sha256.New, body, config.Secret)
		}
		return false
	}
	return false
}

// constantTimeEqual 以常量时间比较两个字符串是否相等。
// a、b 是待比较的字符串；明文令牌类校验使用它，避免定时侧信道泄露匹配位置。
func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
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
