package utils

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	ContentTypeAXWFU = "application/x-www-form-urlencoded"
	ContentTypeMFD   = "multipart/form-data"
)

// UserAgent 通用浏览器 User-Agent，供请求与爬虫复用。
// 参考 https://useragentstring.com
var UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/134.0.0.0 Safari/537.36"

// contextCancelingBody 包装 http.Response.Body，在 Body 被完全读取或关闭后自动取消请求的 context，防止泄漏。
type contextCancelingBody struct {
	io.ReadCloser                    // 嵌入原始 Body，继承其 Read 和 Close 方法
	cancel        context.CancelFunc // 需要在读取结束或关闭时调用的 cancel 函数
}

// Read 读取底层 Body；读到 io.EOF 表示流已耗尽，此时安全取消 context。
// p: 接收读取数据的缓冲区。
func (b *contextCancelingBody) Read(p []byte) (n int, err error) {
	n, err = b.ReadCloser.Read(p)
	if err == io.EOF {
		b.cancel()
	}
	return n, err
}

// Close 关闭底层 Body 并取消 context；cancel 是幂等的，重复调用安全。
func (b *contextCancelingBody) Close() error {
	b.cancel()
	return b.ReadCloser.Close()
}

// HttpRequest 发送 HTTP 请求，复用 http.DefaultClient 的连接池。
//
// Content-Type 仅对携带请求体的 POST/PATCH/PUT 生效；GET/DELETE 等请求的 params 会编码为查询字符串追加到 URL。
// method: 请求方法，支持 GET、DELETE、HEAD、OPTIONS、TRACE、POST、PATCH、PUT
// urlText: 请求地址
// contentType: 请求体类型，取值 ContentTypeAXWFU、ContentTypeMFD 或默认 JSON
// params: 请求参数，POST/PATCH/PUT 作为请求体，其余方法作为查询参数
// header: 额外的请求头
func HttpRequest(method, urlText, contentType string, params, header map[string]string) (*http.Response, error) {
	if urlText == "" {
		panic(errors.New("url不能为空"))
	}
	method = strings.ToUpper(method)
	if method != http.MethodGet && method != http.MethodDelete && method != http.MethodHead &&
		method != http.MethodOptions && method != http.MethodTrace && method != http.MethodPost &&
		method != http.MethodPatch && method != http.MethodPut {
		return nil, errors.New("method不正确")
	}

	var body io.Reader
	if params != nil {
		if method == http.MethodPost || method == http.MethodPatch || method == http.MethodPut {
			switch contentType {
			case ContentTypeAXWFU: // application/x-www-form-urlencoded
				data := make(url.Values, len(params))
				for k, v := range params {
					data.Set(k, v)
				}
				body = strings.NewReader(data.Encode())
				contentType = "application/x-www-form-urlencoded; charset=utf-8"
			case ContentTypeMFD: // multipart/form-data
				bodyBuf := &bytes.Buffer{}
				writer := multipart.NewWriter(bodyBuf)
				for k, v := range params {
					if err := writer.WriteField(k, v); err != nil {
						return nil, err
					}
				}
				if err := writer.Close(); err != nil {
					return nil, err
				}
				body = bodyBuf
				contentType = writer.FormDataContentType()
			default: // application/json
				jsonStr, err := json.Marshal(params)
				if err != nil {
					return nil, err
				}
				body = bytes.NewBuffer(jsonStr)
				contentType = "application/json; charset=utf-8"
			}
		} else {
			// GET/DELETE 等无请求体的方法：将参数编码为查询字符串
			data := make(url.Values, len(params))
			for k, v := range params {
				data.Set(k, v)
			}
			if strings.Contains(urlText, "?") {
				urlText += "&" + data.Encode()
			} else {
				urlText += "?" + data.Encode()
			}
		}
	}
	// 为请求添加超时
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	req, err := http.NewRequestWithContext(ctx, method, urlText, body)
	if err != nil {
		cancel()
		return nil, err
	}
	if header != nil {
		for key, value := range header {
			req.Header.Add(key, value)
		}
	}
	if req.Header.Get("Content-Type") == "" && (method == http.MethodPost ||
		method == http.MethodPatch || method == http.MethodPut) {
		req.Header.Set("Content-Type", contentType)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", UserAgent)
	}

	// http.DefaultClient 内置 http.Transport，会维护可复用的 TCP 连接池
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	// 包装 Body，在读取完毕或关闭后自动取消 context，释放定时器资源
	resp.Body = &contextCancelingBody{
		ReadCloser: resp.Body,
		cancel:     cancel,
	}
	return resp, nil
}

// HttpReadBody 请求并读取返回内容为字节切片。
// method: 请求方法；urlText: 请求地址；contentType: 请求体类型；params: 请求参数；header: 请求头。
func HttpReadBody(method, urlText, contentType string, params, header map[string]string) ([]byte, error) {
	res, err := HttpRequest(method, urlText, contentType, params, header)
	if err != nil {
		return nil, err
	}
	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(res.Body)
	result, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// HttpReadBodyString 请求并读取返回内容为字符串。
// method: 请求方法；urlText: 请求地址；contentType: 请求体类型；params: 请求参数；header: 请求头。
func HttpReadBodyString(method, urlText, contentType string, params, header map[string]string) (string, error) {
	res, err := HttpRequest(method, urlText, contentType, params, header)
	if err != nil {
		return "", err
	}
	defer func(Body io.ReadCloser) {
		_ = Body.Close()
	}(res.Body)
	result, err := io.ReadAll(res.Body)
	if err != nil {
		return "", err
	}
	return string(result), nil
}

// HttpReadBodyJsonMap 请求并读取返回内容为 JSON map。
// method: 请求方法；urlText: 请求地址；contentType: 请求体类型；params: 请求参数；header: 请求头。
func HttpReadBodyJsonMap(method, urlText, contentType string, params, header map[string]string) (map[string]any, error) {
	res, err := HttpReadBody(method, urlText, contentType, params, header)
	if err != nil {
		return nil, err
	}
	var data map[string]any
	err = json.Unmarshal(res, &data)
	if err != nil {
		return nil, err
	}
	return data, nil
}
