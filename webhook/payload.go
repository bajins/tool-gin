// payload.go 统一解析各平台 webhook 的 push 事件载荷，提取来源平台与仓库键。
// 支持直接 application/json 请求体与 x-www-form-urlencoded 表单中的 payload 字段
// （Gitea/Gogs 默认以表单方式投递），其他 Content-Type 一律拒绝。
// 解析顺序为：解码载荷 → 识别平台 → 判定 push 事件 → 提取仓库键。
package webhook

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

// PushEvent 是解析后的 push 事件，含来源平台与用于查找配置的仓库键。
type PushEvent struct {
	// Provider 是依据请求头与载荷识别出的来源平台。
	Provider Provider
	// Repo 是从载荷中提取的仓库全名，作为配置 map 的键。
	Repo string
}

// ParsePush 从 webhook 请求中解析 push 事件。
// header 是 webhook 请求头；contentType 是请求的 Content-Type 头；
// body 是原始请求体字节。
// 依次执行载荷解码、平台识别、push 事件判定与仓库键提取；
// 事件不是 push 时返回 ErrNotPush，无法识别平台时返回 ErrUnknownProvider，
// 载荷非法或仓库键缺失时返回其他错误。
func ParsePush(header http.Header, contentType string, body []byte) (PushEvent, error) {
	payload, err := decodePayload(contentType, body)
	if err != nil {
		return PushEvent{}, err
	}
	provider, err := detectProvider(header, payload)
	if err != nil {
		return PushEvent{}, err
	}
	if !isPushEvent(provider, header, payload) {
		return PushEvent{}, ErrNotPush
	}
	repo, err := repositoryName(provider, payload)
	if err != nil {
		return PushEvent{}, err
	}
	return PushEvent{Provider: provider, Repo: repo}, nil
}

// decodePayload 把请求体解码为通用 JSON 对象。
// contentType 是请求的 Content-Type 头；body 是原始请求体字节。
// application/json 直接解析；空 Content-Type 或表单取 payload 字段后再解析 JSON
// （Gitea/Gogs 默认以表单方式投递）；其他 Content-Type、表单缺少 payload 字段
// 或 JSON 无法解析时返回错误。
func decodePayload(contentType string, body []byte) (map[string]any, error) {
	var raw []byte
	// 空 Content-Type 视为表单，跳过 MIME 解析（空串会被 ParseMediaType 判为非法）。
	mediaType := ""
	if contentType != "" {
		parsed, _, err := mime.ParseMediaType(contentType)
		if err != nil {
			return nil, fmt.Errorf("parse content type: %w", err)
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
			return nil, fmt.Errorf("parse form body: %w", err)
		}
		payload := form.Get("payload")
		if payload == "" {
			return nil, fmt.Errorf("form payload field is missing")
		}
		raw = []byte(payload)
	default:
		return nil, fmt.Errorf("unsupported content type %q", mediaType)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("parse payload: %w", err)
	}
	return payload, nil
}

// isPushEvent 判断已识别平台的事件是否为 push。
// provider 是识别出的平台；header 是 webhook 请求头；payload 是已解析的载荷。
// GitHub/Gitea/Gogs 读取各自事件头是否等于 "push"；Forgejo 优先读 X-Forgejo-Event，
// 缺失时回退 X-Gitea-Event（Codeberg 仍发 Gitea 头）；GitLab 与 Gitee 的事件值为
// "Push Hook"，Gitee 还需排除 X-Gitee-Ping: true 的连通性测试；Bitbucket Cloud 与
// Bitbucket Data Center 分别以 X-Event-Key 的 repo:push、repo:refs_changed 表示 push；
// Azure DevOps 以载荷 eventType 等于 "git.push" 表示 push；CODING 以 X-Coding-Event
// 等于 "push" 表示 push。其他情况一律视为非 push。
func isPushEvent(provider Provider, header http.Header, payload map[string]any) bool {
	switch provider {
	case ProviderGitHub:
		return headerFirstValue(header, "X-GitHub-Event") == "push"
	case ProviderGitea:
		return headerFirstValue(header, "X-Gitea-Event") == "push"
	case ProviderGogs:
		return headerFirstValue(header, "X-Gogs-Event") == "push"
	case ProviderForgejo:
		// Forgejo 自带事件头存在时以其为准，不再看 Gitea 头。
		if event := headerFirstValue(header, "X-Forgejo-Event"); event != "" {
			return event == "push"
		}
		return headerFirstValue(header, "X-Gitea-Event") == "push"
	case ProviderGitLab:
		return headerFirstValue(header, "X-Gitlab-Event") == "Push Hook"
	case ProviderGitee:
		// Gitee 的 ping 测试同样携带 Push Hook 事件头，需单独排除。
		if strings.EqualFold(headerFirstValue(header, "X-Gitee-Ping"), "true") {
			return false
		}
		return headerFirstValue(header, "X-Gitee-Event") == "Push Hook"
	case ProviderBitbucket:
		return headerFirstValue(header, "X-Event-Key") == "repo:push"
	case ProviderBitbucketServer:
		return headerFirstValue(header, "X-Event-Key") == "repo:refs_changed"
	case ProviderAzureDevOps:
		// Azure DevOps 没有独立事件头，push 事件在载荷中以 eventType 标识。
		eventType, _ := payload["eventType"].(string)
		return eventType == "git.push"
	case ProviderCoding:
		return headerFirstValue(header, "X-Coding-Event") == "push"
	}
	return false
}

