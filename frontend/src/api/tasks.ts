// 任务接口的前端客户端：只负责发请求、把应答换成结构化数据。
//
// 应答形状见 backend/README.md《对外接口》：{ service, status, code, params?, task? }。
// 统一信封与错误转换在 ./client.ts；页面用 code 从语言包取文案——请求层不写死任何一句话。

import { ApiError, problemFromError, requestApi, type ApiProblem } from './client'

// 兼容原来的引用方式：页面与测试从任务模块拿 ApiError / TaskProblem 也能工作。
export { ApiError, problemFromError }
export type { ApiProblem }
export type TaskProblem = ApiProblem

/** 任务的五种状态，与后端 prediction_tasks.status 一致。 */
export type TaskStatus = 'pending' | 'running' | 'succeeded' | 'failed' | 'cancelled'

/** 任务快照；字段名保持后端 JSON 的写法，少一层转换。 */
export interface TaskSnapshot {
  id: number
  formula: string
  status: TaskStatus
  created_at: string
  started_at: string | null
  finished_at: string | null
  duration_ms: number | null
  error?: TaskProblem
  /** 匿名任务创建时返回的一次性访问令牌；读取任务时不会再次返回。 */
  access_token?: string
}

/** 结构结果里的一个原子：元素符号 + 分数坐标（相对棱长的比例，无量纲）。 */
export interface StructureAtom {
  symbol: string
  fractional_coordinates: [number, number, number]
}

/** 晶胞的 6 个参数：棱长单位 Å，夹角单位 °。 */
export interface StructureCell {
  edge_a_angstrom: number
  edge_b_angstrom: number
  edge_c_angstrom: number
  angle_alpha_degree: number
  angle_beta_degree: number
  angle_gamma_degree: number
}

/** 任务成功后的结构结果；rule 与 caveats 留给结果解释使用。 */
export interface StructureResult {
  family: string
  prototype: string
  coordination_number: number
  cell: StructureCell
  atoms: StructureAtom[]
  rule: TaskProblem
  caveats: TaskProblem[]
}

const TASKS_PATH = '/api/tasks'

/** 匿名任务令牌的请求头名；后端只存哈希，明文只在创建响应里返回一次。 */
export const TASK_ACCESS_TOKEN_HEADER = 'X-Task-Token'

interface TaskEnvelope {
  task?: TaskSnapshot
  result?: StructureResult
}

/** 创建预测任务；成功时返回刚建好的任务（状态为 pending）。匿名任务另带 `access_token`，结果页需要保留并随请求带回。 */
export function createTask(formula: string): Promise<TaskSnapshot> {
  return requestTask(TASKS_PATH, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ formula }),
  })
}

/** 查询任务状态；匿名任务必须带创建时返回的令牌。 */
export function fetchTask(taskId: number, accessToken = ''): Promise<TaskSnapshot> {
  return requestTask(`${TASKS_PATH}/${taskId}`, {
    method: 'GET',
    headers: accessHeaders(accessToken),
  })
}

/** 取消排队中的任务；已经开始或结束的任务会以 task_cancel_conflict 失败。 */
export function cancelTask(taskId: number, accessToken = ''): Promise<TaskSnapshot> {
  return requestTask(`${TASKS_PATH}/${taskId}/cancel`, {
    method: 'POST',
    headers: accessHeaders(accessToken),
  })
}

/** 取任务的结构结果；任务还没算完时后端返回 409（task_not_ready）。 */
export function fetchTaskResult(
  taskId: number,
  accessToken = '',
): Promise<StructureResult> {
  return requestResult(`${TASKS_PATH}/${taskId}/result`, {
    method: 'GET',
    headers: accessHeaders(accessToken),
  })
}

// 只有令牌存在时才加请求头；登录任务按会话归属校验，不需要这个头。
function accessHeaders(accessToken: string): Record<string, string> {
  return accessToken === '' ? {} : { [TASK_ACCESS_TOKEN_HEADER]: accessToken }
}

async function requestTask(url: string, init: RequestInit): Promise<TaskSnapshot> {
  const envelope = await requestApi<TaskEnvelope>(url, init)
  if (envelope.task === undefined) {
    throw new ApiError({ code: 'internal_error' })
  }
  return envelope.task
}

async function requestResult(url: string, init: RequestInit): Promise<StructureResult> {
  const envelope = await requestApi<TaskEnvelope>(url, init)
  if (envelope.result === undefined) {
    throw new ApiError({ code: 'internal_error' })
  }
  return envelope.result
}

/** 历史列表里展示的结构摘要，不含完整原子坐标。 */
export interface TaskHistoryResult {
  family: string
  prototype: string
  coordination_number: number
}

/** “我的预测记录”里的一条任务。 */
export interface TaskHistoryItem {
  id: number
  formula: string
  status: TaskStatus
  created_at: string
  finished_at: string | null
  duration_ms: number | null
  error?: TaskProblem
  result?: TaskHistoryResult
}

/** 一页预测记录；total 是当前账号的全部任务数。 */
export interface TaskHistoryPage {
  tasks: TaskHistoryItem[]
  total: number
  limit: number
  offset: number
}

interface TaskHistoryEnvelope {
  tasks?: TaskHistoryItem[]
  total?: number
  limit?: number
  offset?: number
}

/** 取当前登录账号的预测记录；匿名任务不会出现在这里。 */
export async function fetchTaskHistory(limit = 20, offset = 0): Promise<TaskHistoryPage> {
  const envelope = await requestApi<TaskHistoryEnvelope>(
    `/api/users/me/tasks?limit=${limit}&offset=${offset}`,
    { method: 'GET' },
  )
  if (
    !Array.isArray(envelope.tasks) ||
    typeof envelope.total !== 'number' ||
    typeof envelope.limit !== 'number' ||
    typeof envelope.offset !== 'number'
  ) {
    throw new ApiError({ code: 'internal_error' })
  }
  return {
    tasks: envelope.tasks,
    total: envelope.total,
    limit: envelope.limit,
    offset: envelope.offset,
  }
}
