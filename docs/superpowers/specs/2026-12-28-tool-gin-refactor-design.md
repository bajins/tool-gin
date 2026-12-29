# tool-gin 全面整理设计（方案 C）

## 背景与意图

tool-gin 是 Gin + `go:embed` 的单二进制工具站，提供激活码生成（NetSarang、MobaXterm、Registry Workshop）、NetSarang 下载链接、NGINX 配置格式化、Navicat 下载地址与 `/svp` 订阅聚合。

当前 4 个 Python 脚本在启动时被复制到临时目录，每个请求再启动一次 `python` 进程执行，二进制因此强依赖目标机的 Python/pip。代码中还有大量不可达功能、未使用的工具函数与联网手动测试。本次整理要达到三个结果：

1. 所有原 Python 能力改为 Go 原生实现，二进制不再需要 Python 运行环境。
2. 删除确认不可达的代码与未使用依赖，消除并发缺陷与忙轮询。
3. 用离线自动化测试替换依赖外网的演示测试，使 `go test ./...` 可稳定运行。

## 目标

- 4 个脚本（`xshell_key.py`、`moba_xterm_Keygen.py`、`reg_workshop_keygen.py`、`nginxfmt.py`）逐项移植为 Go。
- 删除 `pyutils/`、`temp.go`、`utils/exec.go`、启动时临时目录复制与信号清理逻辑。
- 删除无路由的上传/下载处理器、24mail/临时邮箱实验代码、ChromeDP 版 NetSarang 下载链路、ChromeDP 演示函数、`FetchProtocolPattern`。
- 精简 `utils`，只保留实际使用的函数；移除仅测试使用的外部依赖 `github.com/felixstrobel/mailtm`。
- 重构 SVP 聚合、mailtm 客户端、路由与响应模型，保持抓取请求与页面行为不变。
- 修复已确认的缺陷：`netsarangMap` 无锁并发读写、mailtm 无间隔忙轮询、未检查的类型断言、MobaXterm 写入程序目录。

## 非目标

- 不改页面视觉与交互，不新增功能。
- 不移除 SVP 的 ChromeDP 浏览器兜底，不修改抓取目标 URL、请求参数、解析规则与合并内容。
- 不改 `go_pack_embed.sh` 中本地未提交的 linux/amd64 过滤，不改 `static/css/pure-min.css` 等未提交前端改动。
- 不执行 git commit，提交由用户确认后另行进行。
- 不做与本次无关的性能压测或架构迁移。

## 行为边界（对外契约）

| 接口/行为 | 现状 | 目标 |
|---|---|---|
| 成功 JSON | `{code:200,message,data}`，HTTP 200 | 保持不变 |
| 错误 JSON | 部分为 HTTP 200 + 业务码，部分 500 | 统一为真实 HTTP 状态（400/500）+ 同结构 JSON；同步给 `index.js` 三处 `$.ajax` 补 `error` 回调（读取 `xhr.responseJSON.message`，必要时关闭 loading） |
| `POST /getKey` 未知 company | 200 空响应 | 400 + 中文错误消息 |
| MobaXterm 激活文件 | 写入程序目录 `Custom.mxtpro` 再下载 | 内存生成 zip 直接以附件下载，同文件名，不落盘 |
| `POST /nginx-format-py` | Python 格式化 | `POST /nginx-format`；`GET /nginx-format` 为页面；同步 `index.js` |
| `GET /svp` | 成功 base64；失败把 panic 文本当 200 返回 | 成功 200 text/base64；失败 500 text；首次刷新未完成且无缓存时返回 500 |
| 激活码格式 | 固定格式 + 随机段 | 格式与校验规则不变；随机段每次不同属正常 |
| nginxfmt 输出 | Python 算法 | 与 Python 在黄金样本上逐字节一致 |

## 技术方案

### 1. 新包 `keygen`

文件：`keygen/netsarang.go`、`keygen/moba.go`、`keygen/registryworkshop.go`，测试同目录。

- `NetsarangKey(product string, version int) (string, error)`
  - 接受页面提交的产品名（大小写不敏感，含 `xshellplus`/`xshell plus`/`powersuite` 等别名），归一化规则与原 controller 一致。
  - 产品码、发布日期表、校验和算法逐项移植；发布日期校验保留。
  - 内部纯函数 `netsarangKey(product, version, issueDate, randomSuffix)` 便于确定性测试；公开函数用 `math/rand` 生成 0–999 随机段。
