> [English](./README.md) | 简体中文

# 数据管理层 · 状态码（backend/internal/codes）

数据管理层返回给前端的全部 code。**只有 code 与 params，没有任何语言的文案**：
文案在前端按当前语言翻译（见根 README「多语言」）。

| 分组 | 举例 | 说明 |
| --- | --- | --- |
| 成功 | `backend_healthy`、`task_created`、`task_result`、`task_history` | 表示这次请求成功了 |
| 账号安全 | `password_changed`、`password_reset`、`security_question_updated`、`current_password_incorrect`、`password_reset_failed` | 修改 / 重置密码与安全问题的结果 |
| 转发失败 | `compute_unreachable`、`compute_timeout`、`compute_bad_status` | 数据处理层没响应、超时或应答异常 |
| 任务错误 | `task_not_found`、`task_not_ready`、`task_cancel_conflict` | 任务编号不存在 / 结果没算好 / 状态不允许取消 |
| 输入错误 | `task_formula_empty`、`task_formula_too_long` | 化学式为空或过长 |
| 通用 | `request_invalid_body`、`request_body_too_large`、`endpoint_not_found`、`internal_error` | 请求体不合法、请求体超过 8 KiB、未知路径/方法、未预期异常 |

约定：

- 新增 code 必须同时在前端语言包 `frontend/src/locales/` 补中、英两种文案（见该目录 README）。
- 需要填进句子的数值放进 params（例如 `{"max_length": 64}`），不要把数字写死在文案里。
- 数据处理层自己返回的 code（如 `formula_charge_unbalanced`）原样透传，前端已有对应文案。
