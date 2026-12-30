package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"tool-gin/html2pdf"
	"tool-gin/keygen"
	"tool-gin/nginxfmt"
	"tool-gin/ocr"
	"tool-gin/reptile"
	"tool-gin/utils"
	"tool-gin/webhook"
	"unicode/utf8"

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

	respondOK(c, localize(c, "获取系统信息成功", "System information retrieved"), data)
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
		respondError(c, http.StatusBadRequest, localize(c, "请选择公司", "Please select a company"))
		return
	}
	// Charles 只需公司名与用户名，不依赖产品和版本，先行分派
	if company == "charles" {
		getCharlesKey(c)
		return
	}
	if utils.IsStringEmpty(app) {
		respondError(c, http.StatusBadRequest, localize(c, "请选择产品", "Please select a product"))
		return
	}
	if utils.IsStringEmpty(version) {
		respondError(c, http.StatusBadRequest, localize(c, "请选择版本", "Please select a version"))
		return
	}
	switch company {
	case "netsarang":
		v, err := strconv.Atoi(version)
		if err != nil {
			respondError(c, http.StatusBadRequest, localize(c, "版本不正确", "Invalid version"))
			return
		}
		key, err := keygen.NetsarangKey(app, v)
		if err != nil {
			if errors.Is(err, keygen.ErrUnknownProduct) {
				respondError(c, http.StatusBadRequest, localize(c, "不支持的产品", "Unsupported product"))
				return
			}
			log.Println("生成 NetSarang 激活码失败:", err)
			respondError(c, http.StatusInternalServerError, localize(c, "生成激活码失败", "Failed to generate key"))
			return
		}
		respondOK(c, localize(c, "获取key成功", "Key generated successfully"), gin.H{"key": key})
	case "mobatek":
		getMobatekKey(c, version)
	case "torchsoft":
		count, err := strconv.Atoi(version)
		if err != nil {
			respondError(c, http.StatusBadRequest, localize(c, "许可证数量不正确", "Invalid license count"))
			return
		}
		code, err := keygen.RegistryWorkshopCode(count)
		if err != nil {
			if errors.Is(err, keygen.ErrInvalidLicenseCount) {
				respondError(c, http.StatusBadRequest, localize(c, "许可证数量不正确", "Invalid license count"))
				return
			}
			log.Println("生成 Registry Workshop 授权码失败:", err)
			respondError(c, http.StatusInternalServerError, localize(c, "生成激活码失败", "Failed to generate key"))
			return
		}
		respondOK(c, localize(c, "获取key成功", "Key generated successfully"), gin.H{"key": code})
	default:
		respondError(c, http.StatusBadRequest, localize(c, "请选择公司", "Please select a company"))
	}
}

// getMobatekKey 处理 MobaXterm 授权文件生成请求。
// c 为当前请求上下文，读取表单中的可选参数 licenseType、username、userNum；
// version 为已校验非空的版本字符串，支持 "21.0" 与无次版本号的 "21"。
// 参数非法返回 400，生成失败返回 500，成功以附件形式返回 Custom.mxtpro zip 字节。
func getMobatekKey(c *gin.Context, version string) {
	major, minor, err := parseMobaVersion(version)
	if err != nil {
		respondError(c, http.StatusBadRequest, localize(c, "版本不正确", "Invalid version"))
		return
	}
	// 缺省参数沿用旧默认，保持对仅传公司/产品/版本的调用方兼容
	opts := keygen.MobaLicenseOptions{
		Type:     keygen.MobaLicenseProfessional,
		UserName: "woytu",
		Count:    1,
		Major:    major,
		Minor:    minor,
	}
	// 用 GetPostForm 区分字段缺省与显式空值，显式空用户名交由 keygen 校验报错
	if licenseType, ok := c.GetPostForm("licenseType"); ok {
		v, err := strconv.Atoi(licenseType)
		if err != nil {
			respondError(c, http.StatusBadRequest, localize(c, "授权类型不正确", "Invalid license type"))
			return
		}
		opts.Type = keygen.MobaLicenseType(v)
	}
	if username, ok := c.GetPostForm("username"); ok {
		opts.UserName = username
	}
	if userNum, ok := c.GetPostForm("userNum"); ok {
		v, err := strconv.Atoi(userNum)
		if err != nil {
			respondError(c, http.StatusBadRequest, localize(c, "用户数不正确", "Invalid user count"))
			return
		}
		opts.Count = v
	}

	data, err := keygen.MobaXtermLicenseWithOptions(opts)
	if err != nil {
		switch {
		case errors.Is(err, keygen.ErrInvalidMobaLicenseType):
			respondError(c, http.StatusBadRequest, localize(c, "授权类型不正确", "Invalid license type"))
		case errors.Is(err, keygen.ErrInvalidMobaUserName):
			respondError(c, http.StatusBadRequest, localize(c, "用户名只能使用字母", "Username can only contain letters"))
		case errors.Is(err, keygen.ErrInvalidMobaUserCount):
			respondError(c, http.StatusBadRequest, localize(c, "用户数不正确", "Invalid user count"))
		case errors.Is(err, keygen.ErrInvalidMobaVersion):
			respondError(c, http.StatusBadRequest, localize(c, "版本不正确", "Invalid version"))
		default:
			log.Println("生成 MobaXterm 授权文件失败:", err)
			respondError(c, http.StatusInternalServerError, localize(c, "系统错误！", "Internal server error"))
		}
		return
	}
	// 直接在内存中返回 zip 字节，不落盘
	c.Header("Content-Disposition", `attachment; filename="Custom.mxtpro"`)
	c.Data(http.StatusOK, "application/octet-stream", data)
}

