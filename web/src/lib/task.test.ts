import { describe, expect, it } from 'vitest'
import {
  canCancel,
  canRetry,
  elapsedSeconds,
  etaText,
  formatDuration,
  formatTime,
  isActive,
  progressPercent,
  shouldPoll,
  statusFilters,
  statusMeta,
  typeLabel,
} from './task'

describe('statusMeta', () => {
  it('六个状态都有中文名与配色', () => {
    expect(statusMeta('queued').label).toBe('排队中')
    expect(statusMeta('running').label).toBe('执行中')
    expect(statusMeta('succeeded').label).toBe('已完成')
    expect(statusMeta('failed').label).toBe('失败')
    expect(statusMeta('canceled').label).toBe('已取消')
    expect(statusMeta('dead').label).toBe('已死亡')
  })

  it('未知状态显示原码，不冒充已完成', () => {
    expect(statusMeta('weird').label).toBe('weird')
    expect(statusMeta('').label).toBe('未知')
  })
})

describe('isActive / shouldPoll', () => {
  it('queued 与 running 属未终结', () => {
    expect(isActive('queued')).toBe(true)
    expect(isActive('running')).toBe(true)
    expect(isActive('succeeded')).toBe(false)
    expect(isActive('dead')).toBe(false)
  })

  it('列表里只要有一条未终结就继续轮询', () => {
    expect(shouldPoll([{ status: 'succeeded' }, { status: 'running' }])).toBe(true)
    expect(shouldPoll([{ status: 'succeeded' }, { status: 'failed' }])).toBe(false)
    expect(shouldPoll([])).toBe(false)
  })
})

describe('canCancel / canRetry', () => {
  it('排队中可直接取消；执行中仅可中断任务可取消', () => {
    expect(canCancel({ status: 'queued', cancelSafe: false })).toBe(true)
    expect(canCancel({ status: 'running', cancelSafe: true })).toBe(true)
    expect(canCancel({ status: 'running', cancelSafe: false })).toBe(false)
    expect(canCancel({ status: 'succeeded', cancelSafe: true })).toBe(false)
  })

  it('只有失败与死信可以重试', () => {
    expect(canRetry('failed')).toBe(true)
    expect(canRetry('dead')).toBe(true)
    expect(canRetry('succeeded')).toBe(false)
    expect(canRetry('canceled')).toBe(false)
    expect(canRetry('running')).toBe(false)
  })
})

describe('progressPercent', () => {
  it('夹在 0~100 并取整', () => {
    expect(progressPercent(45.6)).toBe(46)
    expect(progressPercent(-5)).toBe(0)
    expect(progressPercent(180)).toBe(100)
  })

  it('缺值按 0，不显示 NaN', () => {
    expect(progressPercent(null)).toBe(0)
    expect(progressPercent(undefined)).toBe(0)
    expect(progressPercent(Number.NaN)).toBe(0)
  })
})

describe('formatTime', () => {
  it('输出 MM-DD HH:mm:ss', () => {
    const d = new Date(2026, 10, 8, 13, 45, 30)
    expect(formatTime(d.toISOString())).toBe('11-08 13:45:30')
  })

  it('空值与非法值给破折号', () => {
    expect(formatTime(null)).toBe('—')
    expect(formatTime(undefined)).toBe('—')
    expect(formatTime('not-a-date')).toBe('—')
  })
})

describe('formatDuration', () => {
  it('按秒/分/时逐级展示', () => {
    expect(formatDuration(0)).toBe('0 秒')
    expect(formatDuration(45)).toBe('45 秒')
    expect(formatDuration(130)).toBe('2 分 10 秒')
    expect(formatDuration(120)).toBe('2 分')
    expect(formatDuration(3900)).toBe('1 小时 5 分')
    expect(formatDuration(3661)).toBe('1 小时 1 分 1 秒')
  })

  it('非法值给破折号', () => {
    expect(formatDuration(null)).toBe('—')
    expect(formatDuration(-1)).toBe('—')
  })
})

describe('elapsedSeconds', () => {
  const startedAt = new Date(2026, 10, 8, 13, 0, 0).toISOString()

  it('执行中按「现在 - 开始」', () => {
    const now = new Date(2026, 10, 8, 13, 1, 30).getTime()
    expect(elapsedSeconds({ status: 'running', startedAt, finishedAt: null }, now)).toBe(90)
  })

  it('已终结按「结束 - 开始」，与 now 无关', () => {
    const finishedAt = new Date(2026, 10, 8, 13, 0, 45).toISOString()
    expect(
      elapsedSeconds({ status: 'succeeded', startedAt, finishedAt }, Date.now()),
    ).toBe(45)
  })

  it('还没开始返回 null', () => {
    expect(elapsedSeconds({ status: 'queued', startedAt: null, finishedAt: null })).toBeNull()
  })
})

describe('etaText', () => {
  it('只有执行中才显示，缺估算值说「估算中」', () => {
    expect(etaText({ status: 'running', etaSeconds: 130 })).toBe('2 分 10 秒')
    expect(etaText({ status: 'running', etaSeconds: null })).toBe('估算中')
    expect(etaText({ status: 'succeeded', etaSeconds: 10 })).toBe('')
  })
})

describe('typeLabel / statusFilters', () => {
  it('已知类型给中文名，未知显示原码', () => {
    expect(typeLabel('system.sleep')).toBe('演示任务')
    expect(typeLabel('reserve.block.calc')).toBe('块段计算')
    expect(typeLabel('unknown.thing')).toBe('unknown.thing')
  })

  it('筛选顺序：全部在最前，六个状态紧随其后', () => {
    expect(statusFilters.map((f) => f.value)).toEqual([
      '',
      'running',
      'queued',
      'succeeded',
      'failed',
      'dead',
      'canceled',
    ])
  })
})
