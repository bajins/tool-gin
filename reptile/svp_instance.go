package reptile

/**
 * svp_instance.go 实现默认 SVP 来源的抓取逻辑（nodebuf 来源见 svp_nodebuf.go）：
 * 多数来源返回按行分隔的明文内容，优先使用 resty 直连解析，
 * 必要时模拟表单提交评论，最后回退到无头浏览器读取页面内容。
 */

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"tool-gin/utils"

	"github.com/PuerkitoBio/goquery"
	"github.com/chromedp/chromedp"
	"github.com/go-resty/resty/v2"
)

// svpRequestTimeout 是单个 HTTP 请求的超时时间
const svpRequestTimeout = 30 * time.Second

// cfmemPageURL 是 cfmem 免费订阅页地址
const cfmemPageURL = "https://www.cfmem.com/free-subscription"

// shanghaiLoc 东八区时区，环境缺少 tzdata 时回退为固定偏移
var shanghaiLoc = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*60*60)
	}
	return loc
}()

// getSvpUrlReg 从指定页面按协议正则提取订阅链接。
//
// ctx 控制请求生命周期；url 为目标页面地址。
func getSvpUrlReg(ctx context.Context, url string) (string, error) {
	resp, err := resty.New().SetTimeout(svpRequestTimeout).SetHeader("User-Agent", utils.UserAgent).
		R().SetContext(ctx).Get(url)
	if err != nil {
		return "", err
	}
	if resp.IsError() {
		return "", fmt.Errorf("请求失败: %v", resp.Status())
	}
	// -1 表示查找所有匹配项
	matches := schemeReg.FindAllStringSubmatch(string(resp.Body()), -1)
	parts := make([]string, 0, len(matches))
	for _, match := range matches {
		parts = append(parts, strings.TrimSpace(match[0]))
	}
	return strings.Join(parts, "\n"), nil
}

// getSvpAbshareGit 从 abshare 仓库 README 中解析出订阅地址，并发抓取并解码各订阅内容。
//
// ctx 控制各请求的生命周期。
func getSvpAbshareGit(ctx context.Context) (string, error) {
	url := "https://raw.githubusercontent.com/abshare/abshare.github.io/main/README.md"
	resp, err := resty.New().SetTimeout(svpRequestTimeout).SetHeader("User-Agent", utils.UserAgent).
		R().SetContext(ctx).Get(url)
	if err != nil {
		return "", err
	}
	if resp.IsError() {
		return "", fmt.Errorf("请求失败: %v", resp.Status())
	}
	result := string(resp.Body())
	if !isLatestTime(1, result) {
		return "", nil
	}
	// 匹配url
	matches := urlRegex.FindAllString(result, -1)

	// URL 预处理和去重
	seen := make(map[string]struct{})
	var urls []string
	for _, match := range matches {
		// 去除字符串中的空白字符
		str := strings.TrimSpace(match)
		if !strings.Contains(str, "://") {
			str = "http://" + str
		}
		// 若字符串未出现过，则添加到结果切片
		if _, exists := seen[str]; !exists {
			seen[str] = struct{}{} // 空结构体不占用额外空间
			urls = append(urls, str)
		}
	}

	client := resty.New().SetTimeout(svpRequestTimeout).SetHeader("User-Agent", userAgent())

	// 并发执行：为每个URL启动一个goroutine
	var wg sync.WaitGroup
	resultsChan := make(chan string, len(urls))
	for _, urlStr := range urls {
		wg.Add(1) // WaitGroup 计数器+1

		go func(u string) {
			defer wg.Done() // goroutine 结束时，计数器-1

			resp, err := client.R().SetContext(ctx).Get(u)
			if err != nil {
				return
			}
			// 去除字符串中的空白字符后解码，检查是否出错
			by, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(resp.Body())))
			if err != nil {
				return
			}
			// 将成功的结果发送到 channel
			resultsChan <- string(by)
		}(urlStr)
	}
	// 等待所有任务完成，然后关闭channel
	wg.Wait()
	close(resultsChan)

	parts := make([]string, 0, len(urls))
	for res := range resultsChan {
		if res != "" {
			parts = append(parts, res)
		}
	}
	return strings.Join(parts, "\n"), nil
}

