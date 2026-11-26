/**
 * 出图模块（80xxx）错误码的界面提示。
 *
 * 为什么单独成文件：`lib/apiError.ts` 只做「拆 ApiError」，具体某一段码该说人话，
 * 由各业务段自己提供（见 lib/project.ts / lib/geo.ts / lib/reserve.ts 的同款结构）。
 *
 * 这里的四条码有一个共同点：**都不能靠"再点一次"解决**。所以每条都要写清
 * "去哪儿改什么"，否则用户只会重复点导出，每次都看到同一句话。
 */
import type { ErrorHint } from './project'

/** 80001 图框/图签缺项。 */
const TPL_MISSING = 80001
/** 80003 出图前体检未通过。 */
const EXPORT_NOT_PASS = 80003
/** 80004 图幅 + 比例装不下这批要素。 */
const FRAME_TOO_TIGHT = 80004
/** 80005 DXF 生成超时（> 30 s）。 */
const DRAW_TIMEOUT = 80005

const HINTS: Record<number, ErrorHint> = {
  [TPL_MISSING]: {
    title: '图签缺项，不能出图',
    hint: '图签九项（矿山名称、图名、比例、中段、坐标系、制图、审核、日期、图号）是图纸的法定标识，缺一项就不允许打印。请补齐图名/制图/审核后再准备一次；若是图框模板缺锚点，去「出图配置」换一个图框或补齐模板版式。',
  },
  [EXPORT_NOT_PASS]: {
    title: '出图前体检未通过',
    hint: '图上还有阻断级数据问题（未闭合断面、超出图幅的要素等）。先在断面列表/数据检查里处理掉标红项，再回来导出——体检不做完，导出的图纸不能用于验收。',
  },
  [FRAME_TOO_TIGHT]: {
    title: '这张图装不下这批要素',
    hint: '不是"比例不合法"，而是按当前图幅与比例换算出来的图面放不下这批要素。两条路：把比例分母调大（如 1:2000 → 1:10000），或换更大的图幅（A1 → A0）。错误提示里给的建议比例可以直接照着改。',
  },
  [DRAW_TIMEOUT]: {
    title: '出图超时',
    hint: '单张图超过 30 秒。多数是这个中段的要素太多：按中段或按分区拆成几张图分别出，或者先关掉不必要的主图要素（测量点、注记）再出。任务可以重试。',
  },
}

/** 80xxx 段查表；未登记返回 undefined（由 presentError 走通用兜底）。 */
export function outputErrorHintOf(code: number): ErrorHint | undefined {
  return HINTS[code]
}
