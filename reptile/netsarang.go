package reptile

/**
 * netsarang.go 负责通过 mail.tm 临时邮箱获取 NetSarang 产品的下载地址：
 * 提交试用申请表单后等待邮件，从邮件正文解析令牌并换取最终下载链接，
 * 结果按天缓存在内存中，并提供每日自动刷新任务。
 */

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"tool-gin/mailtm"
	"tool-gin/utils"

	"github.com/PuerkitoBio/goquery"
)

const (
	// netsarangDomain 是 NetSarang 表单页与发信接口使用的域名。
	netsarangDomain = "xshell.com"
	// netsarangWaitTimeout 是单次等待下载邮件的超时时间。
	netsarangWaitTimeout = 30 * time.Second
	// netsarangRefreshInterval 是每日刷新任务的间隔。
	netsarangRefreshInterval = 24 * time.Hour
)

// netsarangProducts 是需要每日刷新的产品列表。
var netsarangProducts = []string{"xshell", "xftp", "xlpd", "xshellplus", "xmanager", "powersuite"}

// netsarangTokenRegex 匹配 NetSarang 邮件正文中的下载令牌链接。
var netsarangTokenRegex = regexp.MustCompile(`https://www\..*\.com/(.*)/downloading/\?token=(.*)`)

// defaultNetsarang 是包级默认实例，供接口处理器与每日任务使用。
var defaultNetsarang = NewNetsarangService(mailtm.NewClient(mailtm.DefaultBaseURL))

// ErrUnsupportedProduct 表示请求的产品不在 NetSarang 支持列表中。
var ErrUnsupportedProduct = errors.New("不支持的产品")

// NetsarangInfo 表示某产品的下载地址及获取时间。
type NetsarangInfo struct {
	Time time.Time
	Url  string
}

// NetsarangService 管理 mail.tm 账号与各产品下载地址的按天缓存。
type NetsarangService struct {
	mu         sync.Mutex
	cache      map[string]NetsarangInfo
	accountMu  sync.Mutex
	account    *mailtm.Account
	client     *mailtm.Client
	newAccount func(context.Context) (*mailtm.Account, error)
	now        func() time.Time
}

// NewNetsarangService 使用指定 mail.tm 客户端创建服务实例。
// client 为 mail.tm 客户端；为 nil 时不提供默认建号函数（测试可整体替换 newAccount）。
func NewNetsarangService(client *mailtm.Client) *NetsarangService {
	s := &NetsarangService{
		cache:  make(map[string]NetsarangInfo),
		client: client,
		now:    time.Now,
	}
	if client != nil {
		s.newAccount = client.NewAccount
	}
	return s
}

// NetsarangGetInfo 使用默认实例获取指定产品的下载地址。
// ctx 控制请求生命周期，product 为用户输入的产品名。
func NetsarangGetInfo(ctx context.Context, product string) (string, error) {
	return defaultNetsarang.GetInfo(ctx, product)
}

// StartNetsarangTasks 在后台启动默认实例的每日刷新任务。
// ctx 用于在退出时终止后台任务。
func StartNetsarangTasks(ctx context.Context) {
	go defaultNetsarang.startDailyRefresh(ctx)
}

// normalizeNetsarangProduct 归一化产品名，返回缓存键、表单页面产品名与是否支持。
// app 为用户输入的产品名（大小写、空格、连字符与下划线不敏感）。
func normalizeNetsarangProduct(app string) (cacheKey, productName string, ok bool) {
	key := strings.ToLower(strings.TrimSpace(app))
	key = strings.NewReplacer(" ", "", "-", "", "_", "").Replace(key)
	switch key {
	case "xshell":
		return "xshell", "xshell-download", true
	case "xftp":
		return "xftp", "xftp-download", true
	case "xlpd":
		return "xlpd", "xlpd-download", true
	case "xmanager":
		return "xmanager", "xmanager-download", true
	case "xshellplus":
		return "xshellplus", "xshell-plus-download", true
	case "powersuite", "xmanagerpowersuite":
		return "powersuite", "xmanager-power-suite-download", true
	default:
		return "", "", false
	}
}

// GetInfo 获取指定产品的下载地址，当日缓存命中时直接返回。
// ctx 控制请求生命周期，product 为用户输入的产品名。
func (s *NetsarangService) GetInfo(ctx context.Context, product string) (string, error) {
	cacheKey, productName, ok := normalizeNetsarangProduct(product)
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrUnsupportedProduct, product)
	}
	if url, hit := s.cachedURL(cacheKey); hit {
		return url, nil
	}
	var downloadURL string
	err := s.withAccount(ctx, func(account *mailtm.Account) error {
		actionURL, err := netsarangSendMail(account.Address(), productName)
		if err != nil {
			return err
		}
		waitCtx, cancel := context.WithTimeout(ctx, netsarangWaitTimeout)
		defer cancel()
		message, err := account.WaitMessage(waitCtx)
		if err != nil {
			return err
		}
		downloadURL, err = resolveNetsarangDownloadURL(message.Text, actionURL)
		return err
	})
	if err != nil {
		return "", err
	}
	s.storeURL(cacheKey, downloadURL)
	return downloadURL, nil
}

// withAccount 确保存在可用账号后执行 fn；若返回账号失效错误，则丢弃账号、重建并重试一次。
// ctx 控制建号流程，fn 为使用账号执行的业务逻辑。
func (s *NetsarangService) withAccount(ctx context.Context, fn func(*mailtm.Account) error) error {
	account, err := s.ensureAccount(ctx)
	if err != nil {
		return err
	}
	err = fn(account)
	if err == nil || !mailtm.IsAccountInvalid(err) {
		return err
	}
	s.dropAccount(account)
	account, err = s.ensureAccount(ctx)
	if err != nil {
		return err
	}
	return fn(account)
}

