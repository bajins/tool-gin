package reptile

/**
 * svp.go 负责聚合多个公开来源的免费代理订阅内容：
 * 每个来源独立抓取，成功结果按来源保留；聚合并按行去重后以 base64 返回，
 * 结果在内存中按 TTL 缓存，同一时间只允许一个刷新任务执行。
 */

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"tool-gin/utils"

	"github.com/go-resty/resty/v2"
)

var (
	urlRegex = regexp.MustCompile(`(?:(?:https?|ftp)://)?(?:(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,63}|\[(?:[0-9a-fA-F]{1,4}:){7}[0-9a-fA-F]{1,4}|(?:[0-9a-fA-F]{1,4}:){1,7}:|::|localhost|\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})(?::\d+)?(?:[/?#]\S*)?`)
	// 匹配协议开头的正则
	schemeReg = regexp.MustCompile(`(?i)(http|https|socks|socks5|v2rayn|hy2|hysteria2\+realm|hysteria2\+realm\+http|naive\+https|naive\+quic|socks4|vmess|ssr|ss|vless|trojan|hysteria2|tuic|wireguard|anytls|naive)://\S+`)

	// smTime 各来源上次见到的"最后更新时间"
	smTime sync.Map

	// vnVersion 懒加载的 v2rayN 版本号，作为请求 UA 使用
	vnVersion atomic.Value
	// vnVersionOnce 保证 vnVersion 只加载一次
	vnVersionOnce sync.Once
)

var (
	// ErrNoContent 表示所有来源都没有可用内容
	ErrNoContent = errors.New("没有获取到内容")
)

// svpRefreshTimeout 是单次后台刷新的总超时时间，覆盖多来源并发抓取与浏览器兜底。
const svpRefreshTimeout = 2 * time.Minute

// userAgent 返回用于请求的 UA：首次调用时请求 GitHub 获取 v2rayN 最新版本号，
// 请求超时或失败时回退到 utils.UserAgent。
func userAgent() string {
	vnVersionOnce.Do(func() {
		ua := utils.UserAgent
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		response, err := resty.New().R().SetContext(ctx).
			Get("https://api.github.com/repos/2dust/v2rayN/releases/latest")
		if err != nil {
			log.Println(err)
		} else if response.StatusCode() == http.StatusOK {
			var data map[string]any
			if err := json.Unmarshal(response.Body(), &data); err != nil {
				log.Println(err)
			} else if tag, ok := data["tag_name"].(string); ok {
				ua = "v2rayN/" + tag
			}
		}
		vnVersion.Store(ua)
	})
	return vnVersion.Load().(string)
}

// Source 表示一个 SVP 内容来源。
type Source struct {
	// Name 是来源名称，同时作为该来源结果缓存的键
	Name string
	// Fetch 抓取该来源的内容并返回按行分隔的文本
	Fetch func(context.Context) (string, error)
	// KeepAlive 可选，用于定期维持该来源的会话或 Cookie
	KeepAlive func(context.Context) error
}

// Aggregator 并发聚合多个来源的内容，按来源顺序合并去重并按 TTL 缓存结果。
type Aggregator struct {
	ttl     time.Duration
	sources []Source

	mu          sync.Mutex
	cache       string
	cachedAt    time.Time
	refreshing  bool
	refreshDone chan struct{}
	results     map[string]string
}

// NewAggregator 创建聚合器实例。
//
// ttl 为聚合结果缓存有效期；sources 为按合并顺序注册的来源列表。
func NewAggregator(ttl time.Duration, sources ...Source) *Aggregator {
	return &Aggregator{
		ttl:     ttl,
		sources: append([]Source(nil), sources...),
		results: make(map[string]string, len(sources)),
	}
}