// getCharlesKey 处理 Charles 注册码生成请求。
// c 为当前请求上下文，读取表单字段 username；用户名为空返回 400，
// 生成失败返回 500，成功以 JSON 返回 18 位小写十六进制的 key。
func getCharlesKey(c *gin.Context) {
	username := c.PostForm("username")
	if utils.IsStringEmpty(username) {
		respondError(c, http.StatusBadRequest, localize(c, "请填写用户名", "Please enter a username"))
		return
	}
	key, err := keygen.CharlesKey(username)
	if err != nil {
		log.Println("生成 Charles 激活码失败:", err)
		respondError(c, http.StatusInternalServerError, localize(c, "生成激活码失败", "Failed to generate key"))
		return
	}
	respondOK(c, localize(c, "获取key成功", "Key generated successfully"), gin.H{"key": key})
}

// netsarangGetInfo 查询 NetSarang 产品下载地址，测试中可替换为离线桩函数。
var netsarangGetInfo = reptile.NetsarangGetInfo

// GetNetSarangDownloadUrl 获取NetSarang下载url
func GetNetSarangDownloadUrl(c *gin.Context) {
	// POST 获取的所有参数内容的类型都是 string
	app := c.PostForm("app")
	if utils.IsStringEmpty(app) {
		respondError(c, http.StatusBadRequest, localize(c, "请选择产品", "Please select a product"))
		return
	}
	version := c.PostForm("version")
	if utils.IsStringEmpty(version) {
		respondError(c, http.StatusBadRequest, localize(c, "请选择版本", "Please select a version"))
		return
	}
	url, err := netsarangGetInfo(c.Request.Context(), app)
	if err != nil {
		// 不支持的产品属于参数错误，其余上游或网络失败按服务端错误返回
		if errors.Is(err, reptile.ErrUnsupportedProduct) {
			respondError(c, http.StatusBadRequest, localize(c, "不支持的产品", "Unsupported product"))
			return
		}
		respondError(c, http.StatusInternalServerError, localize(c, "系统错误！", "Internal server error"))
		return
	}
	respondOK(c, localize(c, "获取"+app+"成功", "Retrieved "+app+" successfully"), map[string]string{"url": url})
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
		respondError(c, http.StatusBadRequest, localize(c, "请输入配置代码", "Please enter the configuration code"))
		return
	}
	respondOK(c, localize(c, "请求成功", "Success"), gin.H{"contents": nginxfmt.Format(code)})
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
		respondError(c, http.StatusInternalServerError, localize(c, "系统错误！", "Internal server error"))
		return
	}
	link, ok := result["download_link"].(string)
	if !ok || link == "" {
		respondError(c, http.StatusInternalServerError, localize(c, "系统错误！", "Internal server error"))
		return
	}
	// 上游返回的下载地址可能缺少协议（如 dn.navicat.com.cn/download/...），
	// 补齐 https 协议，避免浏览器按当前站点解析成相对路径
	if !strings.HasPrefix(link, "http://") && !strings.HasPrefix(link, "https://") {
		link = "https://" + strings.TrimPrefix(link, "//")
	}
	respondOK(c, localize(c, "获取下载地址成功", "Download URL retrieved"), map[string]string{"url": link})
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

