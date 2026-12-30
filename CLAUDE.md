# tool-gin 项目约定

Go 1.27 + Gin 的单二进制工具站，静态资源通过 `//go:embed static` 内嵌。所有工具均为 Go 原生实现，不依赖 Python。

## 目录与职责

- `keygen/`：纯算法包（NetSarang、MobaXterm、Registry Workshop 激活码），不依赖 Gin，返回 `(值, error)`。
- `nginxfmt/`：NGINX 配置格式化纯函数；`testdata/` 存放输入与黄金期望。
- `reptile/`：外部抓取与服务（SVP 聚合器、NetSarang 下载服务、ChromeDP 辅助）；来源/客户端可注入，便于离线测试。
- `tempmail/`：temp-mail.io 临时邮箱客户端，轮询使用 ticker，客户端可注入 base URL。
- `webhook/`：Git push webhook 多平台识别、验签、载荷解析与串行部署队列；配置文件 `config/webhook.json`（示例 `config/webhook.example.json`），日志写入工作目录下 `logs/`。
- `utils/`：仅保留实际被引用的基础函数（HTTP、字符串、时间）；不要堆放通用工具。
- `static/`：前端页面、脚本与样式；根目录 `main.go`、`app.go`、`controller.go`、`result.go` 负责启动、路由、handler 与统一响应。

## 编码约定

- 纯算法不依赖 Web 框架；内部可测试纯函数显式接收时间、随机数等依赖。
- handler 只做参数校验与响应，统一使用 `respondOK`/`respondError`；参数错误返回 400，上游/内部错误返回 500。
- 需要区分的错误使用哨兵错误并配合 `errors.Is`；生成器、解析器与抓取函数返回 error，不使用 panic 控制流程。
- 禁止在包级 `init` 中访问网络或启动常驻定时任务；后台任务在 `run()` 中显式启动。
- 共享可变状态必须加锁；并发刷新使用单飞标记，释放放在 `defer`；网络请求传递 `context`。
- 抓取类改动保持目标 URL、请求参数、解析规则与合并内容不变。
- 生成文件（如 MobaXterm zip）在内存中构造并直接响应，不写入程序目录。
- webhook 验签必须基于原始请求体并使用常量时间比较；新增平台在 `webhook/provider.go` 注册，并补齐事件判定、验签与仓库键提取的单元测试。
- 修改接口路径或响应字段时，同步修改 `static/js/index.js` 等前端调用方。

## 测试约定

- 所有测试必须离线运行；外部 HTTP 服务使用 `httptest`，不保留联网或打开浏览器的手动测试。
- handler 测试使用 `httptest` + `newRouter()`；需要外部依赖时通过包级变量或接口注入 seam。
- 移植外部算法前先冻结黄金样本到 `testdata/`，测试逐字节比对。
- 测试命名以业务语义为导向，覆盖边界值与异常分支。

## 验证

提交前运行：

```bash
gofmt -l .
go vet ./...
go build ./...
go test -count=1 ./...
```

`gofmt -l .` 应无输出，测试全部通过且不访问外网。
