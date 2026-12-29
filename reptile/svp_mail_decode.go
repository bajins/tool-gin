package reptile

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/go-resty/resty/v2"
)

/*
这个 JavaScript 脚本是 Cloudflare 用来保护网页上的电子邮件地址不被爬虫轻易抓取的功能，被称为 "Email Address Obfuscation"。
它的核心原理是：
将原始电子邮件地址进行 XOR 加密，并编码为十六进制字符串。
在前端页面上，用一个特殊的 <a> 标签（带有 href="/cdn-cgi/l/email-protection#..."）或者一个带有 class="__cf_email__" 和 data-cfemail="..." 属性的 <span> 标签来占位。
当浏览器加载页面时，此 JavaScript 脚本会执行，查找这些特殊标签。
脚本读取十六进制字符串，使用第一个字节作为密钥，对后续所有字节进行 XOR 解密，还原出原始的电子邮件地址。
最后，用解密后的邮件地址替换掉页面上的占位标签。
*/
var (
	// cfEmailLinkRegex 匹配带 data-cfemail 属性的完整 <a> 标签，捕获其中的十六进制编码串
	cfEmailLinkRegex = regexp.MustCompile(`<a [^>]*data-cfemail="([a-f0-9]+)"[^>]*>.*?</a>`)
	// lastUpdateTimeRegex 匹配页面中的"最后更新时间"或"订阅地址更新于"文本
	lastUpdateTimeRegex = regexp.MustCompile(`(?:最后更新时间:|订阅地址更新于[：:])\s*(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2})`)
	// markdownURLRegex 匹配 Markdown 行内的 http(s) URL
	markdownURLRegex = regexp.MustCompile(`https?://[^\s)"\]]+`)
)

// decodeCfEmail decodes a Cloudflare-encoded hexadecimal string into an email address.
// This is the core logic ported from the JS `n` function.
func decodeCfEmail(encodedString string) (string, error) {
	// Must have at least 2 chars for the key and some for the content
	if len(encodedString) < 2 {
		return "", fmt.Errorf("encoded string is too short: %s", encodedString)
	}

	// The first two hex characters are the XOR key
	keyHex := encodedString[0:2]
	key, err := strconv.ParseInt(keyHex, 16, 64)
	if err != nil {
		return "", fmt.Errorf("failed to parse key '%s': %w", keyHex, err)
	}

	var decodedBytes []byte
	// Loop through the rest of the string, two characters at a time
	for i := 2; i < len(encodedString); i += 2 {
		// Get the next two hex characters
		charHex := encodedString[i : i+2]
		// Parse them as a hex number
		charCode, err := strconv.ParseInt(charHex, 16, 64)
		if err != nil {
			return "", fmt.Errorf("failed to parse char '%s': %w", charHex, err)
		}
		// XOR with the key to get the original character code
		decodedBytes = append(decodedBytes, byte(charCode^key))
	}

	return string(decodedBytes), nil
}

// processSvpLinks finds all Cloudflare-protected links in a block of text
// and replaces them with the decoded content.
// This version is much simpler as it uses regex for this specific text format.
func processSvpLinks(text string) (string, error) {
	processedText := cfEmailLinkRegex.ReplaceAllStringFunc(text, func(match string) string {
		// submatches[0] 为完整标签，submatches[1] 为捕获的十六进制编码串
		submatches := cfEmailLinkRegex.FindStringSubmatch(match)
		if len(submatches) < 2 {
			// This should not happen if the regex matched, but it's a safe check.
			return match
		}

		encodedString := submatches[1]
		decoded, err := decodeCfEmail(encodedString)
		if err != nil {
			log.Printf("Warning: could not decode '%s', leaving original. Error: %v", encodedString, err)
			return match // On error, leave the original tag
		}

		// Return the decoded string as the replacement for the entire <a> tag.
		return decoded
	})

	return processedText, nil
}

