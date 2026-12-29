package mailtm

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// Message 表示 mail.tm 中的一封邮件。
type Message struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
	Intro   string `json:"intro"`
	Text    string `json:"text"`
}

// WaitMessage 记录当前最新邮件 ID，随后按 pollInterval 轮询，发现新邮件后返回其详情。
// ctx 控制等待时长；到期或被取消时返回 ctx.Err()。
func (a *Account) WaitMessage(ctx context.Context) (Message, error) {
	lastID, err := a.latestMessageID(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return Message{}, ctx.Err()
		}
		return Message{}, err
	}
	ticker := time.NewTicker(a.client.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return Message{}, ctx.Err()
		case <-ticker.C:
			id, err := a.latestMessageID(ctx)
			if err != nil {
				// ctx 结束时优先返回 ctx.Err()，便于调用方用 errors.Is 判断超时/取消
				if ctx.Err() != nil {
					return Message{}, ctx.Err()
				}
				// 账号失效错误需要向上传递，以便上层重建账号
				if IsAccountInvalid(err) {
					return Message{}, err
				}
				// 其余临时错误（网络波动等）继续轮询
				continue
			}
			if id == "" || id == lastID {
				continue
			}
			message, err := a.getMessage(ctx, id)
			if err != nil {
				if ctx.Err() != nil {
					return Message{}, ctx.Err()
				}
				return Message{}, err
			}
			return message, nil
		}
	}
}

// latestMessageID 查询第一页邮件列表并返回最新一封的 ID，列表为空时返回空字符串。
// ctx 控制请求生命周期。
func (a *Account) latestMessageID(ctx context.Context) (string, error) {
	_, data, err := a.client.do(ctx, http.MethodGet, pathMessages+"?page=1", nil, a.bearer)
	if err != nil {
		return "", err
	}
	var list struct {
		Member []struct {
			ID string `json:"id"`
		} `json:"hydra:member"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return "", err
	}
	if len(list.Member) == 0 {
		return "", nil
	}
	return list.Member[0].ID, nil
}

// getMessage 按 ID 获取邮件详情。
// ctx 控制请求生命周期，id 为邮件 ID。
func (a *Account) getMessage(ctx context.Context, id string) (Message, error) {
	_, data, err := a.client.do(ctx, http.MethodGet, pathMessages+"/"+id, nil, a.bearer)
	if err != nil {
		return Message{}, err
	}
	var msg Message
	if err := json.Unmarshal(data, &msg); err != nil {
		return Message{}, err
	}
	return msg, nil
}
