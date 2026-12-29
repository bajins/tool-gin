package main

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Response 是返回给前端的统一结构体
type Response struct {
	Code    int    `json:"code"`    // 业务状态码
	Message string `json:"message"` // 提示信息
	Data    any    `json:"data"`    // 数据
}

// respondOK 发送成功响应。
// 参数 c 为 gin 请求上下文；message 为提示信息；data 为响应数据。
func respondOK(c *gin.Context, message string, data any) {
	c.JSON(http.StatusOK, Response{
		Code:    http.StatusOK,
		Message: message,
		Data:    data,
	})
}

// respondError 发送错误响应。
// 参数 c 为 gin 请求上下文；status 同时作为 HTTP 状态码与业务状态码；message 为提示信息。
func respondError(c *gin.Context, status int, message string) {
	c.JSON(status, Response{
		Code:    status,
		Message: message,
	})
}