// getSvpAbshareDP 从 tuijianvpn 页面获取订阅内容，依次尝试直连解析、
// 模拟表单提交评论后再次解析，最后回退到无头浏览器。
//
// ctx 控制请求生命周期以及浏览器兜底会话。
func getSvpAbshareDP(ctx context.Context) (string, error) {
	url := "https://tuijianvpn.com/1044"

	/*
		硬编码请求
	*/

	resp, err := resty.New().SetTimeout(svpRequestTimeout).SetHeader("User-Agent", utils.UserAgent).
		R().SetContext(ctx).Get(url)
	if err != nil {
		return "", err
	}
	result := string(resp.Body())
	if !isLatestTime(2, result) {
		return "", nil
	}
	urls, err := parseSvpHtml([]byte(result))
	if err != nil {
		return "", err
	}
	if urls != "" {
		return urls, nil
	}

	/*
		模拟表单提交评论
	*/

	client := resty.New().SetTimeout(svpRequestTimeout)
	req := client.NewRequest().SetContext(ctx)
	if _, err := req.Get(url); err != nil {
		return "", err
	}
	// Step 2: 模拟表单提交评论
	if _, err := req.SetFormData(map[string]string{
		"action":              "wpdAddComment",
		"wc_comment":          randomLower(5),
		"wc_name":             "csbxdh",
		"wc_email":            "hskdcbf@gmail.com",
		"wc_website":          "",
		"submit":              "发表评论",
		"wpdiscuz_unique_id":  "0_0",
		"comment_mail_notify": "comment_mail_notify",
		"wpd_comment_depth":   "1",
		"postId":              "1044",
	}).Post("https://tuijianvpn.com/wp-admin/admin-ajax.php"); err != nil {
		return "", err
	}

	// Step 3: 再次 GET 请求获取内容
	resp, err = req.Get(url)
	if err != nil {
		return "", err
	}
	if !isLatestTime(2, string(resp.Body())) {
		return "", nil
	}
	urls, err = parseSvpHtml(resp.Body())
	if err != nil {
		return "", err
	}
	if urls != "" {
		return urls, nil
	}

	/*
		调用浏览器请求
	*/

	// 随机字符串
	randStr := randomLower(5)
	name := randomMixed(5)

	// JS更好的获取值，原生CSS selector和XPath不支持匹配到相同标签元素时获取第几个
	return runInBrowser(ctx, url,
		`document.querySelectorAll(".su-box-content.su-u-clearfix.su-u-trim pre")[1].innerText`,
		// 点击元素
		chromedp.Click(`#wpd-editor-0_0 > div.ql-editor > p`),
		chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
			// 通过 JS 设置文本
			_, err := chromedp.Evaluate[any](fmt.Sprintf(
				`document.querySelector('#wpd-editor-0_0 > div.ql-editor > p').textContent = '%s';`,
				randStr))(ctx, t)
			return err
		}),
		chromedp.SendKeys(`#wc_name-0_0`, name),
		chromedp.SendKeys(`#wc_email-0_0`, randomMixed(5)+"@gmail.com"),
		// 点击元素
		chromedp.Click(`#wpd-field-submit-0_0`),
		logAction("发表评论"),
		// 查找并等待可见
		chromedp.WaitVisible(fmt.Sprintf(`img[alt="%s"]`, name)),
		// 执行页面刷新
		chromedp.Reload(),
		logAction("Refreshing page..."),
		// 查找并等待可见
		chromedp.WaitVisible(`.su-box-content.su-u-clearfix.su-u-trim pre`),
	)
}

