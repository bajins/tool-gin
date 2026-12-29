// Package nginxfmt 提供 nginx 配置文本格式化能力，输出与原实现保持逐字节一致。
package nginxfmt

import (
	"regexp"
	"strings"
)

// indentation 是每一级缩进使用的四个空格。
const indentation = "    "

// 占位标签：先将特殊字符替换为标签，避免后续基于括号和变量的拆分误伤引号内内容。
const (
	templateVariableOpeningTag = "___TEMPLATE_VARIABLE_OPENING_TAG___"
	templateVariableClosingTag = "___TEMPLATE_VARIABLE_CLOSING_TAG___"
	templateBracketOpeningTag  = "___TEMPLATE_BRACKET_OPENING_TAG___"
	templateBracketClosingTag  = "___TEMPLATE_BRACKET_CLOSING_TAG___"
)

// regexReplacementLimit 是正则替换的最大次数上限，对应把 re.MULTILINE（值 8）
// 作为 count 参数传入 re.sub 时实际生效的限制。
const regexReplacementLimit = 8

var (
	// whitespaceRe 匹配 `[\s]+` 在常见空白字符上的等价集合。
	whitespaceRe = regexp.MustCompile(`[ \t\n\v\f\r]+`)
	// variableTagApplyRe 匹配 ${name} 形式的 nginx 变量。
	variableTagApplyRe = regexp.MustCompile(`\$\{\s*([0-9A-Za-z_]+)\s*\}`)
	// variableTagStripRe 反向匹配变量占位标签。
	variableTagStripRe = regexp.MustCompile(
		templateVariableOpeningTag + `\s*([0-9A-Za-z_]+)\s*` + templateVariableClosingTag,
	)
	// multipleNewlinesRe 匹配三个及以上连续换行，用于折叠多余空行。
	multipleNewlinesRe = regexp.MustCompile(`\n{3,}`)
)

// Format 将 nginx 配置内容格式化为统一的缩进与换行风格，并在末尾追加单个换行。
// contents 为原始配置文本（可为空，换行符可为 LF/CRLF/CR），返回格式化后的文本。
func Format(contents string) string {
	contents = applyBracketTemplateTags(contents)
	lines := cleanLines(splitLines(contents))
	lines = joinOpeningBracket(lines)
	lines = performIndentation(lines)

	text := stripBracketTemplateTags(strings.Join(lines, "\n"))

	// 原实现把 re.MULTILINE 按位置传成了 re.sub 的 count，
	// 所以三个正则都没有开启多行模式且最多替换 8 次，这里复现其真实行为。
	text = replaceFirstN(multipleNewlinesRe, text, "\n\n\n", regexReplacementLimit)
	// 非多行模式下 ^ 只匹配字符串开头，最多移除一个前导换行。
	text = strings.TrimPrefix(text, "\n")
	// 非多行模式下 `\n$` 会匹配末尾换行及其前一个换行，最多移除两个末尾换行。
	text = strings.TrimSuffix(text, "\n")
	text = strings.TrimSuffix(text, "\n")

	return text + "\n"
}

// stripLine 去除行首尾空白，并在引号之外把连续空白折叠为单个空格。
// singleLine 为待处理的单行文本；注释行仅去除首尾空白后原样返回。
func stripLine(singleLine string) string {
	singleLine = strings.TrimSpace(singleLine)
	if strings.HasPrefix(singleLine, "#") {
		return singleLine
	}

	withinQuotes := false
	parts := strings.Split(singleLine, `"`)
	for i := range parts {
		if !withinQuotes {
			parts[i] = whitespaceRe.ReplaceAllString(parts[i], " ")
		}
		withinQuotes = !withinQuotes
	}
	return strings.Join(parts, `"`)
}

// countMultiSemicolon 统计引号外的分号数量，并标记是否存在引号内片段。
// singleLine 为待检查的单行文本；返回值 q 表示是否出现过引号内片段（0 或 1），
// c 表示引号外的分号个数；注释行返回 (0, 0)。
func countMultiSemicolon(singleLine string) (q, c int) {
	singleLine = strings.TrimSpace(singleLine)
	if strings.HasPrefix(singleLine, "#") {
		return 0, 0
	}

	withinQuotes := false
	for part := range strings.SplitSeq(singleLine, `"`) {
		if withinQuotes {
			q = 1
		} else {
			c += strings.Count(part, ";")
		}
		withinQuotes = !withinQuotes
	}
	return q, c
}

// multiSemicolon 在引号之外把每个分号拆成“分号加换行”。
// singleLine 为待拆分的单行文本；注释行原样返回。
func multiSemicolon(singleLine string) string {
	singleLine = strings.TrimSpace(singleLine)
	if strings.HasPrefix(singleLine, "#") {
		return singleLine
	}

	withinQuotes := false
	parts := strings.Split(singleLine, `"`)
	for i := range parts {
		if !withinQuotes {
			parts[i] = strings.ReplaceAll(parts[i], ";", ";\n")
		}
		withinQuotes = !withinQuotes
	}
	return strings.Join(parts, `"`)
}

// applyVariableTemplateTags 把 ${name} 变量替换为占位标签，便于后续分行和缩进。
// line 为待处理文本；返回替换标签后的文本。
func applyVariableTemplateTags(line string) string {
	return variableTagApplyRe.ReplaceAllString(
		line,
		templateVariableOpeningTag+"${1}"+templateVariableClosingTag,
	)
}

// stripVariableTemplateTags 把变量占位标签还原为 ${name} 形式。
// line 为带标签的文本；返回还原后的文本。
func stripVariableTemplateTags(line string) string {
	return variableTagStripRe.ReplaceAllString(line, `$${${1}}`)
}

