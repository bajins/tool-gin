// Package keygen 提供各类授权密钥生成算法。
// netsarang.go 实现 NetSarang 系列产品（Xmanager、Xshell、Xftp 等）的密钥生成：
// 按产品码、签发日期、随机后缀拼装密钥主体，并计算三位校验和。
package keygen

import (
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"time"
)

// ErrUnknownProduct 表示请求的 NetSarang 产品不在支持列表中。
var ErrUnknownProduct = errors.New("unknown netsarang product")

// netsarangProductCodes 是 NetSarang 规范产品名到产品码的映射。
var netsarangProductCodes = map[string]int{
	"Xmanager":            0,
	"Xshell":              1,
	"Xlpd":                2,
	"Xfile":               3,
	"Xftp":                4,
	"Xmanager 3D":         5,
	"Xmanager Enterprise": 6,
	"Xshell Plus":         7,
}

// netsarangProductAliases 是小写产品名（含别名）到规范产品名的映射，用于大小写不敏感的归一化。
var netsarangProductAliases = map[string]string{
	"xmanager":            "Xmanager",
	"xshell":              "Xshell",
	"xlpd":                "Xlpd",
	"xfile":               "Xfile",
	"xftp":                "Xftp",
	"xmanager 3d":         "Xmanager 3D",
	"xmanager enterprise": "Xmanager Enterprise",
	"xshell plus":         "Xshell Plus",
	"xshellplus":          "Xshell Plus",
	"powersuite":          "Xmanager",
}

// netsarangPublishDate 表示某产品某版本的最早允许签发日期。
type netsarangPublishDate struct {
	product     string
	version     int
	publishDate time.Time
}

// netsarangPublishList 记录各产品版本的最早允许签发日期。
var netsarangPublishList = []netsarangPublishDate{
	{"Xmanager", 2, time.Date(2003, 1, 1, 0, 0, 0, 0, time.UTC)},
	{"Xshell", 2, time.Date(2004, 10, 1, 0, 0, 0, 0, time.UTC)},

	{"Xmanager", 3, time.Date(2007, 1, 1, 0, 0, 0, 0, time.UTC)},
	{"Xshell", 3, time.Date(2007, 1, 1, 0, 0, 0, 0, time.UTC)},
	{"Xlpd", 3, time.Date(2007, 1, 1, 0, 0, 0, 0, time.UTC)},
	{"Xftp", 3, time.Date(2007, 1, 1, 0, 0, 0, 0, time.UTC)},
	{"Xmanager Enterprise", 3, time.Date(2007, 1, 1, 0, 0, 0, 0, time.UTC)},

	{"Xmanager", 4, time.Date(2010, 8, 1, 0, 0, 0, 0, time.UTC)},
	{"Xshell", 4, time.Date(2010, 8, 1, 0, 0, 0, 0, time.UTC)},
	{"Xlpd", 4, time.Date(2010, 8, 1, 0, 0, 0, 0, time.UTC)},
	{"Xftp", 4, time.Date(2010, 8, 1, 0, 0, 0, 0, time.UTC)},
	{"Xmanager Enterprise", 4, time.Date(2010, 8, 1, 0, 0, 0, 0, time.UTC)},

	{"Xmanager", 5, time.Date(2014, 4, 28, 0, 0, 0, 0, time.UTC)},
	{"Xshell", 5, time.Date(2014, 4, 28, 0, 0, 0, 0, time.UTC)},
	{"Xlpd", 5, time.Date(2014, 4, 28, 0, 0, 0, 0, time.UTC)},
	{"Xftp", 5, time.Date(2014, 4, 28, 0, 0, 0, 0, time.UTC)},
	{"Xmanager Enterprise", 5, time.Date(2014, 4, 28, 0, 0, 0, 0, time.UTC)},

	{"Xmanager", 6, time.Date(2018, 4, 29, 0, 0, 0, 0, time.UTC)},
	{"Xshell", 6, time.Date(2018, 4, 29, 0, 0, 0, 0, time.UTC)},
	{"Xshell Plus", 6, time.Date(2018, 4, 29, 0, 0, 0, 0, time.UTC)},
	{"Xlpd", 6, time.Date(2018, 4, 29, 0, 0, 0, 0, time.UTC)},
	{"Xftp", 6, time.Date(2018, 4, 29, 0, 0, 0, 0, time.UTC)},
	{"Xmanager Enterprise", 6, time.Date(2018, 4, 29, 0, 0, 0, 0, time.UTC)},
}

