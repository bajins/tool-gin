package reptile

/**
 * netsarang.go 负责通过临时邮箱获取 NetSarang 产品的下载地址：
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
	"tool-gin/tempmail"
	"tool-gin/utils"

	"github.com/PuerkitoBio/goquery"
)

const (
	// netsarangWaitTimeout 是单次等待下载邮件的超时时间。
	netsarangWaitTimeout = 30 * time.Second
	// netsarangRefreshInterval 是每日刷新任务的间隔。
	netsarangRefreshInterval = 24 * time.Hour
	// netsarangFormType 是下载页中试用申请表单的标识。
	netsarangFormType = "downloads.eval-request"
)

// 站点与下载接口的基础地址，测试中可替换为本地服务地址。
var (
	netsarangSiteBaseURL        = "https://www.xshell.com"
	netsarangDownloadAPIBaseURL = "https://api.netsarangapi.com"
)

// netsarangProducts 是需要每日刷新的产品列表。
var netsarangProducts = []string{"xshell", "xftp", "xlpd", "xshellplus", "xmanager", "powersuite"}

// netsarangTokenRegex 匹配 NetSarang 邮件正文中的令牌链接，捕获 token 参数原文。
var netsarangTokenRegex = regexp.MustCompile(`https://www\.xshell\.com/[a-z]+/downloading/\?token=([^\s"'<>]+)`)

// defaultNetsarang 是包级默认实例，供接口处理器与每日任务使用。
var defaultNetsarang = NewNetsarangService(tempmail.NewClient(tempmail.DefaultBaseURL))

// ErrUnsupportedProduct 表示请求的产品不在 NetSarang 支持列表中。
var ErrUnsupportedProduct = errors.New("不支持的产品")

// NetsarangInfo 表示某产品的下载地址及获取时间。
type NetsarangInfo struct {
	Time time.Time
	Url  string
}

// NetsarangService 管理临时邮箱账号与各产品下载地址的按天缓存。
type NetsarangService struct {
	mu         sync.Mutex
	cache      map[string]NetsarangInfo
	accountMu  sync.Mutex
	account    *tempmail.Account
	client     *tempmail.Client
	newAccount func(context.Context) (*tempmail.Account, error)
	now        func() time.Time
}

// NewNetsarangService 使用指定临时邮箱客户端创建服务实例。
// client 为临时邮箱客户端；为 nil 时不提供默认建号函数（测试可整体替换 newAccount）。
func NewNetsarangService(client *tempmail.Client) *NetsarangService {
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
	err := s.withAccount(ctx, func(account *tempmail.Account) error {
		if err := netsarangSendMail(account.Address(), productName); err != nil {
			return fmt.Errorf("提交试用申请失败: %w", err)
		}
		waitCtx, cancel := context.WithTimeout(ctx, netsarangWaitTimeout)
		defer cancel()
		message, err := account.WaitMessage(waitCtx)
		if err != nil {
			return fmt.Errorf("等待下载邮件失败: %w", err)
		}
		downloadURL, err = resolveNetsarangDownloadURL(message.Text)
		if err != nil {
			return fmt.Errorf("解析下载地址失败: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("netsarang %s: %w", cacheKey, err)
	}
	s.storeURL(cacheKey, downloadURL)
	return downloadURL, nil
}

// withAccount 确保存在可用账号后执行 fn；若返回账号失效错误，则丢弃账号、重建并重试一次。
// ctx 控制建号流程，fn 为使用账号执行的业务逻辑。
func (s *NetsarangService) withAccount(ctx context.Context, fn func(*tempmail.Account) error) error {
	account, err := s.ensureAccount(ctx)
	if err != nil {
		return err
	}
	err = fn(account)
	if err == nil || !tempmail.IsAccountInvalid(err) {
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
func (s *NetsarangService) ensureAccount(ctx context.Context) (*tempmail.Account, error) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	if s.account != nil {
		return s.account, nil
	}
	if s.newAccount == nil {
		return nil, errors.New("未配置临时邮箱客户端")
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
func (s *NetsarangService) dropAccount(stale *tempmail.Account) {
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
			log.Println("刷新 NetSarang 下载地址失败:", err)
		}
	}
}

// netsarangSendMail 访问产品下载页并提交试用申请表单。
// address 为接收邮件的临时邮箱地址，productName 为页面产品名。
func netsarangSendMail(address, productName string) error {
	body, err := utils.HttpReadBody(http.MethodGet, netsarangSiteBaseURL+"/zh/"+productName,
		utils.ContentTypeMFD, nil, nil)
	if err != nil {
		return err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return err
	}
	form := doc.Find(`form[data-form-type="` + netsarangFormType + `"]`).First()
	if form.Length() < 1 {
		return errors.New("没有找到提交表单")
	}
	actionURL, ok := form.Attr("action")
	if !ok || strings.TrimSpace(actionURL) == "" {
		return errors.New("没有找到请求地址")
	}
	data := make(map[string]string)
	form.Find(`input`).Each(func(_ int, selection *goquery.Selection) {
		typed, _ := selection.Attr("type")
		if typed == "submit" {
			return
		}
		// 未勾选的复选框不随表单提交
		if typed == "checkbox" {
			if _, checked := selection.Attr("checked"); !checked {
				return
			}
		}
		name, hasName := selection.Attr("name")
		if !hasName {
			return
		}
		if value, hasValue := selection.Attr("value"); hasValue {
			data[name] = value
		}
	})
	formType, _ := form.Attr("data-form-type")
	data["formType"] = formType
	data["name"] = netsarangApplicantName(address)
	data["email"] = address
	if _, hasCompany := data["company"]; !hasCompany {
		data["company"] = ""
	}
	result, err := utils.HttpReadBodyJsonMap(http.MethodPost, actionURL, utils.ContentTypeAXWFU, data, nil)
	if err != nil {
		return err
	}
	okResult, ok := result["result"].(bool)
	if !ok || !okResult {
		return errors.New("邮箱发送失败！")
	}
	counter, ok := result["errorCounter"].(float64)
	if !ok || counter != 0 {
		return errors.New("邮箱发送失败！")
	}
	return nil
}

// netsarangApplicantName 从邮箱地址提取申请人名称，取本地部分用于表单 name 字段。
// address 为临时邮箱地址。
func netsarangApplicantName(address string) string {
	if at := strings.IndexByte(address, '@'); at > 0 {
		return address[:at]
	}
	return "user"
}

// resolveNetsarangDownloadURL 从邮件正文中解析令牌链接并换取最终下载地址。
// text 为邮件正文。
func resolveNetsarangDownloadURL(text string) (string, error) {
	match := netsarangTokenRegex.FindStringSubmatch(text)
	if len(match) < 2 {
		return "", errors.New("获取token链接为空")
	}
	apiURL := netsarangDownloadAPIBaseURL + "/d/d/" + match[1]
	result, err := utils.HttpReadBodyJsonMap(http.MethodGet, apiURL, utils.ContentTypeMFD, nil, nil)
	if err != nil {
		return "", err
	}
	if okResult, ok := result["result"].(bool); ok && !okResult {
		return "", errors.New("没有获取到url")
	}
	downlink, ok := result["downlink"].(string)
	if !ok || downlink == "" {
		return "", errors.New("没有获取到url")
	}
	// 将安装版地址替换为专业版下载地址
	return strings.Replace(downlink, ".exe", "r.exe", -1), nil
}
