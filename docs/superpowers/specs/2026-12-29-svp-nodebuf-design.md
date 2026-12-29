# SVP 新增 nodebuf 来源设计

## 背景与目标

为 SVP 新增 nodebuf 来源：使用 NodeBuf 已登录会话，每日签到，按节点批次领取全部节点的 Base64 订阅并纳入聚合结果。
纯 HTTP 实现，不依赖浏览器 / CDP。

## 方案选择

- 方案 A（采用）：会话 Cookie 来自项目内固定配置文件 `config/nodebuf_session`（支持 `nodebuf-session=` 前缀），
  程序用 resty 直接调用页面前端使用的 API；解析与请求构造为纯函数，依赖（base URL、时间、requestId 生成）可注入。
- 方案 B/C（放弃）：当前 Edge 无调试端口，且默认 profile 在 Edge 136+ 不允许远程调试，Cookie 库独占锁定 + App-Bound 加密，
  自动复用登录态不可行。

## 接口流程

1. 签到：`GET /api/account/points/check-in` 取 `checkedIn`；为 false 时 `POST` 同一路径。
2. 选择节点：`GET /api/public/free-nodes/selection?q=&protocol=`，取全部 `items`、`enabled` 与 `prices.selection`。
3. 领取：`POST /api/account/free-nodes/access`，请求体
   `{requestId, action:"convert", expectedCost, target:"base64", nodes:[{id, revision}...]}`。
4. 响应 `content` 为 Base64 订阅文本，复用 `parseSubscriptionContent` 解码为明文行返回。
5. 每个成功响应若下发 `nodebuf-session`，更新内存中的 Cookie（失败响应不更新）。

## 状态与缓存

- 仅内存缓存：缓存 `content` 与批次最早的 `expiresAt`；未过期直接返回缓存，不请求接口。
- 过期后重新签到、拉取选择列表并领取；若新批次本身已过期则不领取，返回空串。
- 不持久化缓存；重启后重新领取。配置文件不存在或为空时静默返回空串；文件内容更新后自动生效，文件内容未变化时保留响应轮换后的 Cookie。
- 互斥锁串行化 `get`，避免并发刷新重复扣积分。

## 非目标

- 不实现浏览器自动化、登录流程或 Cookie 导出。
- 不调用每日登录奖励 `login-bonus`。
- 不按协议/延迟筛选节点，领取接口返回的全部节点。

## 验证

`reptile/svp_nodebuf_test.go`：纯函数测试 + httptest 覆盖签到、跳过签到、Cookie 轮换、领取请求体、
Base64 解码、批次缓存/过期重领、已过期批次不领取、未配置 Cookie、接口错误。
