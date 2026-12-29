// i18n.go 提供请求语言解析与中英文提示文案选择。
//
// 语言判定优先级：X-Lang 请求头 > 查询/表单参数 lang > Accept-Language > 默认中文。
// 仅识别 zh 与 en 两种语言，其余值忽略并继续向后回退。
package main

import (
	"strings"

	"github.com/gin-gonic/gin"
)

// normalizeLang 从语言标记（可含子标签或逗号分隔列表）中提取首个受支持的语言。
// raw 为原始语言字符串，如 "en"、"zh-CN"、"en-US,en;q=0.9"；
// 返回 "zh"、"en"，无法识别时返回空串。
func normalizeLang(raw string) string {
	for _, part := range strings.Split(raw, ",") {
		part = strings.ToLower(strings.TrimSpace(part))
		if i := strings.IndexByte(part, ';'); i >= 0 {
			part = strings.TrimSpace(part[:i])
		}
		switch {
		case strings.HasPrefix(part, "zh"):
			return "zh"
		case strings.HasPrefix(part, "en"):
			return "en"
		}
	}
	return ""
}

// requestLang 解析当前请求期望的界面语言。
// c 为当前请求上下文；返回 "zh" 或 "en"，默认 "zh"。
func requestLang(c *gin.Context) string {
	if lang := normalizeLang(c.GetHeader("X-Lang")); lang != "" {
		return lang
	}
	if lang := normalizeLang(c.Query("lang")); lang != "" {
		return lang
	}
	// 仅对表单请求读取 lang 字段，避免读取原始 HTML 等非表单请求体
	ct := c.ContentType()
	if ct == "application/x-www-form-urlencoded" || ct == "multipart/form-data" {
		if lang := normalizeLang(c.PostForm("lang")); lang != "" {
			return lang
		}
	}
	if lang := normalizeLang(c.GetHeader("Accept-Language")); lang != "" {
		return lang
	}
	return "zh"
}

// localize 按请求语言返回对应文案。
// c 为当前请求上下文；zh 为中文文案；en 为英文文案。
func localize(c *gin.Context, zh, en string) string {
	if requestLang(c) == "en" {
		return en
	}
	return zh
}
