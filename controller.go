package main

import (
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"tool-gin/keygen"
	"tool-gin/nginxfmt"
	"tool-gin/reptile"
	"tool-gin/utils"

	"github.com/gin-gonic/gin"
)

// WebRoot 首页
func WebRoot(c *gin.Context) {
	// 301重定向
	//c.Redirect(http.StatusMovedPermanently, "/static")
	// 返回HTML页面
	//c.HTML(http.StatusOK, "index.html", nil)
	c.HTML(http.StatusOK, "index.html", gin.H{})
}

// SystemInfo 获取系统信息
func SystemInfo(c *gin.Context) {
	data := make(map[string]any, 0)
	data["Version"] = utils.ToUpper(runtime.Version())
	data["cpu"] = runtime.NumCPU()
	memStatus := runtime.MemStats{}
	// 查看内存申请和分配统计信息
	runtime.ReadMemStats(&memStatus)
	// 申请的内存
	data["Mallocs"] = memStatus.Mallocs
	// 释放的内存次数
	data["Frees"] = memStatus.Frees
	// 获取当前函数或者上层函数的标识号、文件名、调用方法在当前文件中的行号
	//pc,file,line,ok := runtime.Caller(0)
	// 获取当前进程执行的cgo调用次数
	data["NumCgoCall"] = runtime.NumCgoCall()
	// 获取当前存在的go协程数
	data["NumGoroutine"] = runtime.NumGoroutine()

	respondOK(c, "获取系统信息成功", data)
}

