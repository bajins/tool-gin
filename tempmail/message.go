package tempmail

/**
 * message.go 负责轮询 temp-mail.io 收件箱并返回新到达的邮件。
 */

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Message 表示 temp-mail.io 中的一封邮件。
type Message struct {
	ID      string `json:"id"`
	From    string `json:"from"`
	Subject string `json:"subject"`
	Text    string `json:"body_text"`
}

// WaitMessage 记录当前收件箱已有邮件 ID，随后按 pollInterval 轮询，发现新邮件后返回。
// ctx 控制等待时长；到期或被取消时返回包含上下文错误与最近轮询错误的错误。
func (a *Account) WaitMessage(ctx context.Context) (Message, error) {
	existing, err := a.listMessages(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return Message{}, waitError(ctx.Err(), err)
		}
		return Message{}, err
	}
	known := make(map[string]struct{}, len(existing))
	for _, msg := range existing {
		known[msg.ID] = struct{}{}
	}
	ticker := time.NewTicker(a.client.pollInterval)
	defer ticker.Stop()
	// lastErr 记录最近一次非致命轮询错误，超时时随上下文错误一并返回
	var lastErr error
	for {
		select {
		case <-ctx.Done():
			return Message{}, waitError(ctx.Err(), lastErr)
		case <-ticker.C:
			messages, err := a.listMessages(ctx)
			if err != nil {
				// ctx 结束时优先返回 ctx.Err()，便于调用方用 errors.Is 判断超时/取消
				if ctx.Err() != nil {
					return Message{}, waitError(ctx.Err(), err)
				}
				// 账号失效错误需要向上传递，以便上层重建账号
				if IsAccountInvalid(err) {
					return Message{}, err
				}
				// 其余临时错误（网络波动等）继续轮询
				lastErr = err
				continue
			}
			lastErr = nil
			for _, msg := range messages {
				if _, ok := known[msg.ID]; !ok {
					return msg, nil
				}
			}
		}
	}
}

// waitError 合并等待被取消/超时的上下文错误与最近一次轮询错误，
// 保留 errors.Is 对上下文错误的判断能力，同时避免真实上游错误被吞掉。
// waitErr 为 ctx.Err() 产生的错误；lastErr 为最近一次轮询错误，可为 nil。
func waitError(waitErr, lastErr error) error {
	if lastErr == nil {
		return waitErr
	}
	return fmt.Errorf("%w（最后一次轮询错误: %w）", waitErr, lastErr)
}

// listMessages 查询收件箱邮件列表。
// ctx 控制请求生命周期。
func (a *Account) listMessages(ctx context.Context) ([]Message, error) {
	data, err := a.client.do(ctx, http.MethodGet, "/v3/email/"+a.address+"/messages", nil)
	if err != nil {
		return nil, err
	}
	var messages []Message
	if err := json.Unmarshal(data, &messages); err != nil {
		return nil, err
	}
	return messages, nil
}
