package html2pdf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/polestorm/gopdfgo/htmlpdf"
)

// cjkFamilyName 是内嵌 Noto Sans SC 字体文件中的家族名，供泛型字体族映射使用。
const cjkFamilyName = "Noto Sans SC"

// gopdfgoGenericFamilies 把所有 CSS 泛型字体族映射到内嵌中文字体，缺少的字符再回退到 Emoji 字体。
var gopdfgoGenericFamilies = map[string][]string{
	"serif":      {cjkFamilyName},
	"sans-serif": {cjkFamilyName},
	"monospace":  {cjkFamilyName},
	"cursive":    {cjkFamilyName},
	"fantasy":    {cjkFamilyName},
	"system-ui":  {cjkFamilyName},
}

// errBlockedRemoteAddress 表示远程资源解析到了内网或保留地址。
var errBlockedRemoteAddress = errors.New("html2pdf: blocked remote address")

// remoteHTTPClient 抓取 HTML 引用的公网资源；不读取代理环境变量，逐次解析并校验目标 IP。
var remoteHTTPClient = &http.Client{
	Timeout: remoteFetchTimeout,
	Transport: &http.Transport{
		// 禁用环境代理，避免请求绕过地址校验
		Proxy:       nil,
		DialContext: dialPublicOnly,
	},
}

// convertGopdfgo 使用 gopdfgo 引擎渲染 PDF。
// ctx 控制取消与超时；htmlContent 为原始 HTML；opts 提供页面参数。
func convertGopdfgo(ctx context.Context, htmlContent string, opts Options) ([]byte, error) {
	cjk, emoji, err := loadEmbeddedFonts()
	if err != nil {
		return nil, fmt.Errorf("html2pdf: load font: %w", err)
	}
	content := InjectStyle(normalizeCJKRadicals(htmlContent), opts.PageCSS())
	result, err := htmlpdf.Render(ctx, []byte(content), htmlpdf.Options{
		Fonts: []htmlpdf.Font{
			{Name: "NotoSansSC-Regular.ttf", Data: cjk},
			{Name: "NotoEmoji-Regular.ttf", Data: emoji},
		},
		GenericFamilies: gopdfgoGenericFamilies,
		Resolver:        fetchRemoteResource,
	})
	if err != nil {
		return nil, fmt.Errorf("html2pdf: convert: %w", err)
	}
	return result.PDF, nil
}

// dialPublicOnly 解析目标主机并只连接公网 IP，防止 DNS 重绑定与内网访问。
// ctx 为拨号上下文；network 为网络类型；addr 为目标 host:port。
func dialPublicOnly(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	var lastErr error
	for _, ip := range ips {
		if isBlockedIP(ip.IP) {
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("%w: %s", errBlockedRemoteAddress, host)
}

// isBlockedIP 判断 IP 是否属于回环、内网、链路本地、组播等不应访问的地址。
// ip 为待检查地址，nil 视为拦截。
func isBlockedIP(ip net.IP) bool {
	if ip == nil || !ip.IsGlobalUnicast() {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		// 0.0.0.0/8 与 100.64.0.0/10（运营商级 NAT）
		if v4[0] == 0 {
			return true
		}
		if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
			return true
		}
	}
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast()
}

// fetchRemoteResource 抓取 HTML 引用的远程图片、样式表等资源。
// rawURL 为待抓取地址；仅允许 http/https，响应体超过上限时返回错误。
func fetchRemoteResource(rawURL string) (htmlpdf.Resource, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return htmlpdf.Resource{}, fmt.Errorf("html2pdf: parse remote url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return htmlpdf.Resource{}, fmt.Errorf("html2pdf: unsupported remote scheme: %q", u.Scheme)
	}
	if u.Host == "" {
		return htmlpdf.Resource{}, errors.New("html2pdf: remote url has no host")
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return htmlpdf.Resource{}, fmt.Errorf("html2pdf: build remote request: %w", err)
	}
	req.Header.Set("User-Agent", "tool-gin-html2pdf")
	resp, err := remoteHTTPClient.Do(req)
	if err != nil {
		return htmlpdf.Resource{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return htmlpdf.Resource{}, fmt.Errorf("html2pdf: remote %s returned %s", rawURL, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRemoteAssetBytes+1))
	if err != nil {
		return htmlpdf.Resource{}, fmt.Errorf("html2pdf: read remote resource: %w", err)
	}
	if len(data) > maxRemoteAssetBytes {
		return htmlpdf.Resource{}, fmt.Errorf("html2pdf: remote resource exceeds %d bytes", maxRemoteAssetBytes)
	}
	return htmlpdf.Resource{Data: data, MediaType: resp.Header.Get("Content-Type")}, nil
}
