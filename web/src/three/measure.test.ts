import { describe, expect, it } from 'vitest'
import {
  azimuthDeg,
  distance,
  horizontalDistance,
  measurePolygon,
  measurePrism,
  measureSegment,
  measureTriangle,
  nearestWithin,
  distancePointToSegment,
} from './measure'

/**
 * 三维测量的口径测试。
 *
 * 坐标约定：x = 东、y = 高程、z = -北（见 frame.ts）。
 * 这些用例都是**能手算**的（3-4-5、100×20），因为测量结果一旦错，
 * 现场只会表现为"数字怪怪的"，没有报错——所以口径必须被钉住。
 */
const p = (x: number, y: number, z: number) => ({ x, y, z })

describe('距离 / 坡度 / 方位', () => {
  it('3-4-5 直角三角形：斜边 5 m，坡度角 53.13°', () => {
    const r = measureSegment(p(0, 0, 0), p(3, 4, 0))!
    expect(r.length).toBeCloseTo(5, 6)
    expect(r.horizontal).toBeCloseTo(3, 6)
    expect(r.rise).toBeCloseTo(4, 6)
    expect(r.slopeDeg).toBeCloseTo(53.1301, 3)
  })

  it('水平距离与方位：正东 = 90°，正北 = 0°，正南 = 180°', () => {
    expect(azimuthDeg(p(0, 0, 0), p(10, 0, 0))).toBeCloseTo(90, 6)
    // 北 = -z
    expect(azimuthDeg(p(0, 0, 0), p(0, 0, -10))).toBeCloseTo(0, 6)
    expect(azimuthDeg(p(0, 0, 0), p(0, 0, 10))).toBeCloseTo(180, 6)
    expect(azimuthDeg(p(0, 0, 0), p(-10, 0, 0))).toBeCloseTo(270, 6)
  })

  it('垂直孔：水平距离 0，坡度 90°，坡度百分比为 Infinity（不是 NaN）', () => {
    const r = measureSegment(p(0, 100, 0), p(0, 0, 0))!
    expect(r.length).toBeCloseTo(100, 6)
    expect(r.horizontal).toBeCloseTo(0, 6)
    expect(r.slopeDeg).toBeCloseTo(90, 6)
    expect(r.gradePct).toBe(Infinity)
  })

  it('重合点返回 null（不返回 0 米，避免"0 米"被当成有效测量）', () => {
    expect(measureSegment(p(1, 2, 3), p(1, 2, 3))).toBeNull()
  })

  it('horizontalDistance 忽略高差', () => {
    expect(horizontalDistance(p(0, 0, 0), p(3, 999, 4))).toBeCloseTo(5, 6)
    expect(distance(p(0, 0, 0), p(3, 999, 4))).toBeGreaterThan(999)
  })
})

describe('三角测量', () => {
  it('3-4-5 直角三角形：面积 6、周长 12、直角 90°、内角和 180°', () => {
    const a = p(0, 0, 0), b = p(3, 0, 0), c = p(0, 0, -4) // 注意北 = -z
    const r = measureTriangle(a, b, c)!
    expect(r.sides[0]).toBeCloseTo(3, 6) // AB
    expect(r.sides[1]).toBeCloseTo(5, 6) // BC
    expect(r.sides[2]).toBeCloseTo(4, 6) // CA
    expect(r.area).toBeCloseTo(6, 6)
    expect(r.perimeter).toBeCloseTo(12, 6)
    expect(r.angles[0]).toBeCloseTo(90, 6) // 顶点 A 对着斜边 BC
    expect(r.angles[0] + r.angles[1] + r.angles[2]).toBeCloseTo(180, 6)
    expect(r.dipDeg).toBeCloseTo(0, 6) // 三点同高程 = 水平面
  })

  it('水平投影面积与空间面积：竖直平面里的三角形，投影面积为 0', () => {
    const a = p(0, 0, 0), b = p(10, 0, 0), c = p(0, 20, 0)
    const r = measureTriangle(a, b, c)!
    expect(r.area).toBeCloseTo(100, 6) // 底 10 × 高 20 / 2
    expect(r.areaHorizontal).toBeCloseTo(0, 6) // 全在 x-y 竖直面上
    expect(r.dipDeg).toBeCloseTo(90, 6)
  })

  it('三点共线返回 null', () => {
    expect(measureTriangle(p(0, 0, 0), p(1, 0, 0), p(2, 0, 0))).toBeNull()
  })

  it('含重合点返回 null', () => {
    expect(measureTriangle(p(0, 0, 0), p(0, 0, 0), p(0, 1, 1))).toBeNull()
  })
})

