package reptile

/**
 * svp_nodebuf.go 实现 nodebuf 来源：从项目内固定配置文件 config/nodebuf_session
 * 读取 nodebuf-session 会话 Cookie，通过站点 HTTP 接口完成每日签到、领取全部节点的
 * Base64 订阅。领取结果仅在内存中缓存到当前节点批次的 expiresAt，过期后重新签到并领取。
 */

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"tool-gin/utils"

	"github.com/go-resty/resty/v2"
)

const (
	// nodebufBaseURL 是 nodebuf 站点根地址
	nodebufBaseURL = "https://nodebuf.com"
	// nodebufCookieFile 是保存 nodebuf-session Cookie 的项目内固定配置文件路径（相对工作目录）
	nodebufCookieFile = "config/nodebuf_session"
	// nodebufCookieName 是 nodebuf 的会话 Cookie 名
	nodebufCookieName = "nodebuf-session"
	// nodebufDefaultSelectionCost 是接口未返回批量领取价格时的默认扣分
	nodebufDefaultSelectionCost = 3
)

// nodebufNode 是节点选择接口返回的节点项。
type nodebufNode struct {
	ID        string `json:"id"`
	Revision  string `json:"revision"`
	ExpiresAt string `json:"expiresAt"`
}

// nodebufSelection 是节点选择接口的响应。
type nodebufSelection struct {
	Items   []nodebufNode `json:"items"`
	Enabled *bool         `json:"enabled"`
	Prices  struct {
		Selection int `json:"selection"`
	} `json:"prices"`
}

// nodebufCheckInStatus 是签到状态接口的响应。
type nodebufCheckInStatus struct {
	CheckedIn bool `json:"checkedIn"`
}

// nodebufNodeRef 是批量领取请求中的节点引用。
type nodebufNodeRef struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

// nodebufAccessRequest 是批量领取接口的请求体。
type nodebufAccessRequest struct {
	RequestID    string           `json:"requestId"`
	Action       string           `json:"action"`
	ExpectedCost int              `json:"expectedCost"`
	Target       string           `json:"target"`
	Nodes        []nodebufNodeRef `json:"nodes"`
}

// nodebufAccessResponse 是批量领取接口的响应。
type nodebufAccessResponse struct {
	Content string `json:"content"`
	Target  string `json:"target"`
}

// nodebufSource 持有 nodebuf 会话 Cookie、批次缓存与可注入依赖。
type nodebufSource struct {
	baseURL      string
	cookieFile   string
	now          func() time.Time
	newRequestID func() string
	client       *resty.Client

	mu              sync.Mutex
	cookie          string
	fileCookie      string
	cachedContent   string
	cachedExpiresAt time.Time
}

// defaultNodebuf 是默认 nodebuf 来源实例，会话 Cookie 读取项目内固定配置文件。
var defaultNodebuf = newnodebufFileSource(nodebufBaseURL, nodebufCookieFile)

// getSvpNodebuf 获取 nodebuf 当前批次的订阅内容。
//
// ctx 控制请求生命周期。
func getSvpNodebuf(ctx context.Context) (string, error) {
	return defaultNodebuf.get(ctx)
}

// newnodebufSource 创建使用指定 Cookie 的 nodebuf 来源实例。
//
// baseURL 为站点根地址；cookie 为 nodebuf-session 值或带 cookie 名前缀的字符串。
func newnodebufSource(baseURL, cookie string) *nodebufSource {
	return &nodebufSource{
		baseURL:      strings.TrimRight(baseURL, "/"),
		now:          time.Now,
		newRequestID: newNodebufRequestID,
		client: resty.New().SetTimeout(svpRequestTimeout).
			SetHeader("User-Agent", utils.UserAgent).
			SetHeader("Accept", "application/json"),
		cookie: normalizeNodebufCookie(cookie),
	}
}