// htmlToPDFConvert 转换 HTML 为 PDF，测试中可替换为离线桩函数。
var htmlToPDFConvert = html2pdf.Convert

const (
	// maxHTML2PDFBytes 限制上传文件或 API 请求体大小，避免超大输入耗尽内存。
	maxHTML2PDFBytes = 20 << 20
	// html2PDFFormOverhead 为 multipart 边界和其他表单字段预留的额外空间。
	html2PDFFormOverhead = 1 << 20
	// htmlToPDFTimeout 限制单次转换总耗时。
	htmlToPDFTimeout = 30 * time.Second
)

// html2PDFView 是 HTML to PDF 页面模板的渲染数据。
type html2PDFView struct {
	Error        string
	Converter    string
	PageSize     string
	Orientation  string
	MarginTop    string
	MarginBottom string
	MarginLeft   string
	MarginRight  string
}

// defaultHTML2PDFView 返回页面的默认表单值。
func defaultHTML2PDFView() html2PDFView {
	return html2PDFView{
		Converter:    html2pdf.EngineGopdfgo,
		PageSize:     "A4",
		Orientation:  "portrait",
		MarginTop:    "0",
		MarginBottom: "0",
		MarginLeft:   "0",
		MarginRight:  "0",
	}
}

// html2PDFFormView 读取已提交的表单字段，用于错误后回显。
// c 为当前请求上下文，表单值取自 POST 表单。
func html2PDFFormView(c *gin.Context) html2PDFView {
	return html2PDFView{
		Converter:    c.PostForm("converter"),
		PageSize:     c.PostForm("page_size"),
		Orientation:  c.PostForm("orientation"),
		MarginTop:    c.PostForm("margin_top"),
		MarginBottom: c.PostForm("margin_bottom"),
		MarginLeft:   c.PostForm("margin_left"),
		MarginRight:  c.PostForm("margin_right"),
	}
}

// renderHTML2PDFError 使用指定状态码重新渲染页面并显示错误提示。
// c 为请求上下文；status 为响应状态码；view 为回显的表单值；message 为错误提示。
func renderHTML2PDFError(c *gin.Context, status int, view html2PDFView, message string) {
	view.Error = message
	c.HTML(status, "html2pdf.html", view)
}

// html2PDFOptionMessage 把页面参数校验错误转换为面向用户的提示。
// c 为当前请求上下文，用于确定提示语言；err 为 html2pdf.ParseOptions 返回的错误。
func html2PDFOptionMessage(c *gin.Context, err error) string {
	switch {
	case errors.Is(err, html2pdf.ErrInvalidEngine):
		return localize(c, "转换引擎无效", "Invalid conversion engine")
	case errors.Is(err, html2pdf.ErrInvalidPageSize):
		return localize(c, "页面大小无效", "Invalid page size")
	case errors.Is(err, html2pdf.ErrInvalidOrientation):
		return localize(c, "页面方向无效", "Invalid page orientation")
	case errors.Is(err, html2pdf.ErrInvalidMargin):
		return localize(c, "边距必须是不小于 0 的数字", "Margins must be a number greater than or equal to 0")
	default:
		return localize(c, "页面参数无效", "Invalid page settings")
	}
}

// HTMLToPDFIndex 返回 HTML to PDF 页面。
// c 为请求上下文，渲染带默认表单值的页面。
func HTMLToPDFIndex(c *gin.Context) {
	c.HTML(http.StatusOK, "html2pdf.html", defaultHTML2PDFView())
}

