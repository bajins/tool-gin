// verify.go 实现 webhook 签名校验逻辑。
// 各平台验签方式：
// GitHub 优先 X-Hub-Signature-256（sha256= 前缀），缺失时回退 X-Hub-Signature（sha1= 前缀）；
// Gitea、Gogs 分别为 X-Gitea-Signature、X-Gogs-Signature（纯 hex HMAC-SHA256）；
// Forgejo 优先 X-Forgejo-Signature，缺失时回退 X-Gitea-Signature（纯 hex HMAC-SHA256）；
// GitLab 将 X-Gitlab-Token 与 secret 常量时间比较；
// Gitee 支持密码模式（X-Gitee-Token 等于 secret）与签名模式（base64 HMAC-SHA256，
// 毫秒时间戳须在容差内）；Bitbucket Cloud 与 Data Center 使用 X-Hub-Signature
// （缺失时 X-Hub-Signature-256）的 sha256=<hex> HMAC-SHA256；
// Azure DevOps 校验 Authorization: Basic 中的密码（及可选用户名）；
// CODING 使用 X-Coding-Signature 的 sha1=<hex> HMAC-SHA1。
// 签名头命中后失败即返回 false，不再回退到其他签名头，避免降级绕过。
package webhook

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"hash"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// giteeTimestampTolerance 是 Gitee 签名模式允许的时间戳与当前时间的最大偏差。
const giteeTimestampTolerance = time.Hour

// VerifySignature 校验 webhook 请求体的签名。
// provider 是已识别的来源平台；header 是 webhook 请求头；body 是原始请求体字节；
// config 是仓库配置，校验使用其中的 Secret；
// now 是当前时间，Gitee 签名模式用它校验毫秒时间戳是否在容差内。
// 签名头缺失、格式错误或不匹配时返回 false；所有支持的平台均已实现验签，未知平台由 switch 默认分支返回 false。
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
	case ProviderGitLab:
		// GitLab 使用明文 Secret token，缺头或不等时拒绝。
		token := headerFirstValue(header, "X-Gitlab-Token")
		return token != "" && constantTimeEqual(token, config.Secret)
	case ProviderGitee:
		token := headerFirstValue(header, "X-Gitee-Token")
		if token == "" {
			return false
		}
		// 密码模式：WebHook 侧配置密码，token 与 secret 等值。
		if constantTimeEqual(token, config.Secret) {
			return true
		}
		// 签名模式：token 为 base64(HMAC-SHA256(timestamp+"\n"+secret))，
		// 时间戳为毫秒且在容差内，防止旧请求被重放。
		timestamp := headerFirstValue(header, "X-Gitee-Timestamp")
		millis, err := strconv.ParseInt(timestamp, 10, 64)
		if err != nil {
			return false
		}
		if now.Sub(time.UnixMilli(millis)).Abs() > giteeTimestampTolerance {
			return false
		}
		mac := hmac.New(sha256.New, []byte(config.Secret))
		mac.Write([]byte(timestamp + "\n" + config.Secret))
		expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		// Gitee 可能对 token 做 URL 编码，原始与编码形式均接受。
		return constantTimeEqual(token, expected) || constantTimeEqual(token, url.QueryEscape(expected))
	case ProviderBitbucket, ProviderBitbucketServer:
		// Bitbucket Cloud 与 Data Center 均以 X-Hub-Signature 的 sha256=<hex>
		// 验签；该头缺失时回退 X-Hub-Signature-256，命中后失败不再回退。
		sig := headerFirstValue(header, "X-Hub-Signature")
		if sig == "" {
			sig = headerFirstValue(header, "X-Hub-Signature-256")
		}
		hexSig, ok := cutSignature(sig, "sha256")
		return ok && verifyPlainSignature(hexSig, sha256.New, body, config.Secret)
	case ProviderAzureDevOps:
		return verifyAzureDevOpsAuth(header, config)
	case ProviderCoding:
		hexSig, ok := cutSignature(headerFirstValue(header, "X-Coding-Signature"), "sha1")
		return ok && verifyPlainSignature(hexSig, sha1.New, body, config.Secret)
	}
	return false
}

// verifyAzureDevOpsAuth 校验 Azure DevOps 的 Basic Auth 凭据。
// header 是 webhook 请求头；config 提供期望的密码与可选用户名。
// 方案名大小写不敏感；解码后按首个 ":" 切分用户名与密码；
// 密码始终与 config.Secret 常量时间比较，config.Username 非空时用户名也须匹配。
// 头缺失、格式非法或凭据不匹配时返回 false。
func verifyAzureDevOpsAuth(header http.Header, config RepositoryConfig) bool {
	scheme, encoded, found := strings.Cut(headerFirstValue(header, "Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Basic") {
		return false
	}
	// RFC 7235 允许 scheme 与凭据之间出现多个空格，去除多余空白后再解码。
	encoded = strings.TrimSpace(encoded)
	if encoded == "" {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return false
	}
	username, password, found := strings.Cut(string(decoded), ":")
	if !found {
		return false
	}
	if config.Username != "" && !constantTimeEqual(username, config.Username) {
		return false
	}
	return constantTimeEqual(password, config.Secret)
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
