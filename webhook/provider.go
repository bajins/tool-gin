// provider.go 定义受支持的 webhook 平台标识与来源平台的识别逻辑。
// 识别优先依据平台事件头的存在性，优先级从高到低为
// Forgejo → Gitea → Gogs → GitHub → GitLab → Gitee → Coding；
// 事件头全部缺失时，再以 Bitbucket 的 X-Event-Key 区分两类事件，
// 最后以载荷中的 eventType 字段判定 Azure DevOps。
// 无法识别平台时返回 ErrUnknownProvider；识别到平台但事件不是 push 时返回 ErrNotPush。
package webhook

import (
	"errors"
	"net/http"
)

// Provider 标识 webhook 推送的来源平台。
type Provider string

// 受支持的平台标识，值与配置文件中 provider 字段的取值一致。
const (
	ProviderGitHub          Provider = "github"
	ProviderGitea           Provider = "gitea"
	ProviderGogs            Provider = "gogs"
	ProviderForgejo         Provider = "forgejo"
	ProviderGitLab          Provider = "gitlab"
	ProviderGitee           Provider = "gitee"
	ProviderBitbucket       Provider = "bitbucket"
	ProviderBitbucketServer Provider = "bitbucket-server"
	ProviderAzureDevOps     Provider = "azuredevops"
	ProviderCoding          Provider = "coding"
)

// ErrNotPush 表示请求来自已识别的平台，但事件类型不是 push。
var ErrNotPush = errors.New("webhook: event is not push")

// ErrUnknownProvider 表示无法从请求头与载荷中识别出平台。
var ErrUnknownProvider = errors.New("webhook: unknown provider")

// supportedProviders 是全部受支持的平台，供 parseProvider 校验配置取值。
var supportedProviders = []Provider{
	ProviderGitHub,
	ProviderGitea,
	ProviderGogs,
	ProviderForgejo,
	ProviderGitLab,
	ProviderGitee,
	ProviderBitbucket,
	ProviderBitbucketServer,
	ProviderAzureDevOps,
	ProviderCoding,
}

// eventHeaderProviders 按识别优先级从高到低排列平台事件头与对应平台。
// Forgejo 复用 Gitea 的事件头，必须排在 Gitea 之前才能正确区分。
var eventHeaderProviders = []struct {
	header   string
	provider Provider
}{
	{"X-Forgejo-Event", ProviderForgejo},
	{"X-Gitea-Event", ProviderGitea},
	{"X-Gogs-Event", ProviderGogs},
	{"X-GitHub-Event", ProviderGitHub},
	{"X-Gitlab-Event", ProviderGitLab},
	{"X-Gitee-Event", ProviderGitee},
	{"X-Coding-Event", ProviderCoding},
}

// parseProvider 把配置中的平台名解析为 Provider。
// name 是配置的 provider 字段值；空串表示未指定平台（合法，返回空值与 true），
// 非空时必须是受支持的平台名，否则返回空值与 false。
func parseProvider(name string) (Provider, bool) {
	if name == "" {
		return "", true
	}
	for _, p := range supportedProviders {
		if string(p) == name {
			return p, true
		}
	}
	return "", false
}

// detectProvider 根据请求头与载荷识别事件来源平台。
// header 是 webhook 请求头；payload 是已解析的 JSON 载荷，可能为 nil。
// 先按 eventHeaderProviders 的优先级检查事件头，命中即返回对应平台（不判断事件值）；
// 再按 X-Event-Key 区分 Bitbucket Cloud 与 Bitbucket Server 的 push 事件；
// 最后以载荷中的 eventType 字段判定 Azure DevOps。
// 无法识别平台时返回 ErrUnknownProvider，识别到平台但事件不是 push 时返回 ErrNotPush。
func detectProvider(header http.Header, payload map[string]any) (Provider, error) {
	for _, candidate := range eventHeaderProviders {
		if headerFirstValue(header, candidate.header) != "" {
			return candidate.provider, nil
		}
	}
	switch headerFirstValue(header, "X-Event-Key") {
	case "repo:push":
		return ProviderBitbucket, nil
	case "repo:refs_changed":
		return ProviderBitbucketServer, nil
	case "":
		// 没有 Bitbucket 事件头，继续检查 Azure DevOps 载荷。
	default:
		// Bitbucket 的其他事件（如 pullrequest:created）不是 push。
		return "", ErrNotPush
	}
	// Azure DevOps 没有独立的事件头，以载荷中的 eventType 字段识别。
	if eventType, ok := payload["eventType"].(string); ok && eventType != "" {
		return ProviderAzureDevOps, nil
	}
	return "", ErrUnknownProvider
}