// parseSvpHtml 解析HTML并解析SVP邮件后获取URL。
//
// htmlContent 为页面原始 HTML 字节；返回解码后的文本内容，解析或请求失败时返回错误。
func parseSvpHtml(htmlContent []byte) (string, error) {
	// 解析HTML
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(htmlContent))
	if err != nil {
		return "", err
	}
	// 新版页面：订阅地址位于卡片 input 的 value 属性中
	if subURL, ok := doc.Find(`section.tj1044-card input[aria-label="订阅地址"]`).First().Attr("value"); ok && urlRegex.MatchString(subURL) {
		return fetchSvpSubscriptionContent(subURL)
	}
	// 找到最后一个pre
	pre := doc.Find(`pre`).Last()
	if pre.Length() > 0 {
		ret := pre.Text()
		if urlRegex.MatchString(ret) {
			return fetchSvpSubscriptionContent(ret)
		}
		decodedHTML, err := processSvpLinks(ret)
		if err != nil {
			log.Printf("An error occurred: %v", err)
			return "", nil
		}
		// 解析HTML
		doc, err = goquery.NewDocumentFromReader(bytes.NewReader([]byte(decodedHTML)))
		if err != nil {
			return "", err
		}
		return doc.Text(), nil
	}
	return "", nil
}

// fetchSvpSubscriptionContent 请求订阅地址并做 base64 解码。
//
// subURL 为订阅地址；请求失败或解码失败时返回错误。
func fetchSvpSubscriptionContent(subURL string) (string, error) {
	client := resty.New().SetTimeout(svpRequestTimeout)
	client.SetHeader("User-Agent", userAgent())
	resp, err := client.R().Get(subURL)
	if err != nil {
		return "", err
	}
	if resp.IsError() {
		return "", fmt.Errorf("请求错误，url：%v，响应状态: %v，响应内容：%v", subURL, resp.Status(), string(resp.Body()))
	}
	dbuf := make([]byte, base64.StdEncoding.DecodedLen(len(resp.Body())))
	n, err := base64.StdEncoding.Decode(dbuf, resp.Body())
	if err != nil {
		return "", err
	}
	return string(dbuf[:n]), nil
}

// isLatestTime 判断页面内容是否比上次见到的更新；无时间标记或解析失败时视为最新
func isLatestTime(tp int, text string) bool {
	matches := lastUpdateTimeRegex.FindStringSubmatch(text)
	if len(matches) < 2 {
		return true
	}

	timeStr := matches[1] // 使用第一个捕获组
	log.Println("提取到的时间字符串:", timeStr)

	// 解析时间
	parsedTime, err := time.Parse(time.DateTime, timeStr)
	if err != nil {
		return true
	}

	value, ok := smTime.Load(tp)
	if ok && !parsedTime.After(value.(time.Time)) {
		return false
	}
	smTime.Store(tp, parsedTime)
	return true
}

// 从指定标题提取链接
func extractLinksFromSection(content, sectionName string) []string {
	// 简单状态机：找到标题后开始录制，遇到下一个标题停止
	lines := strings.Split(content, "\n")
	var links []string
	inSection := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		// 检测标题行 (Markdown # 或 ## ...)
		if strings.HasPrefix(trimmed, "#") {
			if strings.Contains(trimmed, sectionName) {
				inSection = true
				continue
			} else if inSection {
				// 遇到下一个标题，退出
				break
			}
		}

		if inSection {
			// 提取行内的 URL
			matches := markdownURLRegex.FindAllString(trimmed, -1)
			for _, match := range matches {
				links = append(links, match)
			}
		}
	}
	return links
}

func youneedTodayLinks() []string {
	// https://github.com/freevpn2025/freevpn2025.github.io/raw/refs/heads/main/assets/website/js/frontend/G.js
	// 获取当前时间
	now := time.Now()

	// 日期部分: year, month (2位), day (2位)
	year := strconv.Itoa(now.Year())
	month := fmt.Sprintf("%02d", now.Month())
	day := fmt.Sprintf("%02d", now.Day())

	// 基础 URL
	baseUrl := "https://node.freeclashnode.com/uploads"

	var links []string
	for i := range 5 {
		filename := fmt.Sprintf("%d-%s%s%s.txt", i, year, month, day)
		fullUrl := fmt.Sprintf("%s/%s/%s/%s", baseUrl, year, month, filename)
		links = append(links, fullUrl)
	}
	return links
}
