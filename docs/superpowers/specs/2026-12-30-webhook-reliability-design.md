# Webhook 部署可靠性设计

- 日期：2026-12-30
- 状态：待实现
- 参考实现：`E:\projects\webhook-go`（部署执行可靠性部分）

## 意图

tool-gin 的 webhook 子系统已覆盖 10 个代码托管平台的事件识别与验签，但部署执行层仍是初版：命令无超时、队列无上限、进程无优雅退出、配置写坏即全局 500。参考项目 webhook-go 在同样的「收到 push → 执行部署脚本」场景下，围绕**部署执行可靠性**做了完整设计（命令超时、`WaitDelay`、按仓库队列上限、两阶段优雅退出、配置原子快照）。本次把这些能力引入 tool-gin 的执行层，同时保持其平台覆盖与响应语义不变。

## 目标

1. 单条部署命令带超时，超时后中断命令并以「部署超时」记入仓库日志，不阻塞队列。
2. 默认 shell runner 设置 `WaitDelay`，防止后台进程持有输出管道导致命令永久等待。
3. 部署队列有容量上限，满时立即拒绝（HTTP 429），不阻塞请求。
4. 进程收到 `SIGINT`/`SIGTERM` 后：先关 HTTP（含在途请求），再排空部署队列；预算用尽时中断在途命令退出。
5. webhook 配置改为原子快照：每次请求热加载，失败保留上一份；启动时尝试加载并打印仓库列表（不阻断启动）。
6. `logfile` 增加路径安全校验：拒绝绝对路径、盘符与 `..` 路径段。
7. 所有测试保持离线、可重复。

## 非目标

- 不引入失败重试与退避（重试对非幂等脚本有风险，未获确认）。
- 不改变「任一命令失败后继续执行后续命令」的现有语义。
- 不改为每仓库独立队列（全局单队列串行已满足当前规模）。
- 不给 `http.Server` 增加 `ReadTimeout`/`WriteTimeout`/`IdleTimeout`（会误伤 OCR/PDF 等长耗时接口）。
- 不改变平台识别、验签、响应体结构与既有 400/401/404/500 语义。

## 约束

- 仅使用标准库，不新增依赖。
- 默认 runner 通过 `sh` 执行脚本，测试一律注入 Runner，不依赖本机 `sh`。
- Windows 开发、Linux 部署：路径校验使用 `filepath.IsAbs` 与 `filepath.VolumeName`，行为随平台而正确。
- 现有包级 seam 模式（`webhookTasks`、`webhookConfigPath`、包级函数变量）保持不变，测试通过替换包级变量注入。

## 方案选择

### 决策 1：队列内部实现（选定 A）

- **A. 带缓冲 channel + 按需启动 worker（选定）**：容量即 `cap(tasks)`，拒绝用 `select`+`default`，关闭与排空用 `close(tasks)`，无 worker 重启竞争；worker 在首次成功入队时启动，空闲队列不占 goroutine。代价：`queue_test.go` 的 idle 辅助改为轮询 pending 计数。
- B. 保留 mutex + 切片，追加 capacity/closed/ctx/waitgroup：改动小，但关闭与「worker 空闲即退出」的交互需要额外的 done 通道，状态组合多，易错。

### 决策 2：配置快照接线（选定 A）

- **A. 路径无关的 `Store`（选定）**：`NewStore()` 无参，`Reload(path)` 每次请求传入路径，`Get()` 读 `atomic.Pointer[Config]`。包级初始化不依赖尚未解析的 flag；测试只需重置 Store。
- B. Store 构造时绑定路径（webhook-go 式）：`-webhook-config` 在包初始化时尚未解析，必须在 `run()` 里构造并替换包级变量，接线绕且容易漏。

### 决策 3：关闭预算与响应码（按推荐执行）

- 优雅退出使用**单一 30s 预算**，HTTP 关闭与队列排空共享 deadline，对齐 Kubernetes 默认 `terminationGracePeriodSeconds=30`；不采用 webhook-go 的 30s+30s（最坏 60s）。
- 队列满返回 **429**；服务关闭中返回 **503**（两者平台侧都会记录失败并允许重投）。
- 命令超时默认 **10 分钟**，新增 `-webhook-timeout` 参数；队列容量固定 **100**，不新增参数。
- 超时日志与普通失败区分。

## 详细设计

### webhook/queue.go（重构）

```go
// Runner 执行单个脚本；ctx 负责超时与取消。
type Runner func(ctx context.Context, scriptPath string) (output string, err error)

// Options 控制队列行为，零值字段使用默认值。
type Options struct {
    Capacity       int           // 队列容量，默认 100
    CommandTimeout time.Duration // 单条命令超时，默认 10m
}

var (
    ErrQueueFull   = errors.New("webhook: deploy queue is full")
    ErrQueueClosed = errors.New("webhook: deploy queue is closed")
)

func NewQueue(logDir string, run Runner, now func() time.Time, opts Options) *Queue
func (q *Queue) Enqueue(task Task) error
func (q *Queue) Shutdown(ctx context.Context) error
```

