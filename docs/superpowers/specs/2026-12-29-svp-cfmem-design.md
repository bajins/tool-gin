# SVP 新增 cfmem 来源设计

## 背景与目标

在 SVP 聚合器中新增 cfmem 来源：抓取 `https://www.cfmem.com/free-subscription`，取
`#choices > div > div:nth-child(3) > div > a` 的 href（当前为
`https://nodebuf.com/node-sub/<hash>/v2ray`，返回按行分隔的明文节点链接），解析后并入现有聚合结果。

## 方案选择

- 方案 A（采用）：新增独立 `Source{Name: "cfmem"}` 注册到 `defaultAggregator`，goquery 静态解析页面后直连取订阅内容。
  与现有五来源结构一致，由聚合器统一过滤、去重、缓存。
- 方案 B：并入现有来源。各来源抓取目标与内容格式不同，合并会增加耦合，放弃。
- 方案 C：浏览器兜底。页面 href 已在静态 HTML 中、订阅响应为纯文本，无需 chromedp，放弃。

## 设计

- `reptile/svp_instance.go` 新增 `getSvpCfmem(ctx)`，委托给接收页面 URL 的 `fetchSvpCfmem(ctx, pageURL)`，便于 `httptest` 离线测试。
- 流程：
  1. resty GET 页面（30s 超时，UA 使用 `utils.UserAgent`，避免触发 `userAgent()` 联网），`goquery` 解析选择器取 href；缺失返回错误。
  2. 解析 `#subscriptions` 的 `data-expires`（Unix 毫秒）；已过期直接返回空串、不发起订阅请求。
  3. GET 订阅地址；响应含 `://` 按明文逐行返回，否则尝试标准/URL Base64 解码并校验含 `://`。
- `reptile/svp.go` 的 `defaultAggregator` 末尾注册 `Source{Name: "cfmem", Fetch: getSvpCfmem}`。

## 非目标

- 不处理 mihomo / sing-box 两种格式。
- 不改动现有来源、过滤去重与缓存逻辑。
- 不新增依赖，不使用浏览器。

## 验证

- 黄金 HTML 样本放 `reptile/testdata/`，离线验证选择器提取与过期判断。
- `httptest` 覆盖完整抓取流程、明文与 Base64 两种订阅响应、选择器缺失报错。
- `gofmt -l .`、`go vet ./...`、`go build ./...`、`go test -count=1 ./...`。
