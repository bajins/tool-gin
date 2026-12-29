package tempmail

/**
 * account.go 负责创建 temp-mail.io 临时邮箱并返回可用的 Account。
 */

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// Account 表示一个 temp-mail.io 临时邮箱账号。
type Account struct {
	client  *Client
	address string
}

// Address 返回邮箱地址。
func (a *Account) Address() string {
	return a.address
}

// NewAccount 创建一个新的临时邮箱账号。
// ctx 控制创建请求的生命周期。
func (c *Client) NewAccount(ctx context.Context) (*Account, error) {
	payload := map[string]int{
		"min_name_length": 10,
		"max_name_length": 10,
	}
	data, err := c.do(ctx, http.MethodPost, pathEmailNew, payload)
	if err != nil {
		return nil, err
	}
	var created struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal(data, &created); err != nil {
		return nil, err
	}
	if created.Email == "" {
		return nil, errors.New("tempmail: empty email")
	}
	return &Account{
		client:  c,
		address: created.Email,
	}, nil
}
