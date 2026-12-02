> [English](./README.md) | 简体中文

# 前端 · 接口（frontend/src/api）

与数据管理层的 HTTP 请求封装；页面只拿结构化数据，不自己拼地址。

| 文件 | 作用 |
| --- | --- |
| `client.ts` | 统一应答信封与失败转换（`ApiError` / `problemFromError`）；任务与账号接口共用 |
| `requestId.ts` | 生成 `X-Request-ID`（`web-…`）并统一头名与长度上限 |
| `tasks.ts` | 创建 / 查询 / 取消预测任务、读取结构结果，以及分页读取当前账号的预测记录；匿名任务用 `X-Task-Token` 头带访问令牌 |
| `auth.ts` | 注册、登录、退出、取当前账号、修改密码、设置安全问题、取安全问题、重置密码；未登录时 `fetchCurrentUser()` 返回 `null` |

## 约定

- 只调数据管理层的 `/api/...`，不直接连数据处理层；开发时由 Vite 代理（见 [../../README.zh-CN.md](../../README.zh-CN.md)）。
- 每次请求带 `X-Request-ID`：数据管理层与数据处理层原样沿用，控制台以
  `[ycsp] request ... request_id=...` 记录；失败时 `ApiError.requestId` 保留同一个编号。
- 失败一律抛 `ApiError`（`code` + `params`），页面按 code 从 [`../locales`](../locales/README.zh-CN.md) 取文案，请求层不写死句子。
- 单次请求有 15 秒超时；网络不通、超时、应答不是 JSON 时分别用 `request_failed` / `request_timeout` / `internal_error`；技术细节只打印到控制台，不往界面上抛。
- 会话 Cookie 由后端以 `HttpOnly` 下发，前端不读也不存；同源请求由浏览器自动携带。
- 匿名任务的创建响应带 `access_token`；查询状态、取结果、取消时放在 `X-Task-Token` 头里（见 `tasks.ts` 的 `TASK_ACCESS_TOKEN_HEADER`）。登录任务不带这个头，由后端按账号归属校验。