// repositoryName 从载荷中提取仓库键。
// provider 是识别出的平台；payload 是已解析的载荷。
// GitHub、Gitea、Gogs、Forgejo 与 Bitbucket Cloud 取 repository.full_name；
// Bitbucket Data Center 取驼峰字段 repository.fullName；GitLab 取 project.path_with_namespace；
// Gitee 优先 repository.full_name，缺失时拼接 namespace（字符串或 namespace.path）
// 与 path（缺失时用 name）；Azure DevOps 拼接 resource.repository.project.name 与
// resource.repository.name；CODING 优先 repository.full_name，缺失时依次回退
// project.path_with_namespace 与 repository.path_with_namespace。
// 仓库键缺失或平台暂未支持时返回错误。
func repositoryName(provider Provider, payload map[string]any) (string, error) {
	switch provider {
	case ProviderGitHub, ProviderGitea, ProviderGogs, ProviderForgejo, ProviderBitbucket:
		name := nestedString(payload, "repository", "full_name")
		if name == "" {
			return "", fmt.Errorf("payload: repository full_name is required")
		}
		return name, nil
	case ProviderBitbucketServer:
		name := nestedString(payload, "repository", "fullName")
		if name == "" {
			return "", fmt.Errorf("payload: repository fullName is required")
		}
		return name, nil
	case ProviderGitLab:
		// GitLab 的仓库全名位于 project 而非 repository。
		name := nestedString(payload, "project", "path_with_namespace")
		if name == "" {
			return "", fmt.Errorf("payload: project path_with_namespace is required")
		}
		return name, nil
	case ProviderGitee:
		if name := nestedString(payload, "repository", "full_name"); name != "" {
			return name, nil
		}
		// Gitee 部分事件缺少 full_name，回退拼接 namespace 与 path/name。
		namespace := nestedString(payload, "repository", "namespace")
		if namespace == "" {
			namespace = nestedString(payload, "repository", "namespace", "path")
		}
		repoPath := nestedString(payload, "repository", "path")
		if repoPath == "" {
			repoPath = nestedString(payload, "repository", "name")
		}
		if namespace == "" || repoPath == "" {
			return "", fmt.Errorf("payload: repository full_name or namespace and path are required")
		}
		return namespace + "/" + repoPath, nil
	case ProviderAzureDevOps:
		// Azure DevOps 的仓库键由项目名与仓库名拼接，任一缺失都无法定位配置。
		project := nestedString(payload, "resource", "repository", "project", "name")
		repo := nestedString(payload, "resource", "repository", "name")
		if project == "" || repo == "" {
			return "", fmt.Errorf("payload: resource repository project name and name are required")
		}
		return project + "/" + repo, nil
	case ProviderCoding:
		if name := nestedString(payload, "repository", "full_name"); name != "" {
			return name, nil
		}
		// CODING 的不同事件把全名放在 project 或 repository.path_with_namespace 中。
		if name := nestedString(payload, "project", "path_with_namespace"); name != "" {
			return name, nil
		}
		if name := nestedString(payload, "repository", "path_with_namespace"); name != "" {
			return name, nil
		}
		return "", fmt.Errorf("payload: repository full_name or path_with_namespace is required")
	}
	return "", fmt.Errorf("payload: provider %q is not supported yet", provider)
}

// nestedString 按路径逐层读取 JSON 对象中的字符串字段。
// payload 是根对象；path 是依次深入的字段名序列。
// 任一层缺失、不是对象或末值不是字符串时返回空串。
func nestedString(payload map[string]any, path ...string) string {
	var current any = payload
	for _, key := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current, ok = object[key]
		if !ok {
			return ""
		}
	}
	value, _ := current.(string)
	return value
}