- `MobaXtermLicense(major, minor int) ([]byte, error)`
  - 移植变体 Base64（小端 24 位块）、XOR 加密与许可证字符串格式。
  - 用户 `woytu`、类型 Professional、数量 1（与原脚本一致）。
  - 返回 zip 字节（内含 `Pro.key`），由 handler 直接下载；不再写文件。
- `RegistryWorkshopCode(count int) (string, error)`
  - 移植 `p/q/d/n`、PKCS#1 v1.5 私钥填充与 RSA 私钥运算（`math/big`）。
  - 数量范围 1–500，越界返回错误。
  - 内部纯函数接受 4 字节随机数，便于测试。

### 2. 新包 `nginxfmt`

- `Format(contents string) string`，逐函数移植 `strip_line`、`count_multi_semicolon`、`multi_semicolon`、变量/括号模板标签、`clean_lines`、`join_opening_bracket`、`perform_indentation` 与空行规整。
- 实现前先用当前 Python 脚本生成黄金样本，测试逐字节比对。
- 注意：Go 正则 `\w` 仅 ASCII，nginx 变量名为 ASCII，语义一致；`${ var }` 规整行为保持一致。
- 输出统一使用 LF、末尾一个换行，对应 Python `format_config_contents` 的返回值；不复刻 Windows 下 stdout 的 CRLF 转换与 CLI `print` 额外附加的空行。

### 3. SVP 聚合重构（`reptile`）

- 引入可测试的聚合器：

  ```go
  type Source struct {
      Name      string
      Fetch     func(context.Context) (string, error)
      KeepAlive func(context.Context) error // 可选，仅需要会话保活的来源设置
  }

  type Aggregator struct { /* TTL、缓存、各来源上次结果、refreshing、UA 懒加载 */ }

  func NewAggregator(ttl time.Duration, sources ...Source) *Aggregator
  func (a *Aggregator) Get(ctx context.Context) (string, error) // 返回 base64
  func (a *Aggregator) StartKeepAlive(ctx context.Context)      // 每 20 分钟调用带 KeepAlive 的来源
  ```

- 生命周期：
  - 取消包级 `init` 中的网络请求与定时器；UA 改为首次使用时 `sync.Once` 拉取（15s 超时，失败回退 `utils.UserAgent`）。
  - 保活由 `run` 显式启动并携带可取消的 context；只对设置了 `KeepAlive` 的来源执行（目前仅 DP1 的 cookie 保活），不做全量刷新。
  - 不做启动预取：首个 `/svp` 请求照旧触发刷新。
- 刷新语义：
  - TTL 内直接返回缓存。
  - 已有一个刷新进行中：返回旧缓存；旧缓存为空则返回 `ErrRefreshing`。
  - 各来源并发抓取；某来源报错或返回空时保留该来源上一次成功结果（与原 `sync.Map` 只写非空值一致）。
  - 合并顺序按来源注册顺序（原 `sync.Map.Range` 顺序随机，输出行序可能变化；去重后内容集合一致）。
  - 合并结果为空返回 `ErrNoContent`。
- 各来源函数改为 `func(ctx context.Context) (string, error)`：HTTP 使用 resty `SetContext`，浏览器兜底把 ctx 传入 `runInBrowser`；去掉 panic，错误向上返回。
- 删除 `FetchProtocolPattern` 及其测试；保留静态 `schemeReg`。

### 4. mailtm 精简与 Netsarang 服务

`mailtm` 只保留生产用到的能力：

- 可注入 base URL 的 `Client`（默认 `https://api.mail.tm`，`http.Client` 带超时）。
- `NewAccount(ctx)`、`Account.Address()`、`Account.WaitMessage(ctx)`。
- `WaitMessage` 用 ticker 每 3 秒轮询，ctx 结束返回错误；替换现有无间隔忙轮询。
- HTTP 非 2xx 返回带状态码的 `APIError`，401/403/404 归类为账号失效。
- 删除登录、删除账号/邮件、标记、附件等未使用 API。

`reptile/netsarang.go` 改为服务对象：