// parseMobaVersion 解析 MobaXterm 版本号（形如 "21.0"）。
// version 为版本字符串；主版本号必填整数，缺少次版本号时视为 0，任一为负数均返回错误。
func parseMobaVersion(version string) (int, int, error) {
	parts := strings.SplitN(version, ".", 2)
	major, err := strconv.Atoi(parts[0])
	if err != nil || major < 0 {
		return 0, 0, fmt.Errorf("invalid major version: %q", version)
	}
	if len(parts) == 1 {
		return major, 0, nil
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil || minor < 0 {
		return 0, 0, fmt.Errorf("invalid minor version: %q", version)
	}
	return major, minor, nil
}

// GetKey 获取key
func GetKey(c *gin.Context) {
	// POST 获取的所有参数内容的类型都是 string
	company := c.PostForm("company")
	app := c.PostForm("app")
	version := c.PostForm("version")
	if utils.IsStringEmpty(company) {
		respondError(c, http.StatusBadRequest, "请选择公司")
		return
	}
	if utils.IsStringEmpty(app) {
		respondError(c, http.StatusBadRequest, "请选择产品")
		return
	}
	if utils.IsStringEmpty(version) {
		respondError(c, http.StatusBadRequest, "请选择版本")
		return
	}
	switch company {
	case "netsarang":
		v, err := strconv.Atoi(version)
		if err != nil {
			respondError(c, http.StatusBadRequest, "版本不正确")
			return
		}
		key, err := keygen.NetsarangKey(app, v)
		if err != nil {
			respondError(c, http.StatusBadRequest, err.Error())
			return
		}
		respondOK(c, "获取key成功", gin.H{"key": key})
	case "mobatek":
		major, minor, err := parseMobaVersion(version)
		if err != nil {
			respondError(c, http.StatusBadRequest, "版本不正确")
			return
		}
		data, err := keygen.MobaXtermLicense(major, minor)
		if err != nil {
			respondError(c, http.StatusInternalServerError, "系统错误！")
			return
		}
		// 直接在内存中返回 zip 字节，不落盘
		c.Header("Content-Disposition", `attachment; filename="Custom.mxtpro"`)
		c.Data(http.StatusOK, "application/octet-stream", data)
	case "torchsoft":
		count, err := strconv.Atoi(version)
		if err != nil {
			respondError(c, http.StatusBadRequest, "许可证数量不正确")
			return
		}
		code, err := keygen.RegistryWorkshopCode(count)
		if err != nil {
			respondError(c, http.StatusBadRequest, err.Error())
			return
		}
		respondOK(c, "获取key成功", gin.H{"key": code})
	default:
		respondError(c, http.StatusBadRequest, "请选择公司")
	}
}

// netsarangGetInfo 查询 NetSarang 产品下载地址，测试中可替换为离线桩函数。
var netsarangGetInfo = reptile.NetsarangGetInfo

// GetNetSarangDownloadUrl 获取NetSarang下载url
func GetNetSarangDownloadUrl(c *gin.Context) {
	// POST 获取的所有参数内容的类型都是 string
	app := c.PostForm("app")
	if utils.IsStringEmpty(app) {
		respondError(c, http.StatusBadRequest, "请选择产品")
		return
	}
	version := c.PostForm("version")
	if utils.IsStringEmpty(version) {
		respondError(c, http.StatusBadRequest, "请选择版本")
		return
	}
	url, err := netsarangGetInfo(c.Request.Context(), app)
	if err != nil {
		// 不支持的产品属于参数错误，其余上游或网络失败按服务端错误返回
		if errors.Is(err, reptile.ErrUnsupportedProduct) {
			respondError(c, http.StatusBadRequest, err.Error())
			return
		}
		respondError(c, http.StatusInternalServerError, "系统错误！")
		return
	}
	respondOK(c, "获取"+app+"成功", map[string]string{"url": url})
}

// NginxFormatIndex NGINX格式化代码页面
func NginxFormatIndex(c *gin.Context) {
	// 301重定向
	//c.Redirect(http.StatusMovedPermanently, "/static")
	// 返回HTML页面
	//c.HTML(http.StatusOK, "index.html", nil)
	c.HTML(http.StatusOK, "nginx-format.html", gin.H{})
}

// NginxFormat 格式化nginx配置代码
func NginxFormat(c *gin.Context) {
	// POST 获取的所有参数内容的类型都是 string
	code := c.PostForm("code")
	if utils.IsStringEmpty(code) {
		respondError(c, http.StatusBadRequest, "请输入配置代码")
		return
	}
	respondOK(c, "请求成功", gin.H{"contents": nginxfmt.Format(code)})
}

// navicatDownloadURL 是 Navicat 官方下载地址接口，测试中可替换为本地服务地址。
var navicatDownloadURL = "https://www.navicat.com.cn/includes/Navicat/direct_download.php"

// GetNavicatDownloadUrl 获取navicat下载地址
func GetNavicatDownloadUrl(c *gin.Context) {
	location, isExist := c.GetQuery("location")
	if location == "" || !isExist {
		location = c.DefaultPostForm("location", "1")
	}
	product, isExist := c.GetQuery("product")
	if product == "" || !isExist {
		product = c.DefaultPostForm("product", "navicat_premium_cs_x64.exe")
	}

	// POST 获取的所有参数内容的类型都是 string
	params := map[string]string{
		"product":    product,
		"location":   location,
		"support":    "",
		"linux_dist": "",
	}
	result, err := utils.HttpReadBodyJsonMap(http.MethodPost, navicatDownloadURL, utils.ContentTypeAXWFU, params, nil)

	if result == nil || err != nil {
		respondError(c, http.StatusInternalServerError, "系统错误！")
		return
	}
	link, ok := result["download_link"].(string)
	if !ok || link == "" {
		respondError(c, http.StatusInternalServerError, "系统错误！")
		return
	}
	respondOK(c, "获取下载地址成功", map[string]string{"url": link})
}

// svpGetAll 查询聚合后的 SVP 内容，测试中可替换为离线桩函数。
var svpGetAll = reptile.GetSvpAll

// GetSvp 获取聚合后的 SVP 内容。
func GetSvp(c *gin.Context) {
	out, err := svpGetAll(c.Request.Context())
	if err != nil {
		// 客户端已断开时无需再写响应，避免产生无意义的写入错误
		if c.Request.Context().Err() != nil {
			return
		}
		c.String(http.StatusInternalServerError, err.Error())
		return
	}
	c.String(http.StatusOK, out)
}