// HTMLToPDF 处理上传 HTML 文件并转换为 PDF 的表单请求。
// c 为请求上下文，读取 multipart 表单并返回 PDF 或带错误提示的页面。
func HTMLToPDF(c *gin.Context) {
	view := html2PDFFormView(c)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxHTML2PDFBytes+html2PDFFormOverhead)

	fileHeader, err := c.FormFile("html_file")
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			renderHTML2PDFError(c, http.StatusRequestEntityTooLarge, view, localize(c, "上传内容过大，最大支持 20MB", "Upload is too large; maximum size is 20MB"))
			return
		}
		renderHTML2PDFError(c, http.StatusBadRequest, view, localize(c, "请选择要转换的 HTML 文件", "Please select an HTML file to convert"))
		return
	}
	if fileHeader.Size > maxHTML2PDFBytes {
		renderHTML2PDFError(c, http.StatusRequestEntityTooLarge, view, localize(c, "文件过大，最大支持 20MB", "File is too large; maximum size is 20MB"))
		return
	}
	if !strings.EqualFold(filepath.Ext(fileHeader.Filename), ".html") {
		renderHTML2PDFError(c, http.StatusBadRequest, view, localize(c, "文件类型无效，请上传 .html 文件", "Invalid file type; please upload an .html file"))
		return
	}
	opts, err := html2pdf.ParseOptions(
		c.PostForm("page_size"), c.PostForm("orientation"),
		c.PostForm("margin_top"), c.PostForm("margin_bottom"),
		c.PostForm("margin_left"), c.PostForm("margin_right"),
		c.PostForm("converter"),
	)
	if err != nil {
		renderHTML2PDFError(c, http.StatusBadRequest, view, html2PDFOptionMessage(c, err))
		return
	}

	f, err := fileHeader.Open()
	if err != nil {
		log.Println("读取上传文件失败:", err)
		renderHTML2PDFError(c, http.StatusInternalServerError, view, localize(c, "读取上传文件失败", "Failed to read the uploaded file"))
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxHTML2PDFBytes+1))
	if err != nil {
		log.Println("读取上传文件失败:", err)
		renderHTML2PDFError(c, http.StatusInternalServerError, view, localize(c, "读取上传文件失败", "Failed to read the uploaded file"))
		return
	}
	if len(data) > maxHTML2PDFBytes {
		renderHTML2PDFError(c, http.StatusRequestEntityTooLarge, view, localize(c, "文件过大，最大支持 20MB", "File is too large; maximum size is 20MB"))
		return
	}
	if !utf8.Valid(data) {
		renderHTML2PDFError(c, http.StatusBadRequest, view, localize(c, "HTML 文件必须是 UTF-8 编码", "The HTML file must be UTF-8 encoded"))
		return
	}
	if len(bytes.TrimSpace(data)) == 0 {
		renderHTML2PDFError(c, http.StatusBadRequest, view, localize(c, "HTML 文件内容为空", "The HTML file is empty"))
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), htmlToPDFTimeout)
	defer cancel()
	pdf, err := htmlToPDFConvert(ctx, string(data), opts)
	if err != nil {
		log.Println("HTML 转 PDF 失败:", err)
		renderHTML2PDFError(c, http.StatusInternalServerError, view, localize(c, "PDF 转换过程中发生错误", "An error occurred while converting to PDF"))
		return
	}
	c.Header("Content-Disposition", `attachment; filename="converted_document.pdf"`)
	c.Data(http.StatusOK, "application/pdf", pdf)
}

// ocrRecognize 识别图片文字，测试中可替换为离线桩函数。
var ocrRecognize = ocr.Recognize

const (
	// maxOCRUploadBytes 限制上传图片大小，避免超大输入耗尽内存。
	maxOCRUploadBytes = 20 << 20
	// ocrFormOverhead 为 multipart 边界和其他表单字段预留的额外空间。
	ocrFormOverhead = 1 << 20
)

// OCRIndex 返回 OCR 文字识别页面。
// c 为请求上下文，渲染静态页面模板。
func OCRIndex(c *gin.Context) {
	c.HTML(http.StatusOK, "ocr.html", gin.H{})
}

// MarkdownIndex 返回 Markdown 编辑器页面。
// c 为请求上下文，渲染静态页面模板。
func MarkdownIndex(c *gin.Context) {
	c.HTML(http.StatusOK, "markdown.html", gin.H{})
}