- `NetsarangService` 持互斥锁保护 `map[string]NetsarangInfo`；`GetInfo(ctx, product)` 先查当日缓存，再发邮件、等邮件、解析 token、请求下载地址并写缓存。
- 临时邮箱账号懒创建（互斥 + 失败不缓存），不再在包初始化时联网。
- 等待消息遇到账号失效（401/403/404）时丢弃缓存账号、重新创建并重发邮件，整个流程最多重试一次；其余错误直接返回。
- 每日预取改为 `StartDailyRefresh(ctx)`，由 `run` 显式启动；首次立即执行，此后每 24 小时一次。
- 所有 `.(bool)`/`.(float64)`/`.(string)` 改为安全断言并返回错误。
- 邮件等待超时（30s）后返回明确错误，不再对空邮件继续正则匹配。

### 5. 路由与响应模型

- 删除 `router.go` 的自定义 `Context`/`Engine`/`CustomRouterGroup`，handler 统一为 `func(c *gin.Context)`。
- `newRouter() *gin.Engine` 负责中间件、模板、静态资源与路由注册，供 `run()` 与 `httptest` 复用。
- `result.go` 精简为 `Response`、`respondOK`、`respondError`；删除 `MsgFlags`、`GetMsg`、`Result`、`BindAndValidate`、`ErrorByCode`。
- 路由：

  ```text
  GET  /                  首页
  POST /getKey            激活码（net-sarang / mobatek / torchsoft）
  POST /SystemInfo        系统信息
  POST /getXshellUrl      NetSarang 下载地址
  GET  /nginx-format      格式化页面
  POST /nginx-format      在线格式化
  GET|POST /navicat       Navicat 下载地址（保持 Any，首页为 GET 链接，handler 兼容 query/form）
  GET  /svp               订阅聚合
  GET  /svp/:id           订阅聚合（兼容原路径，参数不使用）
  ```

- 删除 `Authorize`、`Cors`、`TokenSalt`、`getClientIP`、上传/下载相关常量与函数。
- `main.go` 简化为设置日志后调用 `run()`；删除信号处理、临时目录清理与注释块。
- `app.go` 的 `go:embed` 改为只嵌入 `static`；删除启动时 `CreateTmpFiles`。

### 6. utils 精简

只保留实际被引用的函数：

- `utils/http.go`：`UserAgent`、内容类型常量、`HttpRequest`、`HttpReadBody`、`HttpReadBodyString`、`HttpReadBodyJsonMap`；删除 `HttpClient` 结构体、`DownFile`、`HttpProxyGet`、`FetchAll`、JSON 数组/对象变体。
- `utils/string.go`：`IsStringEmpty`、`ToUpper`；随机小写/混合字符串移到 SVP 包内部使用。
- `utils/time.go`：`DateEqual`。
- `utils/scheduler.go`：`SchedulerIntervalsTimer`、`SchedulerFixedTicker`（如重构后可直接用 ticker，则一并删除）。
- 删除 `exec.go`、`encrypt.go`、`bytes.go`、`file.go`、`map.go`、`object.go`、`array.go`、`number.go`、`stringbuffer.go`、`stringjoiner.go`、`utils.go`。
- `utils_test.go` 只保留针对保留函数的测试。

### 7. 前端与文档

- `static/js/index.js`：
  - 在线格式化地址改为 `/nginx-format`；错误提示字段由 `result.msg` 修正为 `result.message`。
  - 为 `/getKey`、`/getXshellUrl`、`/nginx-format` 三处 `$.ajax` 补 `error` 回调：读取 `xhr.responseJSON.message` 弹出提示，`/getXshellUrl` 同时关闭 loading 遮罩。
- `README.md`：补充“所有工具为 Go 原生实现，无需 Python 环境”说明；其余使用方式不变。

### 8. 删除清单

- `pyutils/`（4 个脚本 + `py_test.go`）
- `temp.go`、`router.go`
- `utils/exec.go`、`utils/encrypt.go`、`utils/bytes.go`、`utils/file.go`、`utils/map.go`、`utils/object.go`、`utils/array.go`、`utils/number.go`、`utils/stringbuffer.go`、`utils/stringjoiner.go`、`utils/utils.go`
- `reptile/mail.go`、`reptile/mail_test.go`、`reptile/reptile_test.go`（联网演示测试）
- `reptile/chromedp.go` 中未使用的 `Apply`、`listenForNetworkEvent`、`visitWeb`、`Screenshot`、`DoCrawler`、`EvalJS`
- `reptile/netsarang.go` 中 ChromeDP 链路与 `reptile/mail.go` 中 24mail/临时邮箱方法
- `controller.go` 中上传/下载处理器与 `getClientIP`
- `app.go` 中 `Authorize`、`Cors`、`TokenSalt`、`EmbedDir`、启动临时文件逻辑
- `go.mod` 中 `github.com/felixstrobel/mailtm`（测试删除后 `go mod tidy` 移除）