// NormalizeNetsarangProduct 将输入的产品名（大小写不敏感，支持别名）归一化为 NetSarang 规范产品名。
// app 为待归一化的产品名；返回规范产品名及是否识别成功。
func NormalizeNetsarangProduct(app string) (string, bool) {
	canonical, ok := netsarangProductAliases[strings.ToLower(strings.TrimSpace(app))]
	return canonical, ok
}

// NetsarangKey 使用当前日期和随机后缀为指定产品版本生成 NetSarang 密钥。
// product 为产品名（支持别名）；version 为产品主版本号。
func NetsarangKey(product string, version int) (string, error) {
	return netsarangKey(product, version, time.Now(), rand.Intn(1000))
}

// netsarangKey 使用指定签发日期与随机后缀生成 NetSarang 密钥，便于确定性测试。
// product 为产品名（支持别名）；version 为产品主版本号；issueDate 为签发日期；
// randomSuffix 为 0-999 的随机后缀。
func netsarangKey(product string, version int, issueDate time.Time, randomSuffix int) (string, error) {
	canonical, ok := NormalizeNetsarangProduct(product)
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrUnknownProduct, product)
	}

	// 签发日期仅取日期部分参与校验与拼装。
	year, month, day := issueDate.Date()
	issue := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	if year < 2002 {
		return "", fmt.Errorf("issue date cannot be earlier than 2002: %s", issue.Format("2006-01-02"))
	}
	nowYear, nowMonth, nowDay := time.Now().Date()
	latest := time.Date(nowYear, nowMonth, nowDay, 0, 0, 0, 0, time.UTC).AddDate(0, 0, 7)
	if issue.After(latest) {
		return "", fmt.Errorf("issue date cannot be later than today plus 7 days: %s", issue.Format("2006-01-02"))
	}

	// 仅当产品与版本同时匹配时校验发布日期；无匹配项时不报错。
	for _, item := range netsarangPublishList {
		if item.product == canonical && item.version == version {
			if item.publishDate.After(issue) {
				return "", fmt.Errorf("issue date cannot be earlier than the publish date: %s", item.publishDate.Format("2006-01-02"))
			}
			break
		}
	}

	pre := fmt.Sprintf("%02d%02d%02d-%02d%d%03d-%03d",
		year-2000, int(month), day, 0x0B, netsarangProductCodes[canonical], randomSuffix, 999)
	return pre + fmt.Sprintf("%03d", netsarangChecksum(pre)), nil
}

// netsarangChecksum 计算密钥校验和：遍历密钥主体中非 '-'、'8'、'9' 的数字位，
// 按位权迭代乘入校验和（对 -1000 取模采用向下取整语义），最后叠加第 10 位数字并规整到 0-999。
// pre 为尚未追加校验和的密钥主体。
func netsarangChecksum(pre string) int {
	checkSum := 1
	for i := 0; i < len(pre); i++ {
		ch := pre[i]
		if ch == '-' || ch == '8' || ch == '9' {
			continue
		}
		place := int(ch - '0')
		checkSum = floorModNeg1000((9 - place) * checkSum)
	}
	checkSum = ((checkSum+int(pre[9]-'0'))%1000 + 1000) % 1000
	return checkSum
}

// floorModNeg1000 计算 x 对 -1000 的向下取整余数，值域 (-1000, 0]。
// x 为待取模的整数。
func floorModNeg1000(x int) int {
	r := x % 1000 // Go 余数符号跟随被除数
	if r > 0 {
		r -= 1000
	}
	return r
}
