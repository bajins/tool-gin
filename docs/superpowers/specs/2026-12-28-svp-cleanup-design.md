# SVP 抓取模块清理设计（方案 B）

## 目标

清除 `reptile/svp.go`、`reptile/svp_instance.go`、`reptile/svp_mail_decode.go` 三个文件的死代码与冗余，修复 5 个明确缺陷，正常抓取行为保持不变。

## 范围

| 文件 | 改动 |
|------|------|
| svp.go | 删除 `RequestCounter` 与注释块；`vnVersion` 初始化加固（默认 UA、15s 超时、安全类型断言）；`GetSvpAll` 去掉未使用的 `id` 参数并修复并发 nil panic；删除 `httpsRegex` 改用 `strings.Contains(str, "://")`；保留 `FetchProtocolPattern` |
| controller.go | `GetSvp` 去掉未使用的 `id` 参数处理，直接调用 `reptile.GetSvpAll()` |
| svp_instance.go | 删除注释块、`fmt.Printf` 调试行、未使用的 `ckb`；`active bool` 改名 `keepAlive bool`；删除 base64 `len%4` 冗余检查；`getSvpYouneed` 每 goroutine 独立 `client.R()`（消除 resty Request 并发共享）；`Asia/Shanghai` 时区提升为包级初始化 |
| svp_mail_decode.go | 删除死代码 `processNode` + `DecodeCloudflareEmails` 及 `golang.org/x/net/html` import；`log.Fatalf` 改 `log.Printf` 并返回空串；`pre.Html()` 二次解析简化为 `pre.Text()`；三个正则提升为包级变量；`isLatestTimeSimple` 内联；`youneedTodayLinks` 用 `strconv.Itoa` |

## 非目标

- 不改变抓取目标、请求参数、URL、解析规则、结果合并逻辑
- 不重构 panic + recover 错误模型
- 不新增第三方依赖
- 不改动 `FetchProtocolPattern` 及其测试

## 行为边界

- 正常路径：`GetSvpAll` 输出逐字节一致
- 崩溃路径：并发首次刷新返回空串而非 panic；init 请求失败用默认 UA 而非 panic；HTML 解析失败不退出进程
- `httpsRegex` 改为 `Contains("://")` 后，`ftp://` 开头的字符串不再被误加 `http://` 前缀

## 验证

`gofmt -l reptile/`、`go vet ./reptile/`、`go build ./...`、新增离线纯函数测试（锁定重构前后行为）、`go test ./reptile/ -run <离线用例>`。