## 测试策略（TDD + 黄金样本）

全部测试离线可重复：

1. `keygen/netsarang_test.go`
   - 纯函数固定随机段后的 key 精确匹配；校验和自校验；各产品/别名映射；非法产品、早于发布日期、未来日期报错。
2. `keygen/moba_test.go`
   - 生成 zip → 读取 `Pro.key` → 变体 Base64 解码 → XOR 解密，断言许可证字符串结构；同一输入输出确定。
3. `keygen/registryworkshop_test.go`
   - 生成结果 hex 解码 → 用公钥指数 `e` 做 RSA 公开运算 → 断言 PKCS#1 前缀与载荷包含 `woytu\n<count>\n`；数量越界报错。
4. `nginxfmt/formatter_test.go`
   - 黄金样本：基础 server/location、注释、引号内分号、`${var}`、`rewrite`、多重分号、嵌套括号、空行规整；输出逐字节比对；末尾换行。
5. `reptile/svp_test.go`
   - 假来源：合并/去重/base64、TTL 命中、刷新中返回旧缓存、来源报错保留旧值、全部为空返回错误、合并顺序稳定。
6. `mailtm` 测试
   - `httptest.Server` 模拟 domains/accounts/messages；断言账号创建、轮询收到消息、ctx 超时返回错误、3 秒间隔（注入短间隔）。
7. handler 测试
   - `httptest` + `newRouter()`：`/getKey` 三类公司成功与参数错误（断言真实 4xx/5xx）、`/nginx-format` POST、`/SystemInfo`、`/navicat` GET 与 POST。
8. 冒烟测试（人工执行，不纳入 CI）
   - 启动二进制 → curl 各接口；MobaXterm 响应解压检查 `Pro.key`；`/svp` 真实抓取一次；确认无 Python 环境仍可运行；页面在 4xx/5xx 时能弹出错误提示且 loading 正常关闭。

## 实施顺序

1. 生成并保存 nginxfmt 黄金样本；记录 Python 版各激活码输出样本（结构校验用）。
2. `keygen` 三算法 + 测试；改造 `GetKey` handler；MobaXterm 改内存下载。
3. `nginxfmt` + 黄金测试；改造路由与 `index.js`；删除 `pyutils/`、`temp.go`、`utils/exec.go` 与 embed/init。
4. `utils` 精简、`router.go`/`result.go` 重构、删除不可达 handler。
5. `mailtm` 精简 + Netsarang 服务重构 + 并发修复。
6. SVP 聚合器重构；删除实验代码与联网测试；删除外部 mailtm 依赖。
7. `main.go`/`app.go`/README 收尾。
8. 全量验证：`gofmt -l .`、`go vet ./...`、`go build ./...`、`go test ./...`、冒烟。

## 验证与完成定义

- `gofmt -l .` 无输出；`go vet ./...`、`go build ./...` 无错误。
- `go test ./...` 全部通过且不访问外网。
- 生产代码中 `python`/`pyutils` 引用为 0。
- 无 Python 环境下启动并完成各接口冒烟。
- `docs/` 中保留本设计与后续实施计划。

## 风险与应对

| 风险 | 应对 |
|---|---|
| nginxfmt 移植行为漂移 | 先冻结 Python 黄金输出，逐字节回归 |
| SVP 抓取依赖外网，重构后难验证 | 只改错误传递与缓存模型，请求/解析不变；聚合器用假来源测试；真实抓取仅冒烟 |
| 激进删除误删未来要用的代码 | 删除前用引用扫描确认无路由/无调用；代码保留在 git 历史 |
| mail.tm 账号过期或接口变更 | 账号懒创建；401/403/404 触发重建并重试一次；其余错误返回明确消息；不阻塞启动 |
| 前端与后端路径不同步 | `/nginx-format` 路由与 `index.js` 同步修改，同一二进制内嵌发布 |

## 方案记录

- 已比较：A 全面整理（Python + 主要死代码 + 关键修复）、B 保守（仅 Python 相关）、C 激进（A + SVP/mailtm/路由/错误模型重构）。
- 用户选择 C；不可达功能代码直接删除。
- 取舍：SVP 保留 ChromeDP 兜底以维持抓取成功率；其余以可离线验证的重构为主，避免无谓的网络行为变更。
