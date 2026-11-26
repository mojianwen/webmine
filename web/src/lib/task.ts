// 任务中心展示用纯函数：不依赖 Vue / 网络 / 定时器，便于单测。
import type { TaskStatus, TaskView } from '../api/task'

/** 状态元数据：中文名 + 徽章配色（涨红跌绿那套不适用这里，按语义取色） */
export interface StatusMeta {
  label: string
  /** 徽章 class */
  badge: string
  /** 进度条/圆点 class */
  dot: string
}

const STATUS_META: Record<string, StatusMeta> = {
  queued: {
    label: '排队中',
    badge: 'border-slate-300 bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-300',
    dot: 'bg-slate-400',
  },
  running: {
    label: '执行中',
    badge: 'border-primary/40 bg-primary/10 text-primary',
    dot: 'bg-primary animate-pulse',
  },
  succeeded: {
    label: '已完成',
    badge: 'border-emerald-600/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400',
    dot: 'bg-emerald-500',
  },
  failed: {
    label: '失败',
    badge: 'border-amber-600/40 bg-amber-500/10 text-amber-700 dark:text-amber-400',
    dot: 'bg-amber-500',
  },
  canceled: {
    label: '已取消',
    badge: 'border-border bg-muted text-muted-foreground',
    dot: 'bg-muted-foreground',
  },
  dead: {
    label: '已死亡',
    badge: 'border-destructive/40 bg-destructive/10 text-destructive',
    dot: 'bg-destructive',
  },
}

/** 未知状态兜底：宁可显示原码，也不假装成"已完成" */
export function statusMeta(status: string): StatusMeta {
  return (
    STATUS_META[status] ?? {
      label: status || '未知',
      badge: 'border-border bg-muted text-muted-foreground',
      dot: 'bg-muted-foreground',
    }
  )
}

/** 未终结状态（决定要不要继续轮询） */
export function isActive(status: string): boolean {
  return status === 'queued' || status === 'running'
}

/**
 * 列表里只要还有未终结的任务就必须轮询。
 * 全终结时停掉定时器——不能让一个后台页面永远每 2s 打一次接口。
 */
export function shouldPoll(items: readonly { status: string }[]): boolean {
  return items.some((t) => isActive(t.status))
}

/**
 * 能否取消：
 *   queued  → 可以（还没被 worker 抢走，直接置 canceled）
 *   running → 仅 cancelSafe 的任务可以（协作式取消，worker 在阶段边界检查）；不可中断的任务不给按钮，避免误导
 *   其他    → 不行
 */
export function canCancel(task: { status: string; cancelSafe: boolean }): boolean {
  if (task.status === 'queued') return true
  if (task.status === 'running') return task.cancelSafe
  return false
}

/** 能否重试：失败与死信才给重试入口；succeeded/canceled 重试语义不明确，不提供 */
export function canRetry(status: string): boolean {
  return status === 'failed' || status === 'dead'
}

/** 进度百分比：夹在 0~100，非数字按 0 */
export function progressPercent(value: number | null | undefined): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return 0
  return Math.min(100, Math.max(0, Math.round(value)))
}

/**
 * 时间格式化为 MM-DD HH:mm:ss。
 * 不用 toLocaleString：它的输出随运行环境的 locale/时区设置变化，单测会飘。
 * 这里直接取本地时间分量，同一台机器上输出稳定。
 */
export function formatTime(iso: string | null | undefined): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return '—'
  const p2 = (n: number) => String(n).padStart(2, '0')
  return `${p2(d.getMonth() + 1)}-${p2(d.getDate())} ${p2(d.getHours())}:${p2(d.getMinutes())}:${p2(d.getSeconds())}`
}

/** 秒数转人话：45 秒 / 2 分 10 秒 / 1 小时 5 分 */
export function formatDuration(seconds: number | null | undefined): string {
  if (typeof seconds !== 'number' || !Number.isFinite(seconds) || seconds < 0) return '—'
  const total = Math.round(seconds)
  if (total < 60) return `${total} 秒`
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  if (h > 0) return s > 0 ? `${h} 小时 ${m} 分 ${s} 秒` : `${h} 小时 ${m} 分`
  return s > 0 ? `${m} 分 ${s} 秒` : `${m} 分`
}

/**
 * 已用时长：running 用「现在 - 开始」，终结的用「结束 - 开始」。
 * now 作为参数传入，避免函数内部读时钟导致单测不可控。
 */
export function elapsedSeconds(
  task: Pick<TaskView, 'status' | 'startedAt' | 'finishedAt'>,
  now: number = Date.now(),
): number | null {
  if (!task.startedAt) return null
  const start = new Date(task.startedAt).getTime()
  if (Number.isNaN(start)) return null
  const end = task.finishedAt ? new Date(task.finishedAt).getTime() : now
  if (Number.isNaN(end)) return null
  return Math.max(0, Math.round((end - start) / 1000))
}

/** 剩余时间文案：只有后端给了 etaSeconds 才显示，没有就老实说"估算中" */
export function etaText(task: Pick<TaskView, 'status' | 'etaSeconds'>): string {
  if (task.status !== 'running') return ''
  if (typeof task.etaSeconds !== 'number') return '估算中'
  return formatDuration(task.etaSeconds)
}

/** 任务类型 → 中文名（未登记的直接显示原码，防止悄悄变成空白） */
const TYPE_LABELS: Record<string, string> = {
  'system.sleep': '演示任务',
  'geo.import': '地质数据导入',
  'geo.check': '数据检查',
  'reserve.block.calc': '块段计算',
  'reserve.section.calc': '断面法计算',
  'surface.dtm.build': 'DTM 构建',
  'surface.volume.calc': '体积计算',
  'survey.tunnel.build': '巷道实体生成',
  // 与后端常量逐字一致：internal/output/task.go 的 TypeOutputDrawing = "output.drawing"。
  // 这里原本写的是 output.drawing.export，任务中心会把类型名原样显示成一串英文码，
  // 用户只看到 "output.drawing" 却也认不出来是出图。
  'output.drawing': '出图导出',
  // 后端常量：internal/output/report_task.go 的 TypeOutputReport = "output.report"。
  'output.report': '报表导出',
}

export function typeLabel(type: string): string {
  return TYPE_LABELS[type] ?? type
}

/** 状态筛选项（全部 + 六个状态），顺序即界面顺序 */
export const statusFilters: { value: TaskStatus | ''; label: string }[] = [
  { value: '', label: '全部' },
  { value: 'running', label: '执行中' },
  { value: 'queued', label: '排队中' },
  { value: 'succeeded', label: '已完成' },
  { value: 'failed', label: '失败' },
  { value: 'dead', label: '已死亡' },
  { value: 'canceled', label: '已取消' },
]