// Get 返回聚合后经 base64 编码的内容。
//
// 缓存有效时直接返回；缓存过期但仍有旧值时立即返回旧值并后台刷新；
// 刷新进行中且没有缓存时等待同一次刷新完成。刷新使用独立的后台 ctx 与总超时，
// 请求 ctx 仅取消等待，不中断共享刷新。
func (a *Aggregator) Get(ctx context.Context) (string, error) {
	a.mu.Lock()
	if a.cache != "" && time.Since(a.cachedAt) < a.ttl {
		cached := a.cache
		a.mu.Unlock()
		return cached, nil
	}
	if a.refreshing {
		cached := a.cache
		done := a.refreshDone
		a.mu.Unlock()
		if cached != "" {
			return cached, nil
		}
		return a.waitRefresh(ctx, done)
	}
	a.refreshing = true
	done := make(chan struct{})
	a.refreshDone = done
	stale := a.cache
	a.mu.Unlock()

	go func() {
		defer close(done)
		a.refresh()
	}()

	// 已有旧缓存时立即返回，由后台刷新更新缓存
	if stale != "" {
		return stale, nil
	}
	return a.waitRefresh(ctx, done)
}

// waitRefresh 等待共享刷新完成并读取结果；ctx 取消时仅结束等待。
// ctx 为调用方请求上下文，done 为本次刷新完成信号。
func (a *Aggregator) waitRefresh(ctx context.Context, done <-chan struct{}) (string, error) {
	select {
	case <-done:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cache != "" {
		return a.cache, nil
	}
	return "", ErrNoContent
}

// refresh 使用独立的后台 ctx 并发抓取所有来源并更新缓存，结束后释放单飞标记。
func (a *Aggregator) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), svpRefreshTimeout)
	defer cancel()
	// 无论刷新成功与否都要释放单飞标记
	defer func() {
		a.mu.Lock()
		a.refreshing = false
		a.mu.Unlock()
	}()

	var wg sync.WaitGroup
	for _, src := range a.sources {
		wg.Add(1)
		go func(src Source) {
			defer wg.Done()
			result, err := src.Fetch(ctx)
			if err != nil {
				log.Println("SVP 来源抓取失败", src.Name, err)
				return
			}
			// 按旧聚合逻辑过滤普通网页链接与本地回环地址行
			result = filterLines(result)
			// 成功且非空才覆盖旧结果，空结果保留上次内容
			if result == "" {
				return
			}
			a.mu.Lock()
			a.results[src.Name] = result
			a.mu.Unlock()
		}(src)
	}
	wg.Wait()

	// 按来源注册顺序拼接，保证输出顺序稳定
	a.mu.Lock()
	parts := make([]string, 0, len(a.sources))
	for _, src := range a.sources {
		if result := a.results[src.Name]; result != "" {
			parts = append(parts, result)
		}
	}
	a.mu.Unlock()

	merged := dedupeLines(strings.Join(parts, "\n"))
	if merged == "" {
		return
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(merged))
	a.mu.Lock()
	a.cache = encoded
	a.cachedAt = time.Now()
	a.mu.Unlock()
}

// StartKeepAlive 在后台定期对支持保活的来源执行保活。
//
// ctx 用于在退出时终止后台保活任务。
func (a *Aggregator) StartKeepAlive(ctx context.Context) {
	go a.startKeepAlive(ctx, 20*time.Minute)
}

// startKeepAlive 立即执行一次保活，之后按 interval 定期执行。
//
// ctx 用于终止循环；interval 为保活间隔。
func (a *Aggregator) startKeepAlive(ctx context.Context, interval time.Duration) {
	a.keepAliveOnce(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.keepAliveOnce(ctx)
		}
	}
}

// keepAliveOnce 依次调用所有配置了 KeepAlive 的来源，单个失败仅记录日志。
//
// ctx 传递给各来源的保活函数。
func (a *Aggregator) keepAliveOnce(ctx context.Context) {
	for _, src := range a.sources {
		if src.KeepAlive == nil {
			continue
		}
		if err := src.KeepAlive(ctx); err != nil {
			log.Println("SVP 保活失败", src.Name, err)
		}
	}
}

