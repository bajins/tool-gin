package html2pdf

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"unicode"

	"github.com/carlos7ags/folio/reader"
	xhtml "golang.org/x/net/html"
	"golang.org/x/text/unicode/norm"
)

// compactText NFKC 规范化并移除全部空白字符，便于比较 PDF 提取文本与 HTML 文本。
// s 为待比较文本。
func compactText(s string) string {
	normalized := norm.NFKC.String(s)
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, normalized)
}

// htmlBodyTextChunks 提取 HTML body 中可见文本节点，返回规范化并去空白后的文本块。
// raw 为 HTML 原始字节；会跳过 script、style、noscript 节点。
func htmlBodyTextChunks(t *testing.T, raw []byte) []string {
	t.Helper()
	doc, err := xhtml.Parse(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse testdata html: %v", err)
	}
	var chunks []string
	var walk func(node *xhtml.Node, inBody bool)
	walk = func(node *xhtml.Node, inBody bool) {
		switch node.Type {
		case xhtml.ElementNode:
			tag := strings.ToLower(node.Data)
			if tag == "body" {
				inBody = true
			}
			if tag == "script" || tag == "style" || tag == "noscript" {
				return
			}
		case xhtml.TextNode:
			if inBody {
				if chunk := compactText(node.Data); chunk != "" {
					chunks = append(chunks, chunk)
				}
			}
			return
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child, inBody)
		}
	}
	walk(doc, false)
	return chunks
}

// TestGopdfgoRendersFixtureWithoutMissingCharacters 用真实页面样本验证 gopdfgo 不丢字。
// 样本中的康熙部首等兼容字符需规范化后渲染，且中文、表情符号都应完整出现在 PDF 文本层。
func TestGopdfgoRendersFixtureWithoutMissingCharacters(t *testing.T) {
	raw, err := os.ReadFile("testdata/2.html")
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := Convert(context.Background(), string(raw), optionsForEngine(EngineGopdfgo))
	if err != nil {
		t.Fatal(err)
	}
	r, err := reader.Parse(pdf)
	if err != nil {
		t.Fatal(err)
	}
	if r.PageCount() < 2 {
		t.Fatalf("page count = %d, want >= 2", r.PageCount())
	}
	var text strings.Builder
	for i := 0; i < r.PageCount(); i++ {
		page, err := r.Page(i)
		if err != nil {
			t.Fatal(err)
		}
		part, err := page.ExtractText()
		if err != nil {
			t.Fatal(err)
		}
		text.WriteString(part)
	}
	extracted := text.String()
	for _, bad := range []string{"\x00", "\ufffd"} {
		if strings.Contains(extracted, bad) {
			t.Fatalf("extracted text contains missing-glyph marker %q", bad)
		}
	}
	compact := compactText(extracted)
	for _, want := range []string{
		"网络工程师:考试内容包括网络技术基础",
		"面向对象分析与设计",
		"信息系统项目管理师因涉及管理理论较多",
		"🌟",
		"🚀",
		"📅",
	} {
		if !strings.Contains(compact, want) {
			t.Fatalf("extracted text does not contain %q", want)
		}
	}

	// 页面正文的每个文本块都应出现在 PDF 中，任何丢字都会导致对应文本块缺失。
	chunks := htmlBodyTextChunks(t, raw)
	if len(chunks) == 0 {
		t.Fatal("no text chunks parsed from testdata/2.html")
	}
	for _, chunk := range chunks {
		if !strings.Contains(compact, chunk) {
			t.Fatalf("PDF is missing text chunk %q", chunk)
		}
	}
}