内部结构：`tasks chan Task`（容量取自 Options）、`ctx/cancel`（队列生命周期）、`timeout`、`pending atomic.Int64`（已入队未完成计数，供测试等待）、`mu` + `closed` + `started`、`wg`。

- `Enqueue`：持锁检查 `closed`（→ `ErrQueueClosed`）；`pending.Add(1)` 后 `select` 非阻塞发送，失败回减并返回 `ErrQueueFull`；首次成功入队时启动 worker（`wg.Add(1)` + goroutine）。
- `worker`：`for task := range q.tasks`；每轮先查 `q.ctx.Err()`，已取消则丢弃剩余任务退出；`runTask` 后 `pending.Add(-1)`。
- `Shutdown`：持锁置 `closed` 并 `close(tasks)`（重复调用安全）；等待 `wg`，`ctx` 到期则 `cancel()` 中断在途命令后再等 worker 退出并返回 `ctx.Err()`。
- `runTask`：逐条命令执行，保持「失败后继续」；每条命令 `context.WithTimeout(q.ctx, q.timeout)`，命令间若 `q.ctx` 已取消则停止；命令输出始终先落日志。结果分三类记录：
  - `ctx.Err() == context.DeadlineExceeded` → 「部署超时（超过 %s）：%s」；
  - `q.ctx.Err() != nil`（服务关闭取消）→ 「部署中断：服务关闭 %s」；
  - 其他错误 → 沿用「部署失败：%s %s」；成功沿用「部署成功：%s」。
- worker 因队列取消而丢弃剩余任务时，逐条记「任务未执行：服务关闭」，避免审计缺口。
- `appendLog`：创建目标日志文件的父目录（`MkdirAll(filepath.Dir(path))`）而不是只创建 `logDir`，保证允许的相对子目录（如 `team/deploy.log`）真正可写。
- 默认 Runner：`exec.CommandContext(ctx, "sh", absPath)` + `cmd.WaitDelay = 2 * time.Second`（常量 `commandWaitDelay`），`CombinedOutput`。

### webhook/config.go（增量）

- 现有校验（secret 非空、commands 非空、provider 合法）与整体拒绝语义不变。
- `logfile` 为空时先填默认 `webhook.log`，随后校验 `validLogName`：
  - 拒绝空串、`filepath.IsAbs`、`filepath.VolumeName != ""`；
  - 按 `/` 与 `\` 拆分，任一段为 `..` 即拒绝；
  - `filepath.Clean(name) == "."` 拒绝（指向日志目录本身）。
- 允许相对子目录（如 `team/deploy.log`），与现有 `filepath.Join(logDir, logfile)` 行为一致。
- 新增 `func (c Config) RepoNames() []string`：返回排序后的仓库键，供启动日志使用，不含 secret。

### webhook/store.go（新增）

```go
type Store struct { current atomic.Pointer[Config] }