describe('面积测量（多边形）', () => {
  it('10×10 正方形：空间面积 = 水平投影 = 100，周长 40，倾角 0', () => {
    const r = measurePolygon([p(0, 0, 0), p(10, 0, 0), p(10, 0, -10), p(0, 0, -10)])!
    expect(r.area).toBeCloseTo(100, 6)
    expect(r.areaHorizontal).toBeCloseTo(100, 6)
    expect(r.perimeter).toBeCloseTo(40, 6)
    expect(r.dipDeg).toBeCloseTo(0, 6)
    expect(r.planarity).toBeCloseTo(0, 6)
    expect(r.centroid.x).toBeCloseTo(5, 6)
    expect(r.centroid.z).toBeCloseTo(-5, 6)
  })

  it('L 形（凹多边形）：面积 75，别按"外接矩形"算成 100', () => {
    const pts = [p(0, 0, 0), p(10, 0, 0), p(10, 0, -5), p(5, 0, -5), p(5, 0, -10), p(0, 0, -10)]
    const r = measurePolygon(pts)!
    expect(r.area).toBeCloseTo(75, 6)
    expect(r.areaHorizontal).toBeCloseTo(75, 6)
  })

  it('倾斜面：空间面积 100、水平投影 50（倾角 60°）', () => {
    // 沿"向北 + 抬高"的方向走 10 m，使平面与水平面成 60°
    const uy = 10 * Math.sin((60 * Math.PI) / 180)
    const uz = -10 * Math.cos((60 * Math.PI) / 180)
    const a = p(0, 0, 0), b = p(10, 0, 0), c = p(10, uy, uz), d = p(0, uy, uz)
    const r = measurePolygon([a, b, c, d])!
    expect(r.area).toBeCloseTo(100, 4)
    expect(r.areaHorizontal).toBeCloseTo(50, 4)
    expect(r.dipDeg).toBeCloseTo(60, 3)
  })

  it('非共面点：报出平面度（各点到最佳拟合平面的最大距离）', () => {
    const r = measurePolygon([p(0, 0, 0), p(10, 0, 0), p(10, 0, -10), p(0, 2, -10)])!
    expect(r.area).toBeGreaterThan(0)
    // 把一个角抬高 2 m，最佳拟合会把这 2 m 摊到两侧，单点偏差约 0.5 m
    expect(r.planarity).toBeGreaterThan(0.4)
    expect(r.planarity).toBeLessThan(1)
  })

  it('点数不足 / 全部共线返回 null', () => {
    expect(measurePolygon([p(0, 0, 0), p(1, 0, 0)])).toBeNull()
    expect(measurePolygon([p(0, 0, 0), p(1, 0, 0), p(2, 0, 0)])).toBeNull()
  })
})

describe('体积测量（区域柱体法）', () => {
  const square = [p(0, 0, 0), p(10, 0, 0), p(10, 0, -10), p(0, 0, -10)]

  it('100 m² × 20 m 高差 = 2000 m³', () => {
    const r = measurePrism(square, 800, 820)!
    expect(r.baseArea).toBeCloseTo(100, 6)
    expect(r.height).toBeCloseTo(20, 6)
    expect(r.volume).toBeCloseTo(2000, 6)
    expect(r.bottomZ).toBeCloseTo(800, 6)
    expect(r.topZ).toBeCloseTo(820, 6)
  })

  it('上下标高给反了：自动归位，体积仍为正', () => {
    const r = measurePrism(square, 820, 800)!
    expect(r.bottomZ).toBeCloseTo(800, 6)
    expect(r.topZ).toBeCloseTo(820, 6)
    expect(r.volume).toBeCloseTo(2000, 6)
  })

  it('不传标高：退化为"点的最高/最低高程"，并如实报出这两个值', () => {
    const tilted = [p(0, 10, 0), p(10, 0, 0), p(10, 0, -10), p(0, 0, -10)]
    const r = measurePrism(tilted)!
    expect(r.bottomZ).toBeCloseTo(0, 6)
    expect(r.topZ).toBeCloseTo(10, 6)
    expect(r.height).toBeCloseTo(10, 6)
  })

  it('点数不足返回 null', () => {
    expect(measurePrism([p(0, 0, 0), p(1, 1, 1)], 0, 10)).toBeNull()
  })
})

describe('吸附点挑选', () => {
  const screen = [
    { x: 100, y: 100 },
    { x: 140, y: 100 },
    { x: 400, y: 400 },
  ]

  it('在阈值内取最近的一点', () => {
    expect(nearestWithin(screen, { x: 105, y: 104 }, 12)).toBe(0)
    expect(nearestWithin(screen, { x: 132, y: 100 }, 12)).toBe(1)
  })

  it('全部超出阈值返回 -1（交给"落到工作平面"那条路）', () => {
    expect(nearestWithin(screen, { x: 250, y: 250 }, 12)).toBe(-1)
  })

  it('空集合不抛错', () => {
    expect(nearestWithin([], { x: 0, y: 0 }, 12)).toBe(-1)
  })
})

describe('点击到孔身线段的距离（拾取用）', () => {
  const a = { x: 100, y: 100 }
  const b = { x: 100, y: 200 }

  it('垂直距离：点在线段侧面 7 px', () => {
    expect(distancePointToSegment({ x: 107, y: 150 }, a, b)).toBeCloseTo(7, 6)
  })

  it('落在线段延长线外时按端点算，不是按无限长直线', () => {
    // 直线上方 30 px 处：到无限长直线距离是 0，到线段距离应为到端点 a 的距离 30
    expect(distancePointToSegment({ x: 100, y: 70 }, a, b)).toBeCloseTo(30, 6)
    expect(distancePointToSegment({ x: 100, y: 230 }, a, b)).toBeCloseTo(30, 6)
  })

  it('端点重合（孔深为 0）退化成点距，不能一律返回 0', () => {
    const p = { x: 103, y: 104 }
    expect(distancePointToSegment(p, a, a)).toBeCloseTo(5, 6)
  })

  it('斜线：3-4-5 直角三角形的垂距', () => {
    // 线段 (0,0)-(3,4)，点 (0,5)：投影参数 t=0.8 落在段内，垂足 (2.4,3.2)，距离 3
    expect(distancePointToSegment({ x: 0, y: 5 }, { x: 0, y: 0 }, { x: 3, y: 4 })).toBeCloseTo(3, 6)
  })
})
