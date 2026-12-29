package html2pdf

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/carlos7ags/folio/document"
	"github.com/carlos7ags/folio/font"
	foliohtml "github.com/carlos7ags/folio/html"
	"golang.org/x/text/unicode/norm"
)

// folio 引擎的不可信 HTML 渲染上限，防止超大或恶意输入耗尽资源。
const (
	folioMaxElements = 100000
	folioMaxDepth    = 512
	folioMaxAssets   = 64 << 20
)

// paginateFixCSS 覆盖根元素固定高度：folio 遇到 html/body 的 height:100% 时只输出一页并裁剪后续内容。
const paginateFixCSS = "html, body { height: auto !important; }"

// supportedPseudoElements 是 folio 能正确解析的伪元素，其余 ::xxx 会被 folio 当成通配符匹配所有元素。
var supportedPseudoElements = map[string]bool{
	"before":      true,
	"after":       true,
	"marker":      true,
	"placeholder": true,
}

var (
	styleBlockPattern    = regexp.MustCompile(`(?is)<style\b[^>]*>(.*?)</style>`)
	cssRulePattern       = regexp.MustCompile(`(?s)([^{}]*)\{([^{}]*)\}`)
	pseudoElementPattern = regexp.MustCompile(`::([a-zA-Z-][a-zA-Z0-9-]*)`)
)

// folioRemoteClient 抓取 folio 渲染时引用的远程图片、样式表等资源，限制整体耗时。
var folioRemoteClient = &http.Client{Timeout: remoteFetchTimeout}

// SanitizeHTML 移除 folio 无法正确解析的伪元素规则。
// htmlContent 为待转换的 HTML，只处理其中的 <style> 块。
// 不支持的 ::pseudo-element 选择器在 folio 中会匹配所有元素（例如
// ::-webkit-input-placeholder 的 color 泄漏到整篇文档），这里按浏览器语义将其剔除。
func SanitizeHTML(htmlContent string) string {
	return styleBlockPattern.ReplaceAllStringFunc(htmlContent, func(block string) string {
		open := strings.IndexByte(block, '>')
		closeStart := strings.LastIndex(strings.ToLower(block), "</style>")
		if open < 0 || closeStart < open {
			return block
		}
		return block[:open+1] + sanitizeCSS(block[open+1:closeStart]) + block[closeStart:]
	})
}

// sanitizeCSS 逐条检查 CSS 规则，剔除含不支持伪元素的选择器。
// css 为 <style> 块内的样式文本。
func sanitizeCSS(css string) string {
	return cssRulePattern.ReplaceAllStringFunc(css, func(rule string) string {
		parts := cssRulePattern.FindStringSubmatch(rule)
		prelude, decls := parts[1], parts[2]
		if strings.HasPrefix(strings.TrimSpace(prelude), "@") || !hasUnsupportedPseudoElement(prelude) {
			return rule
		}
		cleaned, ok := filterSelectors(prelude)
		if !ok {
			return ""
		}
		return cleaned + "{" + decls + "}"
	})
}

// hasUnsupportedPseudoElement 判断选择器串中是否含 folio 不支持的 ::pseudo-element。
// prelude 为规则 { 之前的选择器文本。
func hasUnsupportedPseudoElement(prelude string) bool {
	for _, m := range pseudoElementPattern.FindAllStringSubmatch(prelude, -1) {
		if !supportedPseudoElements[strings.ToLower(m[1])] {
			return true
		}
	}
	return false
}

// filterSelectors 从逗号分隔的选择器列表中移除不支持的项。
// prelude 为规则 { 之前的选择器文本；返回清理后的选择器串及是否仍有可用选择器。
func filterSelectors(prelude string) (string, bool) {
	var kept []string
	for _, sel := range splitSelectorList(prelude) {
		trimmed := strings.TrimSpace(sel)
		if trimmed == "" || hasUnsupportedPseudoElement(trimmed) {
			continue
		}
		kept = append(kept, trimmed)
	}
	if len(kept) == 0 {
		return "", false
	}
	return strings.Join(kept, ", "), true
}

// splitSelectorList 按顶层逗号拆分选择器列表，忽略括号、方括号与引号内的逗号。
// s 为选择器列表文本。
func splitSelectorList(s string) []string {
	var parts []string
	parenDepth, bracketDepth := 0, 0
	var quote byte
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			parenDepth++
		case c == ')':
			if parenDepth > 0 {
				parenDepth--
			}
		case c == '[':
			bracketDepth++
		case c == ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case c == ',' && parenDepth == 0 && bracketDepth == 0:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	return append(parts, s[start:])
}

// normalizeCJKRadicals 把康熙部首（U+2F00–U+2FDF）等兼容字符规范化为对应的常用汉字。
// htmlContent 为待转换的 HTML。内嵌字体移除了部首区段映射，且 folio 的反查会把共享字形
// 提取成部首字符，因此在渲染前统一规范化（如 ⽹ → 网）。
func normalizeCJKRadicals(htmlContent string) string {
	var b strings.Builder
	changed := false
	for _, r := range htmlContent {
		if r >= 0x2E80 && r <= 0x2FDF {
			if mapped := norm.NFKC.String(string(r)); mapped != string(r) {
				b.WriteString(mapped)
				changed = true
				continue
			}
		}
		b.WriteRune(r)
	}
	if !changed {
		return htmlContent
	}
	return b.String()
}

var (
	fallbackFontsOnce sync.Once
	fallbackFontFaces []font.Face
	fallbackFontErr   error
)

// loadFallbackFonts 惰性解压并解析内嵌中文字体与 Emoji 字体，字体对象可被并发复用。
func loadFallbackFonts() ([]font.Face, error) {
	fallbackFontsOnce.Do(func() {
		cjkData, emojiData, err := loadEmbeddedFonts()
		if err != nil {
			fallbackFontErr = err
			return
		}
		cjk, err := font.ParseFont(cjkData)
		if err != nil {
			fallbackFontErr = err
			return
		}
		emoji, err := font.ParseFont(emojiData)
		if err != nil {
			fallbackFontErr = err
			return
		}
		fallbackFontFaces = []font.Face{cjk, emoji}
	})
	return fallbackFontFaces, fallbackFontErr
}

// convertFolio 使用 folio 引擎渲染 PDF。
// ctx 控制取消与超时；htmlContent 为原始 HTML；opts 提供页面参数。
func convertFolio(ctx context.Context, htmlContent string, opts Options) ([]byte, error) {
	faces, err := loadFallbackFonts()
	if err != nil {
		return nil, fmt.Errorf("html2pdf: load font: %w", err)
	}

	content := InjectStyle(normalizeCJKRadicals(SanitizeHTML(htmlContent)), opts.PageCSS()+"\n"+paginateFixCSS)
	doc := document.NewDocument(document.PageSize{Width: 595.28, Height: 841.89})
	err = doc.AddHTMLWithContext(ctx, content, &foliohtml.Options{
		FallbackFonts: faces,
		// 固定使用内嵌字体，不扫描宿主系统字体
		NoSystemFonts: true,
		// 允许抓取远程图片/样式，URLPolicy 留空使用内置内网地址拦截
		AllowRemoteFetch:   true,
		Client:             folioRemoteClient,
		MaxElements:        folioMaxElements,
		MaxDepth:           folioMaxDepth,
		MaxTotalAssetBytes: folioMaxAssets,
	})
	if err != nil {
		return nil, fmt.Errorf("html2pdf: convert: %w", err)
	}

	pdf, err := doc.ToBytes()
	if err != nil {
		return nil, fmt.Errorf("html2pdf: write: %w", err)
	}
	return pdf, nil
}
