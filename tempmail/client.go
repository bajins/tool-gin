package tempmail

/**
 * client.go 封装 temp-mail.io 临时邮箱 API 的基础请求能力：
 * 统一 JSON 编解码、非 2xx 状态映射为 APIError，并提供账号失效判定。
 */

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultBaseURL 是 temp-mail.io 内部 API 的基础地址。
	DefaultBaseURL = "https://api.internal.temp-mail.io/api"
	// pathEmailNew 是创建临时邮箱的接口路径。
	pathEmailNew = "/v3/email/new"
	// defaultHTTPTimeout 是单次 HTTP 请求的超时时间。
	defaultHTTPTimeout = 15 * time.Second
	// defaultPollInterval 是等待新邮件时的默认轮询间隔。
	defaultPollInterval = 3 * time.Second
)

// Client 是 temp-mail.io API 的轻量客户端，基础地址可注入以便测试。
type Client struct {
	baseURL      string
	http         *http.Client
	pollInterval time.Duration
}

// NewClient 使用给定的基础地址创建客户端，设置 15 秒请求超时与 3 秒轮询间隔。
// baseURL 为 API 基础地址，例如 DefaultBaseURL 或测试用 httptest 地址。
func NewClient(baseURL string) *Client {
	return &Client{
		baseURL:      strings.TrimRight(baseURL, "/"),
		http:         &http.Client{Timeout: defaultHTTPTimeout},
		pollInterval: defaultPollInterval,
	}
}

// APIError 表示服务端返回了非 2xx 的 HTTP 状态码。
type APIError struct {
	Status int
}

// Error 实现 error 接口。
func (e *APIError) Error() string {
	return fmt.Sprintf("tempmail: unexpected status %d", e.Status)
}

// IsAccountInvalid 判断错误是否表示邮箱已失效：401、403、404 均视为失效。
// err 为待判断的错误。
func IsAccountInvalid(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.Status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return true
	default:
		return false
	}
}

// do 发送 JSON 请求并返回响应体；非 2xx 时返回 *APIError。
// ctx 控制请求生命周期，method 为 HTTP 方法，path 为相对基础地址的路径，
// body 为需要 JSON 序列化的请求体（nil 表示无请求体）。
func (c *Client) do(ctx context.Context, method, path string, body any) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, &APIError{Status: resp.StatusCode}
	}
	return data, nil
}