// filterLines 过滤来源内容中的无用行：
// http/https 普通网页链接（非扁平路径，或既无认证信息也无非默认端口）整行丢弃，
// 包含 127.0.0.1 的行丢弃，其余协议行保持不变。
//
// text 为来源返回的多行文本。
func filterLines(text string) string {
	var builder strings.Builder
	isFirstLine := true
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		line := scanner.Text()
		u, err := url.Parse(strings.TrimSpace(line))
		if err == nil {
			scheme := strings.ToLower(u.Scheme)
			// 判断 HTTP / HTTPS 是否为普通网页
			if scheme == "http" || scheme == "https" {
				// 有明确的 User 认证信息（如 http://user:pass@host:port）
				// 或者有非默认端口且没有复杂 path（如 http://1.1.1.1:8080#备注）
				isExplicitPort := (scheme == "http" && u.Port() != "" && u.Port() != "80") ||
					(scheme == "https" && u.Port() != "" && u.Port() != "443")
				hasAuth := u.User != nil
				isFlatPath := u.Path == "" || u.Path == "/"
				if !isFlatPath || (!hasAuth && !isExplicitPort) {
					continue
				}
			}
		}
		if !strings.Contains(line, "127.0.0.1") {
			if !isFirstLine {
				builder.WriteString("\n")
			}
			builder.WriteString(line)
			isFirstLine = false
		}
	}
	return builder.String()
}

// dedupeLines 按行去重并跳过空行，保留首次出现的顺序。
//
// text 为待去重的多行文本。
func dedupeLines(text string) string {
	lines := strings.Split(text, "\n")
	seen := make(map[string]bool, len(lines))
	result := make([]string, 0, len(lines))
	for _, line := range lines {
		if line != "" && !seen[line] {
			seen[line] = true
			result = append(result, line)
		}
	}
	return strings.Join(result, "\n")
}

// randomLower 生成指定长度的随机纯小写字母字符串。
//
// n 为目标长度。
func randomLower(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyz"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rand.IntN(len(letters))]
	}
	return string(b)
}

// randomMixed 生成指定长度的随机大小写混合字母字符串。
//
// n 为目标长度。
func randomMixed(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rand.IntN(len(letters))]
	}
	return string(b)
}

// defaultAggregator 是包级默认聚合器，按固定顺序注册七个 SVP 来源。
var defaultAggregator = NewAggregator(3*time.Minute,
	Source{Name: "abshare-git", Fetch: getSvpAbshareGit},
	Source{Name: "abshare-dp", Fetch: getSvpAbshareDP},
	Source{
		Name:  "abshare-dp1",
		Fetch: func(ctx context.Context) (string, error) { return getSvpAbshareDP1(ctx, false) },
		KeepAlive: func(ctx context.Context) error {
			_, err := getSvpAbshareDP1(ctx, true)
			return err
		},
	},
	Source{
		Name: "url-reg",
		Fetch: func(ctx context.Context) (string, error) {
			// https://github.com/mahdibland/V2RayAggregator/tree/master/sub/splitted
			return getSvpUrlReg(ctx, "https://raw.githubusercontent.com/mahdibland/V2RayAggregator/master/README.md")
		},
	},
	Source{Name: "youneed", Fetch: getSvpYouneed},
	Source{Name: "cfmem", Fetch: getSvpCfmem},
	Source{Name: "nodebuf", Fetch: getSvpNodebuf},
)

// GetSvpAll 使用默认聚合器获取 base64 编码的 SVP 内容。
//
// ctx 控制刷新请求的生命周期。
func GetSvpAll(ctx context.Context) (string, error) {
	return defaultAggregator.Get(ctx)
}

// StartSvpTasks 在后台启动默认聚合器的保活任务。
//
// ctx 用于在退出时终止后台任务。
func StartSvpTasks(ctx context.Context) {
	defaultAggregator.StartKeepAlive(ctx)
}