func NewStore() *Store
func (s *Store) Reload(path string) error // 成功原子替换快照；失败保留上一份
func (s *Store) Get() (Config, bool)      // 从未成功加载时 ok=false
```

### controller.go（接线）

- `webhookEnqueuer` 接口改为：

```go
type webhookEnqueuer interface {
    Enqueue(task webhook.Task) error
    Shutdown(ctx context.Context) error
}
```

- 包级默认队列改为 `webhook.NewQueue("logs", nil, nil, webhook.Options{})`（零值即默认 10m/100）。
- 新增包级 `var webhookConfigs = webhook.NewStore()`。
- `Webhook` handler：
  - 每请求 `webhookConfigs.Reload(*webhookConfigPath)`，失败仅记录「重载 webhook 配置失败，沿用上一份快照」并继续；
  - `Get()` 无快照时返回 500（首次即配置缺失/损坏）；
  - 入队错误映射：`ErrQueueFull` → 429「部署队列已满，请稍后重试」；其余（`ErrQueueClosed`）→ 503「服务正在关闭，暂不接收部署任务」；
  - 入队成功仍返回 200 与现有文案。

### app.go（生命周期）

- 新增 flag：`-webhook-timeout`（duration，默认 `10m`）；`run()` 开头 `Port()` 解析后校验 `<= 0` 直接 `log.Fatal`。
- `run()` 顺序：
  1. `Port()` 解析参数；
  2. 用 `webhook.Options{CommandTimeout: *webhookTimeout}` 重建 `webhookTasks`；
  3. 启动时 `webhookConfigs.Reload(*webhookConfigPath)`，成功打印 `RepoNames()`，失败记录「收到请求时会重试」；不阻断启动；
  4. 现有 reptile/OCR 初始化；
  5. `http.Server{Addr, Handler: newRouter(), ReadHeaderTimeout: 10s}` 启动，`ListenAndServe` 放入 goroutine；
  6. `signal.Notify` 监听 `os.Interrupt` 与 `syscall.SIGTERM`；收到信号后创建 30s 共享 context，依次 `srv.Shutdown(ctx)`、`webhookTasks.Shutdown(ctx)`，各自超时仅记录日志；
  7. `ListenAndServe` 返回非 `http.ErrServerClosed` 错误时 `log.Fatal`。
- 移除 `router.Run(Port())` 调用（`newRouter()` 保持不变，测试继续使用）。

### 文档与示例

- README「Webhook 自动部署」补充：命令超时与 `-webhook-timeout`、队列容量 100 与 429/503、优雅退出、配置热加载失败回退、`logfile` 路径限制。
- `config/webhook.example.json` 内容不变（可选加一行注释性说明由 README 承担，JSON 不支持注释）。

## 行为变化对照

| 场景 | 现在 | 之后 |
|---|---|---|
| 部署命令卡死 | 永久占用唯一 worker，队列无限堆积 | 默认 10 分钟中断，记「部署超时」 |
| 命令遗留后台进程持有输出管道 | 可能永久等待 | `WaitDelay` 2s 后强制关闭管道 |
| 队列积压 | 无上限，内存增长 | 上限 100，满则 429 |
| 进程 SIGTERM | 直接退出，在途部署被杀 | 先关 HTTP，再排空队列，30s 预算 |
| 配置文件写坏 | 所有 webhook 请求 500 | 沿用上一份快照继续服务 |
| 配置缺失/从未成功加载 | 500 | 仍 500（启动日志给出提示） |
| `logfile` 含 `..` | 可写出 logs 目录 | 配置加载失败并拒绝 |
| 服务关闭中收到推送 | 可能入队后丢失 | 503 明确拒绝 |

## 测试计划

全部离线，注入 Runner / fake enqueuer / 临时配置文件。

- `webhook/queue_test.go`（重构 + 新增）：
  - 顺序执行与日志逐字节比对（现有用例适配新 API）；
  - 失败后继续（现有语义保持）；
  - FIFO 与并发入队不丢任务（改用 pending 轮询等待）；
  - 容量满返回 `ErrQueueFull`（容量 1 + 阻塞 Runner）；
  - `Shutdown` 排空已入队任务；
  - `Shutdown` 预算到期取消在途命令并返回 `ctx.Err()`；
  - 单条命令超时：Runner 阻塞至 `ctx.Done()`，日志含「部署超时」，后续任务不受影响（若仍有）；
  - 子目录 logfile（如 `team/deploy.log`）实际写出成功；
  - `Shutdown` 到期时在途命令记「部署中断：服务关闭」，未执行的排队任务记「任务未执行：服务关闭」。
- `webhook/config_test.go`：
  - 允许子目录 logfile；拒绝 `..`、绝对路径、卷名路径（按平台断言）、`.`。
- `webhook/store_test.go`（新增）：
  - 首次 `Get` 无快照；`Reload` 成功后 `Get` 命中；
  - 配置写坏后 `Reload` 返回错误且 `Get` 仍返回上一份；
  - `RepoNames` 排序且不含 secret。
- `main_test.go`（handler 层）：
  - 现有 webhook 用例适配 `Enqueue` 返回值与 Store 重置（setup 辅助函数内 `webhookConfigs = webhook.NewStore()`）；
  - 队列满 → 429、队列关闭 → 503；
  - 配置写坏后请求仍按上一份快照成功入队；
  - 配置缺失仍返回 500。

## 风险与权衡

- **超时中断部署**：10 分钟对慢机构建可能不够，通过 `-webhook-timeout` 提供逃生口；中断不会回滚已执行步骤，属部署脚本自身责任。
- **单一 30s 预算**：长耗时 OCR/PDF 在途请求可能耗尽预算，导致队列没有排空时间；日志会同时记录 HTTP 与队列超时，属可接受折衷（换取对齐编排器默认宽限期）。
- **队列满丢弃推送**：429 会让平台记录一次失败投递，可由平台重投或手动重试；这是有界内存的代价。
- **快照回退**：配置文件长期损坏时服务会一直使用旧配置，启动日志与每请求失败日志足以暴露；不自动禁用 webhook。
- **路径校验平台差异**：`VolumeName`/`IsAbs` 行为随平台变化，测试按平台断言，不追求跨平台一致。
