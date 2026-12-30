package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	"tool-gin/ocr"
	"tool-gin/reptile"
	"tool-gin/webhook"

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

// webhookTimeout 是 webhook 单条部署命令的超时时间，注册在全局 flag 集，
// 随 Port() 中的 flag.Parse() 一并解析。
var webhookTimeout = flag.Duration("webhook-timeout", 10*time.Minute, "webhook 单条部署命令超时时间")

const (
	// readHeaderTimeout 限制读取请求头的时长，防止慢速请求头攻击；
	// 不设置读写超时，避免中断 OCR/PDF 等长耗时请求。
	readHeaderTimeout = 10 * time.Second
	// shutdownTimeout 是优雅退出时 HTTP 服务与部署任务共享的总预算。
	shutdownTimeout = 30 * time.Second
)

// newHTTPServer 创建 HTTP 服务器，仅设置 ReadHeaderTimeout。
// addr 为监听地址；handler 为根路由。
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: readHeaderTimeout}
}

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

// 配置gin（路由、中间件）并监听运行，收到中断信号后优雅退出
func run() {
	addr := Port() // 解析 flag，必须在读取 webhookTimeout 之前
	if *webhookTimeout <= 0 {
		log.Fatalf("启动参数无效: -webhook-timeout 必须 > 0（当前 %s）", *webhookTimeout)
	}
	webhookTasks = webhook.NewQueue("logs", nil, nil, webhook.Options{CommandTimeout: *webhookTimeout})
	// 启动时先加载一次配置，仅用于日志提示；失败不阻止启动，收到请求时会重试
	if err := webhookConfigs.Reload(*webhookConfigPath); err != nil {
		log.Println("加载 webhook 配置失败（收到请求时会重试）:", err)
	} else if cfg, ok := webhookConfigs.Get(); ok {
		log.Println("webhook 已加载仓库:", cfg.RepoNames())
	}

	ctx := context.Background()
	reptile.StartSvpTasks(ctx)
	reptile.StartNetsarangTasks(ctx)
	// 启动时补齐缺失的 OCR 模型与动态库（PaddleOCR / DdddOCR），失败不阻止服务启动
	if err := ocr.EnsureAssets(ctx); err != nil {
		log.Println("OCR 模型准备失败:", err)
	}

	srv := newHTTPServer(addr, newRouter())
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	log.Printf("service starting... %s", addr)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	case sig := <-sigCh:
		log.Printf("收到信号 %s，开始优雅退出", sig)
		// 停止接收信号：之后的第二次信号回退到默认处置，直接终止进程
		signal.Stop(sigCh)
		// HTTP 服务与部署任务共享同一份关闭预算
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Println("HTTP 服务关闭超时:", err)
		}
		if err := webhookTasks.Shutdown(shutdownCtx); err != nil {
			log.Println("部署任务未在期限内完成:", err)
		}
	}
}