// newnodebufFileSource 创建从固定配置文件读取 Cookie 的 nodebuf 来源实例。
//
// baseURL 为站点根地址；cookieFile 为保存会话 Cookie 的文件路径。
func newnodebufFileSource(baseURL, cookieFile string) *nodebufSource {
	s := newnodebufSource(baseURL, "")
	s.cookieFile = cookieFile
	return s
}

// get 返回当前批次已领取的订阅内容；缓存缺失或批次过期时执行签到并重新领取。
//
// ctx 控制请求生命周期。
func (s *nodebufSource) get(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reloadCookieFromFile()
	// 未配置会话 Cookie 时静默跳过该来源
	if s.cookie == "" {
		return "", nil
	}
	now := s.now()
	if s.cachedContent != "" && now.Before(s.cachedExpiresAt) {
		return s.cachedContent, nil
	}
	// 签到失败不阻断领取，领取接口会给出最终错误
	if err := s.checkIn(ctx); err != nil {
		log.Println("SVP nodebuf 签到失败", err)
	}
	items, expectedCost, err := s.fetchSelection(ctx)
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		return "", nil
	}
	expiresAt, err := parseNodebufBatchExpiry(items)
	if err != nil {
		return "", err
	}
	// 批次已过期时不再领取，避免浪费积分
	if !now.Before(expiresAt) {
		return "", nil
	}
	content, err := s.claim(ctx, items, expectedCost)
	if err != nil {
		return "", err
	}
	s.cachedContent = content
	s.cachedExpiresAt = expiresAt
	return content, nil
}

// checkIn 查询今日签到状态，未签到时提交签到。
//
// ctx 控制请求生命周期。
func (s *nodebufSource) checkIn(ctx context.Context) error {
	resp, err := s.send(ctx, http.MethodGet, "/api/account/points/check-in", nil)
	if err != nil {
		return err
	}
	var status nodebufCheckInStatus
	if err := json.Unmarshal(resp.Body(), &status); err != nil {
		return err
	}
	if status.CheckedIn {
		return nil
	}
	_, err = s.send(ctx, http.MethodPost, "/api/account/points/check-in", nil)
	return err
}

// fetchSelection 获取全部可选节点及批量领取所需积分。
//
// ctx 控制请求生命周期。
func (s *nodebufSource) fetchSelection(ctx context.Context) ([]nodebufNode, int, error) {
	resp, err := s.send(ctx, http.MethodGet, "/api/public/free-nodes/selection?q=&protocol=", nil)
	if err != nil {
		return nil, 0, err
	}
	var selection nodebufSelection
	if err := json.Unmarshal(resp.Body(), &selection); err != nil {
		return nil, 0, err
	}
	if selection.Enabled != nil && !*selection.Enabled {
		return nil, 0, nil
	}
	return selection.Items, nodebufExpectedCost(selection.Prices.Selection), nil
}

// claim 请求将节点列表转换为 Base64 订阅并返回解码后的明文内容。
//
// ctx 控制请求生命周期；items 为待领取节点；expectedCost 为本次预期扣分。
func (s *nodebufSource) claim(ctx context.Context, items []nodebufNode, expectedCost int) (string, error) {
	request := buildNodebufAccessRequest(items, expectedCost, s.newRequestID())
	resp, err := s.send(ctx, http.MethodPost, "/api/account/free-nodes/access", request)
	if err != nil {
		return "", err
	}
	return parseNodebufAccessResponse(resp.Body())
}

// send 发送携带当前会话 Cookie 的请求，成功后保存响应下发的新 Cookie。
//
// ctx 控制请求生命周期；method 为 HTTP 方法；path 为相对站点根地址的接口路径；
// body 为请求体，非空时以 JSON 发送。
func (s *nodebufSource) send(ctx context.Context, method, path string, body any) (*resty.Response, error) {
	req := s.client.R().SetContext(ctx)
	if s.cookie != "" {
		req.SetCookie(&http.Cookie{Name: nodebufCookieName, Value: s.cookie})
	}
	if body != nil {
		req.SetHeader("Content-Type", "application/json").SetBody(body)
	}
	resp, err := req.Execute(method, s.baseURL+path)
	if err != nil {
		return nil, err
	}
	if resp.IsError() {
		return nil, fmt.Errorf("nodebuf 请求失败: %v", resp.Status())
	}
	for _, cookie := range resp.Cookies() {
		if cookie.Name == nodebufCookieName && cookie.Value != "" {
			s.cookie = cookie.Value
		}
	}
	return resp, nil
}