// applyBracketTemplateTags 把引号内的花括号替换为占位标签，避免被拆分。
// content 为整段配置文本；返回引号内花括号已替换为标签的文本。
func applyBracketTemplateTags(content string) string {
	var result strings.Builder
	result.Grow(len(content))
	inQuotes := false
	var lastC rune

	for _, c := range content {
		// 单双引号都会翻转引号状态，且仅检查前一个字符是否为反斜杠。
		if (c == '\'' || c == '"') && lastC != '\\' {
			inQuotes = !inQuotes
		}
		if inQuotes {
			switch c {
			case '{':
				result.WriteString(templateBracketOpeningTag)
			case '}':
				result.WriteString(templateBracketClosingTag)
			default:
				result.WriteRune(c)
			}
		} else {
			result.WriteRune(c)
		}
		lastC = c
	}
	return result.String()
}

// stripBracketTemplateTags 把花括号占位标签还原为 { 和 }。
// content 为带标签的文本；返回还原后的文本。
func stripBracketTemplateTags(content string) string {
	content = strings.ReplaceAll(content, templateBracketOpeningTag, "{")
	return strings.ReplaceAll(content, templateBracketClosingTag, "}")
}

// cleanLines 清理并拆分每一行：处理变量标签、分号拆分与花括号拆分。
// origLines 为原始文本按行切分的切片；返回清理、拆分后的行切片。
func cleanLines(origLines []string) []string {
	cleanedLines := make([]string, 0, len(origLines))
	for _, line := range origLines {
		line = stripLine(line)
		line = applyVariableTemplateTags(line)
		if line == "" {
			cleanedLines = append(cleanedLines, "")
			continue
		}
		if strings.HasPrefix(line, "#") {
			cleanedLines = append(cleanedLines, stripVariableTemplateTags(line))
			continue
		}

		q, c := countMultiSemicolon(line)
		switch {
		case q == 1 && c > 1:
			// 同时含引号内片段与多个引号外分号时，仅按分号换行拆成多行。
			cleanedLines = append(cleanedLines, cleanLines(splitLines(multiSemicolon(line)))...)
		case q != 1 && c > 1:
			// 无引号且多个分号时，把每条语句补齐分号后递归拆分。
			segments := make([]string, 0, c)
			for ln := range strings.SplitSeq(line, ";") {
				if ln != "" {
					segments = append(segments, ln+";")
				}
			}
			cleanedLines = append(cleanedLines, cleanLines(segments)...)
		case strings.HasPrefix(line, "rewrite"):
			cleanedLines = append(cleanedLines, stripVariableTemplateTags(line))
		default:
			// 普通行按花括号拆成独立片段，过滤空片段后再处理首尾空白。
			for _, l := range splitBrackets(line) {
				if l == "" {
					continue
				}
				cleanedLines = append(cleanedLines, strings.TrimSpace(stripVariableTemplateTags(l)))
			}
		}
	}
	return cleanedLines
}

// splitBrackets 按 re.split(r"([{}])", line) 的语义切分一行，
// 保留花括号分隔符本身并保留空片段。
// line 为待切分文本；返回切分后的片段切片。
func splitBrackets(line string) []string {
	var parts []string
	start := 0
	for i, r := range line {
		if r == '{' || r == '}' {
			parts = append(parts, line[start:i], string(r))
			start = i + 1
		}
	}
	return append(parts, line[start:])
}

// joinOpeningBracket 把独占一行的左花括号合并到上一行末尾。
// lines 为待处理的行切片；返回合并后的新切片。
func joinOpeningBracket(lines []string) []string {
	modifiedLines := make([]string, 0, len(lines))
	for i, line := range lines {
		if i > 0 && line == "{" {
			modifiedLines[len(modifiedLines)-1] += " {"
		} else {
			modifiedLines = append(modifiedLines, line)
		}
	}
	return modifiedLines
}

// performIndentation 依据花括号层级为每行添加四空格缩进。
// lines 为待缩进的行切片；注释行不参与括号层级变化，空行保持为空。
func performIndentation(lines []string) []string {
	indentedLines := make([]string, 0, len(lines))
	currentIndent := 0
	for _, line := range lines {
		isComment := strings.HasPrefix(line, "#")
		if !isComment && strings.HasSuffix(line, "}") && currentIndent > 0 {
			currentIndent--
		}
		if line != "" {
			indentedLines = append(indentedLines, strings.Repeat(indentation, currentIndent)+line)
		} else {
			indentedLines = append(indentedLines, "")
		}
		if !isComment && strings.HasSuffix(line, "{") {
			currentIndent++
		}
	}
	return indentedLines
}

// splitLines 按 str.splitlines 的语义切分文本：
// 支持 \n、\r\n、\r 及常见 ASCII 行分隔符，且末尾换行不会产生额外空行。
// s 为待切分文本；返回切分后的行切片。
func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\n', '\v', '\f', '\x1c', '\x1d', '\x1e':
			lines = append(lines, s[start:i])
			start = i + 1
		case '\r':
			lines = append(lines, s[start:i])
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

// replaceFirstN 最多替换 src 中前 n 个由 re 匹配的片段，等价于 re.sub 的 count 语义。
// re 为匹配规则，src 为源文本，repl 为替换文本，n 为最大替换次数。
func replaceFirstN(re *regexp.Regexp, src, repl string, n int) string {
	locs := re.FindAllStringIndex(src, n)
	if len(locs) == 0 {
		return src
	}
	var b strings.Builder
	b.Grow(len(src))
	last := 0
	for _, loc := range locs {
		b.WriteString(src[last:loc[0]])
		b.WriteString(repl)
		last = loc[1]
	}
	b.WriteString(src[last:])
	return b.String()
}
