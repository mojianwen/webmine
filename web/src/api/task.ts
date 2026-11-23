// 任务中心 API（设计 3.4.3）。
//
// 所有接口都要带 X-Mine-Id：任务同属一个矿山，后端 RequireMine + scope 双闸会校验授权，
// 不带或越权返回 20011。前端因此必须先拿到授权矿山列表（api/system.ts 的 myMinesApi）。
import { request } from './request'

/** 任务状态机：queued → running → succeeded/failed/canceled；failed → queued（重试）或 dead */
export type TaskStatus = 'queued' | 'running' | 'succeeded' | 'failed' | 'canceled' | 'dead'

/** 与后端 task.View 一一对应（字段名不可改，后端用 json tag 固定了 camelCase） */
export interface TaskView {
  id: number
  type: string
  title: string
  status: TaskStatus
  /** 0~100 */
  progress: number
  stage: string
  /** 后端按已用时间与进度估算，仅 running 且 0<progress<100 时给值 */
  etaSeconds: number | null
  resultUrl: string
  resultRef: unknown
  errorCode: number | null
  errorMessage: string
  attempt: number
  maxAttempts: number
  cancelSafe: boolean
  createdAt: string
  startedAt: string | null
  finishedAt: string | null
}

/** 分步进度事件（GET /tasks/:id/events） */
export interface TaskEvent {
  id: number
  taskId: number
  seq: number
  level: 'info' | 'warn' | 'error'
  stage: string | null
  percent: number | null
  detail: unknown
  createdAt: string
}

export interface TaskListResult {
  items: TaskView[]
  total: number
  page: number
  size: number
}

export interface TaskListParams {
  status?: string
  type?: string
  page?: number
  size?: number
  /** 只看我提交的 */
  onlyMine?: boolean
}

function mineHeaders(mineId: number): Record<string, string> {
  return { 'X-Mine-Id': String(mineId) }
}

/** 任务列表（分页）。status/type 为空表示不过滤。 */
export function listTasksApi(mineId: number, params: TaskListParams = {}) {
  const q = new URLSearchParams()
  if (params.status) q.set('status', params.status)
  if (params.type) q.set('type', params.type)
  q.set('page', String(params.page ?? 1))
  q.set('size', String(params.size ?? 20))
  if (params.onlyMine) q.set('mine', '1')
  return request<TaskListResult>(`/tasks?${q.toString()}`, { headers: mineHeaders(mineId) })
}

/** 单任务详情（前端 2s 轮询用） */
export function getTaskApi(mineId: number, id: number) {
  return request<TaskView>(`/tasks/${id}`, { headers: mineHeaders(mineId) })
}

/**
 * 批量取任务（?ids=1,2,3，后端上限 50）。
 * 列表里同时有多条在执行时，用它一次拿全，避免 N 条任务发 N 次请求。
 */
export function batchTasksApi(mineId: number, ids: readonly number[]) {
  if (ids.length === 0) return Promise.resolve({ items: [] as TaskView[] })
  return request<{ items: TaskView[] }>(`/tasks?ids=${ids.join(',')}`, {
    headers: mineHeaders(mineId),
  })
}

/** 增量拉事件（after 为已拿到的最大 seq，0 表示从头） */
export function taskEventsApi(mineId: number, id: number, after = 0) {
  return request<{ items: TaskEvent[] }>(`/tasks/${id}/events?after=${after}`, {
    headers: mineHeaders(mineId),
  })
}

/** 协作式取消：queued 直接取消；running 需 cancelSafe，实际由 worker 在阶段边界退出 */
export function cancelTaskApi(mineId: number, id: number) {
  return request<{ state: string }>(`/tasks/${id}/cancel`, {
    method: 'POST',
    headers: mineHeaders(mineId),
  })
}

/** 一键重试：failed/dead 生成一条新任务，返回新 taskId（原任务保留作历史） */
export function retryTaskApi(mineId: number, id: number) {
  return request<{ taskId: number }>(`/tasks/${id}/retry`, {
    method: 'POST',
    headers: mineHeaders(mineId),
  })
}

/**
 * 演示任务（仅 dev 环境注册，生产返回 404）。
 * failAt > 0 时任务在跑到该百分比时抛错，用来演示失败重试与死信。
 */
export function submitDemoTaskApi(mineId: number, opts: { seconds?: number; failAt?: number } = {}) {
  return request<{ taskId: number; reused: boolean }>('/demo/tasks', {
    method: 'POST',
    data: { seconds: opts.seconds ?? 30, failAt: opts.failAt ?? 0 },
    headers: mineHeaders(mineId),
  })
}