// reloadCookieFromFile 从固定配置文件读取最新会话 Cookie。
// 文件不存在或内容为空时保留当前 Cookie；文件内容变化时覆盖当前 Cookie，
// 内容未变化时保留响应轮换后的内存 Cookie。
func (s *nodebufSource) reloadCookieFromFile() {
	if s.cookieFile == "" {
		return
	}
	content, err := os.ReadFile(s.cookieFile)
	if err != nil {
		return
	}
	cookie := normalizeNodebufCookie(string(content))
	if cookie != "" && cookie != s.fileCookie {
		s.cookie = cookie
		s.fileCookie = cookie
	}
}

// normalizeNodebufCookie 去除 Cookie 首尾空白及可选的 cookie 名前缀。
//
// cookie 为环境变量或响应中的会话 Cookie 字符串。
func normalizeNodebufCookie(cookie string) string {
	cookie = strings.TrimSpace(cookie)
	cookie = strings.TrimPrefix(cookie, nodebufCookieName+"=")
	return strings.TrimSpace(cookie)
}

// nodebufExpectedCost 返回批量领取应声明的扣分，价格非正时使用默认值。
//
// price 为选择接口 prices.selection 返回的价格。
func nodebufExpectedCost(price int) int {
	if price > 0 {
		return price
	}
	return nodebufDefaultSelectionCost
}

// parseNodebufBatchExpiry 解析节点批次的过期时间，返回所有节点中最早的 expiresAt。
//
// items 为选择接口返回的节点列表；缺少或无法解析 expiresAt 时返回错误。
func parseNodebufBatchExpiry(items []nodebufNode) (time.Time, error) {
	if len(items) == 0 {
		return time.Time{}, errors.New("nodebuf 节点列表为空")
	}
	var earliest time.Time
	for _, item := range items {
		expiresAt, err := time.Parse(time.RFC3339, item.ExpiresAt)
		if err != nil {
			return time.Time{}, fmt.Errorf("解析节点过期时间失败: %w", err)
		}
		if earliest.IsZero() || expiresAt.Before(earliest) {
			earliest = expiresAt
		}
	}
	return earliest, nil
}

// buildNodebufAccessRequest 构造批量领取 Base64 订阅的请求体。
//
// items 为待领取节点列表；expectedCost 为本次预期扣分；requestID 为幂等请求标识。
func buildNodebufAccessRequest(items []nodebufNode, expectedCost int, requestID string) nodebufAccessRequest {
	nodes := make([]nodebufNodeRef, 0, len(items))
	for _, item := range items {
		nodes = append(nodes, nodebufNodeRef{ID: item.ID, Revision: item.Revision})
	}
	return nodebufAccessRequest{
		RequestID:    requestID,
		Action:       "convert",
		ExpectedCost: expectedCost,
		Target:       "base64",
		Nodes:        nodes,
	}
}

// parseNodebufAccessResponse 解析领取响应并返回解码后的明文订阅内容。
//
// body 为领取接口返回的 JSON 字节；响应内容无法解析为订阅文本时返回错误。
func parseNodebufAccessResponse(body []byte) (string, error) {
	var resp nodebufAccessResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", err
	}
	content := parseSubscriptionContent([]byte(resp.Content))
	if content == "" {
		return "", errors.New("nodebuf 订阅内容解析失败")
	}
	return content, nil
}

// newNodebufRequestID 生成领取请求使用的随机 UUID v4。
func newNodebufRequestID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("nodebuf-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