// ensureAccount 返回当前账号，不存在时通过 newAccount 创建。
// ctx 控制创建账号的生命周期。
func (s *NetsarangService) ensureAccount(ctx context.Context) (*mailtm.Account, error) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	if s.account != nil {
		return s.account, nil
	}
	if s.newAccount == nil {
		return nil, errors.New("未配置 mail.tm 客户端")
	}
	account, err := s.newAccount(ctx)
	if err != nil {
		return nil, err
	}
	s.account = account
	return account, nil
}

// dropAccount 仅当当前账号仍为 stale 时才清空，避免误删其他 goroutine 新建的账号。
// stale 为被判定失效的账号。
func (s *NetsarangService) dropAccount(stale *mailtm.Account) {
	s.accountMu.Lock()
	if s.account == stale {
		s.account = nil
	}
	s.accountMu.Unlock()
}

// cachedURL 查询当日缓存，命中时返回下载地址。
// cacheKey 为归一化后的产品缓存键。
func (s *NetsarangService) cachedURL(cacheKey string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	info, ok := s.cache[cacheKey]
	if !ok || info.Url == "" || !utils.DateEqual(s.now(), info.Time) {
		return "", false
	}
	return info.Url, true
}

// storeURL 加锁写入下载地址缓存。
// cacheKey 为缓存键，url 为最终下载地址。
func (s *NetsarangService) storeURL(cacheKey, url string) {
	s.mu.Lock()
	s.cache[cacheKey] = NetsarangInfo{Time: s.now(), Url: url}
	s.mu.Unlock()
}

// startDailyRefresh 立即刷新一次，之后每 24 小时刷新全部产品。
// ctx 用于终止循环。
func (s *NetsarangService) startDailyRefresh(ctx context.Context) {
	s.refreshAll(ctx)
	ticker := time.NewTicker(netsarangRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.refreshAll(ctx)
		}
	}
}

// refreshAll 逐个刷新全部产品的下载地址，单个产品失败仅记录日志。
// ctx 控制请求生命周期。
func (s *NetsarangService) refreshAll(ctx context.Context) {
	for _, product := range netsarangProducts {
		if ctx.Err() != nil {
			return
		}
		if _, err := s.GetInfo(ctx, product); err != nil {
			log.Println(err)
		}
	}
}

// netsarangSendMail 访问产品下载页并提交试用申请表单，返回后续查询下载地址的动作地址。
// address 为接收邮件的临时邮箱地址，productName 为页面产品名。
func netsarangSendMail(address, productName string) (string, error) {
	body, err := utils.HttpReadBody(http.MethodGet, "https://www."+netsarangDomain+"/zh/"+productName,
		utils.ContentTypeMFD, nil, nil)
	if err != nil {
		return "", err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	// 页面可能有多个表单，业务表单是带 novalidate 的最后一个
	form := doc.Find(`form[novalidate="novalidate"]`).Last()
	if form.Length() < 1 {
		return "", errors.New("没有找到提交表单")
	}
	inputs := form.Find(`input`)
	if inputs.Length() < 1 {
		return "", errors.New("没有找到请求数据")
	}
	action, ok := form.Find(`input[name="action"]`).Attr("value")
	if !ok {
		return "", errors.New("没有找到请求地址")
	}
	data := make(map[string]string, inputs.Length()+3)
	inputs.Each(func(_ int, selection *goquery.Selection) {
		// 提交按钮与 action 字段不随表单提交
		if typed, _ := selection.Attr("type"); typed == "submit" {
			return
		}
		name, hasName := selection.Attr("name")
		if !hasName || name == "action" {
			return
		}
		if value, hasValue := selection.Attr("value"); hasValue {
			data[name] = value
		}
	})
	data["user_name"] = address
	data["email"] = address
	data["productName"] = productName
	actionURL := "https://update." + netsarangDomain + action
	result, err := utils.HttpReadBodyJsonMap(http.MethodPost, actionURL, utils.ContentTypeMFD, data, nil)
	if err != nil {
		return "", err
	}
	okResult, ok := result["result"].(bool)
	if !ok || !okResult {
		return "", errors.New("邮箱发送失败！")
	}
	counter, ok := result["errorCounter"].(float64)
	if !ok || counter != 0 {
		return "", errors.New("邮箱发送失败！")
	}
	return actionURL, nil
}

// resolveNetsarangDownloadURL 从邮件正文中解析令牌链接并换取最终下载地址。
// text 为邮件正文，actionURL 为提交表单时返回的动作地址。
func resolveNetsarangDownloadURL(text, actionURL string) (string, error) {
	matches := netsarangTokenRegex.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return "", errors.New("获取token链接为空")
	}
	params := map[string]string{
		"md":       "checkDownload",
		"token":    matches[0][2],
		"language": netsarangLanguage(matches[0][1]),
	}
	result, err := utils.HttpReadBodyJsonMap(http.MethodPost, actionURL, utils.ContentTypeMFD, params, nil)
	if err != nil {
		return "", err
	}
	downlink, ok := result["downlink"].(string)
	if !ok || downlink == "" {
		return "", errors.New("没有获取到url")
	}
	// 将安装版地址替换为专业版下载地址
	return strings.Replace(downlink, ".exe", "r.exe", -1), nil
}

// netsarangLanguage 将邮件链接中的语言代码映射为下载接口的 language 参数。
// lang 为链接中的语言代码。
func netsarangLanguage(lang string) string {
	switch lang {
	case "en":
		return "2"
	case "ko":
		return "1"
	case "zh":
		return "3"
	case "ru":
		return "8"
	case "pt":
		return "9"
	default:
		return "en"
	}
}
