package mailtm

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

const (
	// randomCharset 是随机用户名与密码的字符集。
	randomCharset = "abcdefghijklmnopqrstuvwxyz0123456789"
	// credentialLength 是随机用户名与密码的长度。
	credentialLength = 16
)

// Account 表示一个 mail.tm 临时邮箱账号。
type Account struct {
	client  *Client
	address string
	bearer  string
}

// Address 返回邮箱地址。
func (a *Account) Address() string {
	return a.address
}

// NewAccount 获取可用域名并注册新账号，再换取访问令牌。
// ctx 控制整个注册流程的生命周期。
func (c *Client) NewAccount(ctx context.Context) (*Account, error) {
	_, data, err := c.do(ctx, http.MethodGet, pathDomains, nil, "")
	if err != nil {
		return nil, err
	}
	var domains struct {
		Member []struct {
			Domain string `json:"domain"`
		} `json:"hydra:member"`
	}
	if err := json.Unmarshal(data, &domains); err != nil {
		return nil, err
	}
	if len(domains.Member) == 0 || domains.Member[0].Domain == "" {
		return nil, errors.New("mailtm: no domains available")
	}
	address := randomString(credentialLength) + "@" + domains.Member[0].Domain
	password := randomString(credentialLength)
	status, _, err := c.do(ctx, http.MethodPost, pathAccounts, map[string]string{
		"address":  address,
		"password": password,
	}, "")
	if err != nil {
		return nil, err
	}
	if status != http.StatusCreated {
		return nil, fmt.Errorf("mailtm: create account status %d", status)
	}
	var token struct {
		Token string `json:"token"`
	}
	_, data, err = c.do(ctx, http.MethodPost, pathToken, map[string]string{
		"address":  address,
		"password": password,
	}, "")
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &token); err != nil {
		return nil, err
	}
	if token.Token == "" {
		return nil, errors.New("mailtm: empty token")
	}
	return &Account{
		client:  c,
		address: address,
		bearer:  token.Token,
	}, nil
}

// randomString 使用密码学安全随机数生成指定长度的字母数字串。
// length 为返回字符串的长度。
func randomString(length int) string {
	buf := make([]byte, length)
	// crypto/rand.Read 不会返回错误，失败时会直接 panic
	_, _ = cryptorand.Read(buf)
	for i, b := range buf {
		buf[i] = randomCharset[int(b)%len(randomCharset)]
	}
	return string(buf)
}