// getSvpAbshareDP1 从 vpnea 页面获取订阅内容，依次尝试带 Cookie 的直连请求、
// 模拟表单提交评论后再次解析，最后回退到无头浏览器。
//
// ctx 控制请求生命周期以及浏览器兜底会话；keepAlive 为 true 时仅维持 Cookie 会话并提前返回。
func getSvpAbshareDP1(ctx context.Context, keepAlive bool) (string, error) {
	url := "https://vpnea.com/mfjd.html"

	/*
		硬编码请求
	*/

	cookies := []*http.Cookie{
		{
			Name:  "92d9977e3c8736e482bb9e23ef9e1c3b__typecho_remember_author",
			Value: "csbxdh",
		},
		{
			Name:  "92d9977e3c8736e482bb9e23ef9e1c3b__typecho_remember_mail",
			Value: "hskdcbf%40gmail.com",
		},
	}
	response, err := resty.New().SetTimeout(svpRequestTimeout).
		R().SetContext(ctx).SetCookies(cookies).Get(url)
	if err != nil {
		return "", err
	}
	if response.StatusCode() != http.StatusOK {
		return "", fmt.Errorf("请求失败: %v", response.Status())
	}
	if !isLatestTime(3, string(response.Body())) {
		return "", nil
	}
	if keepAlive {
		return "", nil
	}
	urls, err := parseSvpHtml(response.Body())
	if err != nil {
		return "", err
	}
	if urls != "" {
		return urls, nil
	}

	/*
		模拟浏览器
	*/

	// 创建 resty 客户端
	client := resty.New().SetTimeout(svpRequestTimeout)
	client.SetHeader("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/137.0.0.0 Safari/537.36")
	req := client.NewRequest().SetContext(ctx)
	// 1. 首次 GET 请求（获取 Cookie）
	firstGetResp, err := req.Get(url)
	if err != nil {
		return "", fmt.Errorf("首次 GET 请求失败: %w", err)
	}

	// 解析HTML
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(firstGetResp.Body()))
	if err != nil {
		return "", fmt.Errorf("解析HTML失败: %w", err)
	}
	// 找到最后一个form
	form := doc.Find(`.joe_comment__respond-form`).Last()
	if form.Length() == 0 {
		return "", errors.New("未找到form")
	}
	caction, _ := form.Attr("action")

	// 2. 模拟表单提交（自动携带 Cookie）
	_, err = req.
		SetHeader("referer", url).
		SetFormData(map[string]string{ // 设置表单数据
			"author": "csbxdh",
			"mail":   "hskdcbf@gmail.com",
			"text":   randomLower(5),
			"url":    "",
			"_":      "2ec89e4c7a2e4a09e1a8cfea818253de",
		}).
		Post(caction + "?time=" + strconv.FormatInt(time.Now().UnixNano()/1e6, 10)) // 替换为评论提交 URL
	if err != nil {
		return "", fmt.Errorf("提交评论失败: %w", err)
	}

	// 3. 再次 GET 请求验证评论
	secondGetResp, err := req.Get(url) // 同首次 URL
	if err != nil {
		return "", fmt.Errorf("二次 GET 请求失败: %w", err)
	}
	if !isLatestTime(3, string(secondGetResp.Body())) {
		return "", nil
	}
	urls, err = parseSvpHtml(secondGetResp.Body())
	if err != nil {
		return "", err
	}
	if urls != "" {
		return urls, nil
	}

	/*
		调用浏览器请求
	*/

	// 随机字符串
	randStr := randomLower(5)
	name := randomMixed(5)

	// JS更好的获取值，原生CSS selector和XPath不支持匹配到相同标签元素时获取第几个
	return runInBrowser(ctx, url,
		`document.querySelectorAll(".joe_container code")[1].innerText`,
		// 点击元素
		chromedp.Click(`textarea.text.joe_owo__target`),
		chromedp.SendKeys(`textarea.text.joe_owo__target`, randStr),
		chromedp.SendKeys(`input[name="author"]`, name),
		chromedp.SendKeys(`input[name="mail"]`, randomMixed(5)+"@gmail.com"),
		// 点击元素
		chromedp.Click(`#respond-page-2 > form > div.foot > div.submit > button`),
		logAction("发表评论"),
		// 查找并等待可见
		chromedp.WaitVisible(`#Joe > div.joe_container > div > div.joe_detail > article code`),
	)
}

// getSvpYouneed 从 freevpn2025 仓库 README 提取订阅链接并抓取解码，
// 链接不是当天时回退到按日期拼接的节点地址。
//
// ctx 控制各请求的生命周期。
func getSvpYouneed(ctx context.Context) (string, error) {
	// 发起 HTTP GET 请求
	client := resty.New().SetTimeout(svpRequestTimeout)
	client.SetHeader("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/137.0.0.0 Safari/537.36")
	client.SetHeader("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7")
	resp, err := client.R().SetContext(ctx).Get("https://github.com/freevpn2025/freevpn2025.github.io/raw/refs/heads/main/README.md")
	if err != nil {
		return "", fmt.Errorf("HTTP GET 请求失败: %w", err)
	}
	if resp.StatusCode() != http.StatusOK {
		return "", fmt.Errorf("请求失败: %v", resp.Status())
	}
	links := extractLinksFromSection(string(resp.Body()), "免费V2ray节点订阅链接")
	// 2. 检查链接是否有效且为今天
	isUpToDate := false
	if len(links) > 0 {
		// 检查第一个链接的日期
		// 匹配 8 位数字日期
		matches := regexp.MustCompile(`(\d{4})(\d{2})(\d{2})`).FindStringSubmatch(links[0])
		if len(matches) > 0 {
			linkDate := matches[0] // 返回完整匹配 20251205
			today := time.Now().In(shanghaiLoc)
			if linkDate == today.Format("20060102") {
				isUpToDate = true
			}
		}
	}
	if !isUpToDate {
		links = youneedTodayLinks()
	}

	results := make(chan string) // 开启通道接收结果，可以是无缓冲，也可以带缓冲
	var wg sync.WaitGroup
	for _, link := range links {
		wg.Add(1) // WaitGroup 计数器数量
		go func(link string) {
			defer wg.Done() // goroutine 结束时，计数器-1
			// 每个 goroutine 使用独立的 Request，resty 的 Request 不支持并发复用
			resp, err := client.R().SetContext(ctx).Get(link)
			if err != nil {
				return
			}
			if resp.StatusCode() != http.StatusOK {
				return
			}
			body := string(resp.Body())
			// 尝试标准Base64
			decoded, err := base64.StdEncoding.DecodeString(body)
			if err != nil {
				// 尝试URL安全的Base64
				decoded, err = base64.URLEncoding.DecodeString(body)
			}
			if err != nil || len(decoded) <= 0 || !strings.Contains(string(decoded), "://") {
				return
			}
			results <- string(decoded) // 发送结果
		}(link)
	}
	go func() {
		// 等待所有协程完成
		wg.Wait()
		close(results) // 关闭通道，通知主线程循环结束
	}()
	// 合并结果
	var parts []string
	// 主线程直接遍历读取，直到通道被关闭
	for res := range results {
		parts = append(parts, res) // 合并结果
	}
	return strings.Join(parts, "\n"), nil
}

