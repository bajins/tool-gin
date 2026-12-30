package main

import (
	"context"
	"embed"
	"flag"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"tool-gin/ocr"
	"tool-gin/reptile"

	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
)

// 内嵌资源目录指令
//
//go:embed static
var local embed.FS

type embedFileSystem struct {
	http.FileSystem
}

// Exists 检查给定路径的文件或目录是否存在。
// 该方法通过尝试打开文件来判断路径是否存在，如果能够成功打开，则认为路径存在。
// 此方法适用于嵌入式文件系统，允许程序检查资源是否可用。
// 参数:
//
//	prefix: 资源的前缀，用于区分不同的文件系统或资源集。
//	path: 要检查的文件或目录的路径。
//
// 返回值:
//
//	bool: 如果文件或目录存在，则返回true；否则返回false。
//
// 注意:
//   - 此方法依赖于e.Open方法来实际检查路径。
//   - 不存在的路径将返回false，而实际上可能是因为其他原因（如权限问题）导致的打开失败。
func (e embedFileSystem) Exists(prefix, path string) bool {
	_, err := e.Open(path)
	if err != nil {
		return false
	}
	return true
}

// EmbedFolder embed.FS转换为http.FileSystem https://github.com/gin-contrib/static/issues/19
func EmbedFolder(fsEmbed embed.FS, targetPath string) static.ServeFileSystem {
	//http.FS(os.DirFS(targetPath))
	fsys, err := fs.Sub(fsEmbed, targetPath) // 获取目录下的文件
	if err != nil {
		panic(err)
	}
	return embedFileSystem{
		FileSystem: http.FS(fsys),
	}
}

// FilterNoCache 禁止浏览器页面缓存
func FilterNoCache(c *gin.Context) {
	c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
	c.Header("Pragma", "no-cache")
	c.Header("Expires", "0")
	// 继续访问下一个中间件
	c.Next()
}

// webhookConfigPath 是 webhook 配置文件路径，注册在全局 flag 集，
// 随 Port() 中的 flag.Parse() 一并解析。
var webhookConfigPath = flag.String("webhook-config", "config/webhook.json", "webhook 配置文件路径")

// Port 获取传入参数的端口，如果没传默认值为8000
func Port() (port string) {
	flag.StringVar(&port, "p", "8000", "默认端口:8000")
	flag.Parse()
	return ":" + port

	//if len(os.Args[1:]) == 0 {
	//	return ":8000"
	//}
	//return ":" + os.Args[1]
}

// newRouter 创建 gin 引擎并注册中间件、模板与全部路由
func newRouter() *gin.Engine {
	router := gin.Default()
	router.Use(FilterNoCache)
	// 禁用代理信任，直接使用 Request.RemoteAddr 作为客户端 IP，忽略所有代理头部
	if err := router.SetTrustedProxies(nil); err != nil {
		log.Println(err)
	}

	// 在go:embed下必须指定模板路径
	t := template.Must(template.ParseFS(local, "static/html/*.html"))
	router.SetHTMLTemplate(t)

	// 注册接口
	router.GET("/", WebRoot)
	router.POST("/getKey", GetKey)
	router.POST("/SystemInfo", SystemInfo)
	router.POST("/getXshellUrl", GetNetSarangDownloadUrl)
	router.GET("/nginx-format", NginxFormatIndex)
	router.POST("/nginx-format", NginxFormat)
	router.GET("/html2pdf", HTMLToPDFIndex)
	router.POST("/html2pdf", HTMLToPDF)
	router.GET("/ocr", OCRIndex)
	router.POST("/ocr", OCR)
	router.GET("/markdown", MarkdownIndex)
	router.Any("/navicat", GetNavicatDownloadUrl)
	router.GET("/svp", GetSvp)
	router.GET("/svp/:id", GetSvp)
	router.POST("/webhook", Webhook)
	router.StaticFS("/static", EmbedFolder(local, "static"))
	return router
}

// 配置gin（路由、中间件）并监听运行
func run() {
	ctx := context.Background()
	reptile.StartSvpTasks(ctx)
	reptile.StartNetsarangTasks(ctx)
	// 启动时补齐缺失的 OCR 模型与动态库（PaddleOCR / DdddOCR），失败不阻止服务启动
	if err := ocr.EnsureAssets(ctx); err != nil {
		log.Println("OCR 模型准备失败:", err)
	}

	router := newRouter()
	if err := router.Run(Port()); err != nil {
		log.Fatal(err)
	}
}
