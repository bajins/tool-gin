// payload.go 解析 Gitea/Gogs 的 push 事件载荷，提取仓库 full_name。
// 支持直接 application/json 请求体与 x-www-form-urlencoded 表单中的 payload 字段
// （Gitea/Gogs 默认以表单方式投递），其他 Content-Type 一律拒绝。
package webhook

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/url"
)

// pushPayload 是 push 事件载荷中本包关心的字段子集。
type pushPayload struct {
	// Repository 是推送目标仓库的信息。
	Repository struct {
		// FullName 是仓库全名，形如 "owner/repo"。
		FullName string `json:"full_name"`
	} `json:"repository"`
}

// ParsePushPayload 从 webhook 请求中解析推送仓库的全名。
// contentType 是请求的 Content-Type 头；body 是原始请求体字节。
// JSON 请求体直接解析；表单请求体取 payload 字段后再解析 JSON；
// 其他类型、载荷无法解析或 repository.full_name 缺失时返回错误。
func ParsePushPayload(contentType string, body []byte) (string, error) {
	var raw []byte
	// 空 Content-Type 视为表单，跳过 MIME 解析（空串会被 ParseMediaType 判为非法）。
	mediaType := ""
	if contentType != "" {
		parsed, _, err := mime.ParseMediaType(contentType)
		if err != nil {
			return "", fmt.Errorf("parse content type: %w", err)
		}
		mediaType = parsed
	}
	switch mediaType {
	case "application/json":
		raw = body
	case "", "application/x-www-form-urlencoded":
		// Gitea/Gogs 默认以表单方式投递，真实载荷在 payload 字段中。
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return "", fmt.Errorf("parse form body: %w", err)
		}
		payload := form.Get("payload")
		if payload == "" {
			return "", fmt.Errorf("form payload field is missing")
		}
		raw = []byte(payload)
	default:
		return "", fmt.Errorf("unsupported content type %q", mediaType)
	}
	var p pushPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", fmt.Errorf("parse push payload: %w", err)
	}
	if p.Repository.FullName == "" {
		return "", fmt.Errorf("push payload: repository full_name is required")
	}
	return p.Repository.FullName, nil
}