// getSvpCfmem 从 cfmem 免费订阅页获取 V2Ray 订阅链接并抓取解析内容。
//
// ctx 控制各请求的生命周期。
func getSvpCfmem(ctx context.Context) (string, error) {
	return fetchSvpCfmem(ctx, cfmemPageURL)
}

// fetchSvpCfmem 请求指定的 cfmem 免费订阅页，提取 V2Ray 订阅链接并抓取其内容。
//
// ctx 控制各请求的生命周期；pageURL 为免费订阅页地址。
func fetchSvpCfmem(ctx context.Context, pageURL string) (string, error) {
	client := resty.New().SetTimeout(svpRequestTimeout).SetHeader("User-Agent", utils.UserAgent)
	resp, err := client.R().SetContext(ctx).Get(pageURL)
	if err != nil {
		return "", err
	}
	if resp.IsError() {
		return "", fmt.Errorf("请求失败: %v", resp.Status())
	}
	subURL, expired, err := parseCfmemPage(resp.Body(), time.Now())
	if err != nil {
		return "", err
	}
	// 页面已过期时不再请求可能失效的订阅链接
	if expired {
		return "", nil
	}
	subResp, err := client.R().SetContext(ctx).Get(subURL)
	if err != nil {
		return "", err
	}
	if subResp.IsError() {
		return "", fmt.Errorf("请求失败: %v", subResp.Status())
	}
	content := parseSubscriptionContent(subResp.Body())
	if content == "" {
		return "", errors.New("cfmem 订阅内容解析失败")
	}
	return content, nil
}

// parseCfmemPage 解析 cfmem 免费订阅页，返回 V2Ray 订阅链接与是否已过期。
//
// htmlContent 为页面原始 HTML；now 为当前时间，用于与页面 data-expires 比较。
func parseCfmemPage(htmlContent []byte, now time.Time) (string, bool, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(htmlContent))
	if err != nil {
		return "", false, err
	}
	// data-expires 缺失或无法解析时视为未过期
	if raw, ok := doc.Find(`#subscriptions[data-expires]`).Attr("data-expires"); ok {
		if expires, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err == nil && now.UnixMilli() >= expires {
			return "", true, nil
		}
	}
	href, ok := doc.Find(`#choices > div > div:nth-child(3) > div > a`).Attr("href")
	if !ok || strings.TrimSpace(href) == "" {
		return "", false, errors.New("未找到 cfmem V2Ray 订阅链接")
	}
	return strings.TrimSpace(href), false, nil
}

// parseSubscriptionContent 解析订阅响应内容，优先按明文节点链接返回，
// 否则尝试标准或 URL 安全 Base64 解码并校验包含协议前缀。
//
// content 为订阅响应体；无法解析为订阅内容时返回空串。
func parseSubscriptionContent(content []byte) string {
	body := strings.TrimSpace(string(content))
	if strings.Contains(body, "://") {
		return body
	}
	decoded, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(body)
	}
	if err != nil || !strings.Contains(string(decoded), "://") {
		return ""
	}
	return strings.TrimSpace(string(decoded))
}