// OCR 处理上传图片并返回识别结果。
// c 为请求上下文，读取 multipart 字段 image，错误以 JSON 响应返回。
func OCR(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxOCRUploadBytes+ocrFormOverhead)

	fileHeader, err := c.FormFile("image")
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			respondError(c, http.StatusRequestEntityTooLarge, localize(c, "上传内容过大，最大支持 20MB", "Upload is too large; maximum size is 20MB"))
			return
		}
		respondError(c, http.StatusBadRequest, localize(c, "请选择要识别的图片", "Please select an image to recognize"))
		return
	}
	if fileHeader.Size > maxOCRUploadBytes {
		respondError(c, http.StatusRequestEntityTooLarge, localize(c, "图片过大，最大支持 20MB", "Image is too large; maximum size is 20MB"))
		return
	}

	f, err := fileHeader.Open()
	if err != nil {
		log.Println("读取上传图片失败:", err)
		respondError(c, http.StatusInternalServerError, localize(c, "读取上传图片失败", "Failed to read the uploaded image"))
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxOCRUploadBytes+1))
	if err != nil {
		log.Println("读取上传图片失败:", err)
		respondError(c, http.StatusInternalServerError, localize(c, "读取上传图片失败", "Failed to read the uploaded image"))
		return
	}
	if len(data) > maxOCRUploadBytes {
		respondError(c, http.StatusRequestEntityTooLarge, localize(c, "图片过大，最大支持 20MB", "Image is too large; maximum size is 20MB"))
		return
	}
	if len(data) == 0 {
		respondError(c, http.StatusBadRequest, localize(c, "图片内容为空", "The image is empty"))
		return
	}

	// engine 参数选择识别引擎，未提供时默认使用 PaddleOCR
	engine := c.PostForm("engine")
	if engine == "" {
		engine = ocr.EnginePaddle
	}
	result, err := ocrRecognize(c.Request.Context(), engine, data)
	if err != nil {
		// 客户端已断开时无需再写响应，避免产生无意义的写入错误
		if c.Request.Context().Err() != nil {
			return
		}
		respondOCRError(c, err)
		return
	}
	respondOK(c, localize(c, "识别成功", "Recognition successful"), result)
}

// respondOCRError 把识别错误映射为面向用户的响应，内部细节只写入日志。
// c 为请求上下文；err 为 ocrRecognize 返回的错误。
func respondOCRError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ocr.ErrInvalidImage):
		respondError(c, http.StatusBadRequest, localize(c, "图片格式无效，请上传 JPG、PNG、BMP 或 WEBP 图片", "Invalid image format; please upload a JPG, PNG, BMP, or WEBP image"))
	case errors.Is(err, ocr.ErrImageTooLarge):
		respondError(c, http.StatusBadRequest, localize(c, "图片尺寸过大", "Image dimensions are too large"))
	case errors.Is(err, ocr.ErrEmptyImage):
		respondError(c, http.StatusBadRequest, localize(c, "图片内容为空", "The image is empty"))
	case errors.Is(err, ocr.ErrUnsupportedEngine):
		respondError(c, http.StatusBadRequest, localize(c, "不支持的识别引擎", "Unsupported recognition engine"))
	case errors.Is(err, ocr.ErrUnsupportedPlatform):
		respondError(c, http.StatusNotImplemented, localize(c, "当前构建不包含 OCR 功能", "OCR is not available in this build"))
	case errors.Is(err, ocr.ErrNotReady):
		log.Println("OCR 模型未就绪:", err)
		respondError(c, http.StatusInternalServerError, localize(c, "OCR 模型未就绪，请检查 config/ocr 目录", "OCR models are not ready; please check the config/ocr directory"))
	default:
		log.Println("OCR 识别失败:", err)
		respondError(c, http.StatusInternalServerError, localize(c, "OCR 识别失败", "OCR recognition failed"))
	}
}

// webhookMaxBody 限制 webhook 请求体大小，超出时返回 413。
var webhookMaxBody int64 = 10 << 20

// webhookEnqueuer 抽象部署任务入队与关闭行为，测试中可替换为假实现。
type webhookEnqueuer interface {
	Enqueue(task webhook.Task) error
	Shutdown(ctx context.Context) error
}

