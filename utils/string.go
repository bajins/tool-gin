package utils

import (
	"strings"
	"unicode"
)

// IsStringEmpty 判断字符串是否为空或仅含空白字符。
// str: 待判断的字符串。
func IsStringEmpty(str string) bool {
	return strings.TrimSpace(str) == ""
}

// ToUpper 将字符串首字母转为大写。
// str: 待转换的字符串。
func ToUpper(str string) string {
	for i, v := range str {
		return string(unicode.ToUpper(v)) + str[i+1:]
	}
	return ""
}