// webhookTasks 是部署任务队列，任务日志写入工作目录下的 logs 目录。
var webhookTasks webhookEnqueuer = webhook.NewQueue("logs", nil, nil, webhook.Options{})

// webhookConfigs 保存当前生效的 webhook 配置快照，请求处理时按需重载，
// 重载失败沿用上一份快照继续服务。
var webhookConfigs = webhook.NewStore()

// Webhook 处理受支持平台的 push webhook 并投递部署任务。
// c 为当前请求上下文，按以下顺序校验并响应：
// 请求体读取失败返回 400，超过 webhookMaxBody 返回 413；
// 载荷解析失败、事件不是 push、平台无法识别均返回 400；
// 配置重载失败时沿用上一份快照，从未成功加载过配置时记录日志并返回 500；
// 推送仓库未配置或平台与仓库配置不匹配返回 404；签名校验失败返回 401；
// 全部通过后将任务入队并返回成功。
func Webhook(c *gin.Context) {
	// 限制请求体上限，防止超大载荷耗尽内存。
	// 必须先读体再识别平台：Azure DevOps 等平台没有事件头，平台识别依赖载荷内容。
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, webhookMaxBody)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			respondError(c, http.StatusRequestEntityTooLarge, localize(c, "请求体过大", "Request body is too large"))
			return
		}
		respondError(c, http.StatusBadRequest, localize(c, "读取请求体失败", "Failed to read request body"))
		return
	}
	event, err := webhook.ParsePush(c.Request.Header, c.Request.Header.Get("Content-Type"), body)
	if err != nil {
		switch {
		case errors.Is(err, webhook.ErrNotPush):
			respondError(c, http.StatusBadRequest, localize(c, "不支持的事件类型", "Unsupported event type"))
		case errors.Is(err, webhook.ErrUnknownProvider):
			respondError(c, http.StatusBadRequest, localize(c, "不支持的 webhook 平台", "Unsupported webhook platform"))
		default:
			respondError(c, http.StatusBadRequest, localize(c, "载荷解析失败", "Failed to parse payload"))
		}
		return
	}
	reloadErr := webhookConfigs.Reload(*webhookConfigPath)
	if reloadErr != nil {
		if _, ok := webhookConfigs.Get(); ok {
			log.Println("重载 webhook 配置失败，沿用上一份快照:", reloadErr)
		}
	}
	cfg, ok := webhookConfigs.Get()
	if !ok {
		log.Println("加载 webhook 配置失败:", reloadErr)
		respondError(c, http.StatusInternalServerError, localize(c, "加载 webhook 配置失败", "Failed to load webhook configuration"))
		return
	}
	repoConf, ok := cfg.Repositories[event.Repo]
	if !ok {
		respondError(c, http.StatusNotFound, localize(c, "仓库未配置", "Repository is not configured"))
		return
	}
	// 配置限定的平台与识别结果不一致时按仓库未配置处理，不泄露配置细节，仅记录日志便于排查。
	if repoConf.Provider != "" && repoConf.Provider != string(event.Provider) {
		log.Println("webhook 平台与配置不匹配:", event.Repo, "配置:", repoConf.Provider, "识别:", event.Provider)
		respondError(c, http.StatusNotFound, localize(c, "仓库未配置", "Repository is not configured"))
		return
	}
	if !webhook.VerifySignature(event.Provider, c.Request.Header, body, repoConf, time.Now()) {
		respondError(c, http.StatusUnauthorized, localize(c, "签名校验失败", "Signature verification failed"))
		return
	}
	if err := webhookTasks.Enqueue(webhook.Task{Repo: event.Repo, Logfile: repoConf.Logfile, Commands: repoConf.Commands}); err != nil {
		if errors.Is(err, webhook.ErrQueueFull) {
			respondError(c, http.StatusTooManyRequests, localize(c, "部署队列已满，请稍后重试", "Deploy queue is full; please retry later"))
		} else {
			respondError(c, http.StatusServiceUnavailable, localize(c, "服务正在关闭，暂不接收部署任务", "Service is shutting down; deployment tasks are not accepted"))
		}
		return
	}
	respondOK(c, localize(c, "已接收部署任务", "Deployment task queued"), nil)
}
