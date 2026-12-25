/**
 * 业务流程图解画板数据 —— 由 scripts/gen-flow-boards.mjs 从 docs/ 三份流程图解
 * HTML 逐字提取生成，**不要手改**；文档更新后重跑脚本同步。
 *
 * 三份文档画板同构：三阶段（左卡）× 每阶段两节点 × 每阶段一个成果盒，
 * 连线拓扑一致，差异只有文案与节点示意图（pic/icon 为原图 SVG 原文）。
 */

export interface FlowStage {
  /** 阶段名（原图两行排版） */
  label: string[]
  en: string
  /** 阶段图标（原图 SVG） */
  icon: string
}

export interface FlowNode {
  title: string
  /** 说明（原图最多两行） */
  sub: string[]
  /** 节点示意图（原图 SVG，viewBox 216x112） */
  pic: string
}

export interface FlowArtifact {
  title: string
  sub: string
  tag: string
  icon: string
}

export interface FlowBoardData {
  key: string
  label: string
  desc: string
  feedback: string
  stages: FlowStage[]
  nodes: FlowNode[]
  artifacts: FlowArtifact[]
}

export const flowBoards: FlowBoardData[] = [
  {
    "key": "orebody",
    "label": "三维矿体建模",
    "desc": "勘查准备 → 矿体建模 → 出图报表：钻孔入库、剖面连体、块体估算后模板化批量出图。",
    "stages": [
      {
        "label": [
          "勘查",
          "准备"
        ],
        "en": "EXPLORATION",
        "icon": "<svg width=\"38\" height=\"38\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#0e8f9b\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <path d=\"M6 21V9l6-4 6 4v12\"/><path d=\"M4 21h16\"/>\n        <path d=\"M6 13h12M6 17h12\"/><path d=\"M12 5v16\" opacity=\".4\"/>\n        <circle cx=\"12\" cy=\"3\" r=\"1.6\"/>\n      </svg>"
      },
      {
        "label": [
          "矿体",
          "建模"
        ],
        "en": "ORE MODELING",
        "icon": "<svg width=\"38\" height=\"38\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#8b5fc9\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <ellipse cx=\"12\" cy=\"7\" rx=\"7\" ry=\"3\"/>\n        <path d=\"M5 7c0 4 2 9 7 12 5-3 7-8 7-12\"/>\n        <path d=\"M5 7c0 3 3.1 5 7 5s7-2 7-5\" opacity=\".5\"/>\n        <path d=\"M12 12v7\"/>\n      </svg>"
      },
      {
        "label": [
          "出图",
          "报表"
        ],
        "en": "DRAWING & REPORT",
        "icon": "<svg width=\"38\" height=\"38\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#2f6fd6\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <path d=\"M4 16V5h16v11z\"/><path d=\"M4 16h16M8 20h8\"/>\n        <path d=\"M7 13l3-4 3 3 4-5\"/>\n      </svg>"
      }
    ],
    "nodes": [
      {
        "title": "勘查数据整编",
        "sub": [
          "钻孔编录 · 化验品位",
          "勘探线数据统一入库"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 地层 -->\n          <rect x=\"24\" y=\"52\" width=\"168\" height=\"18\" fill=\"#bfe9e0\"/>\n          <rect x=\"24\" y=\"70\" width=\"168\" height=\"18\" fill=\"#8fd6c8\" opacity=\".8\"/>\n          <rect x=\"24\" y=\"88\" width=\"168\" height=\"16\" fill=\"#5cc0ad\" opacity=\".7\"/>\n          <line x1=\"24\" y1=\"96\" x2=\"192\" y2=\"96\" stroke=\"#0b6f78\" stroke-width=\"1.6\"/>\n          <!-- 钻机塔架 -->\n          <g stroke=\"#0b6f78\" stroke-width=\"2\" fill=\"none\" stroke-linecap=\"round\">\n            <path d=\"M62,22 L54,52 M62,22 L70,52 M54,52 L70,52 M58,30 L66,30\"/>\n          </g>\n          <!-- 钻孔与样品点 -->\n          <g stroke=\"#0e8f9b\" stroke-width=\"2.4\">\n            <line x1=\"62\" y1=\"52\" x2=\"62\" y2=\"96\"/>\n            <line x1=\"112\" y1=\"56\" x2=\"112\" y2=\"96\"/>\n            <line x1=\"162\" y1=\"56\" x2=\"162\" y2=\"96\"/>\n          </g>\n          <g fill=\"#fff\" stroke=\"#0e8f9b\" stroke-width=\"1.6\">\n            <circle cx=\"62\" cy=\"64\" r=\"2.6\"/><circle cx=\"62\" cy=\"76\" r=\"2.6\"/><circle cx=\"62\" cy=\"88\" r=\"2.6\"/>\n            <circle cx=\"112\" cy=\"64\" r=\"2.6\"/><circle cx=\"112\" cy=\"82\" r=\"2.6\"/>\n            <circle cx=\"162\" cy=\"70\" r=\"2.6\"/><circle cx=\"162\" cy=\"86\" r=\"2.6\"/>\n          </g>\n          <!-- 岩芯样品盒 -->\n          <g>\n            <rect x=\"88\" y=\"18\" width=\"30\" height=\"14\" rx=\"2.5\" fill=\"#fff\" stroke=\"#0e8f9b\" stroke-width=\"1.8\"/>\n            <line x1=\"98\" y1=\"18\" x2=\"98\" y2=\"32\" stroke=\"#0e8f9b\" stroke-width=\"1.4\"/>\n            <line x1=\"108\" y1=\"18\" x2=\"108\" y2=\"32\" stroke=\"#0e8f9b\" stroke-width=\"1.4\"/>\n          </g>\n          <text x=\"176\" y=\"26\" font-size=\"10\" fill=\"#0b6f78\" font-weight=\"700\">化验品位</text>\n          <line x1=\"172\" y1=\"30\" x2=\"150\" y2=\"38\" stroke=\"#0e8f9b\" stroke-width=\"1.4\" stroke-dasharray=\"3 3\"/>\n        </svg>"
      },
      {
        "title": "校验与钻孔分层",
        "sub": [
          "数据查错去重",
          "岩性分层与品位赋值"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 钻孔柱状图 -->\n          <g>\n            <rect x=\"52\" y=\"20\" width=\"34\" height=\"76\" rx=\"4\" fill=\"#fff\" stroke=\"#8b5fc9\" stroke-width=\"2\"/>\n            <rect x=\"52\" y=\"20\" width=\"34\" height=\"16\" fill=\"#a3ded1\"/>\n            <rect x=\"52\" y=\"36\" width=\"34\" height=\"20\" fill=\"#c3a6ea\"/>\n            <rect x=\"52\" y=\"56\" width=\"34\" height=\"22\" fill=\"#8b5fc9\" opacity=\".55\"/>\n            <rect x=\"52\" y=\"78\" width=\"34\" height=\"18\" fill=\"#d7b8ec\"/>\n            <line x1=\"52\" y1=\"36\" x2=\"86\" y2=\"36\" stroke=\"#6f46a8\" stroke-width=\"1.4\"/>\n            <line x1=\"52\" y1=\"56\" x2=\"86\" y2=\"56\" stroke=\"#6f46a8\" stroke-width=\"1.4\"/>\n            <line x1=\"52\" y1=\"78\" x2=\"86\" y2=\"78\" stroke=\"#6f46a8\" stroke-width=\"1.4\"/>\n          </g>\n          <!-- 深度刻度 -->\n          <g stroke=\"#c3a6ea\" stroke-width=\"1.4\">\n            <line x1=\"40\" y1=\"36\" x2=\"52\" y2=\"36\"/><line x1=\"40\" y1=\"56\" x2=\"52\" y2=\"56\"/><line x1=\"40\" y1=\"78\" x2=\"52\" y2=\"78\"/>\n          </g>\n          <text x=\"28\" y=\"40\" font-size=\"9\" fill=\"#6f46a8\" font-weight=\"700\">−120</text>\n          <text x=\"28\" y=\"60\" font-size=\"9\" fill=\"#6f46a8\" font-weight=\"700\">−180</text>\n          <!-- 品位标签 -->\n          <g font-size=\"9.5\" fill=\"#6f46a8\" font-weight=\"700\">\n            <text x=\"92\" y=\"46\">岩性分层</text>\n            <text x=\"92\" y=\"68\">品位赋值</text>\n          </g>\n          <line x1=\"90\" y1=\"42\" x2=\"88\" y2=\"44\" stroke=\"#8b5fc9\" stroke-width=\"1.4\"/>\n          <!-- 校验放大镜 -->\n          <g>\n            <circle cx=\"158\" cy=\"46\" r=\"17\" fill=\"#fff\" stroke=\"#8b5fc9\" stroke-width=\"2.6\"/>\n            <polyline points=\"149,46 156,53 168,38\" fill=\"none\" stroke=\"#8b5fc9\" stroke-width=\"2.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/>\n            <line x1=\"170\" y1=\"58\" x2=\"182\" y2=\"70\" stroke=\"#8b5fc9\" stroke-width=\"3.4\" stroke-linecap=\"round\"/>\n          </g>\n          <!-- 剔除异常 -->\n          <g stroke=\"#e08a8a\" stroke-width=\"1.6\">\n            <line x1=\"146\" y1=\"84\" x2=\"154\" y2=\"92\"/><line x1=\"154\" y1=\"84\" x2=\"146\" y2=\"92\"/>\n            <line x1=\"168\" y1=\"84\" x2=\"176\" y2=\"92\"/><line x1=\"176\" y1=\"84\" x2=\"168\" y2=\"92\"/>\n          </g>\n          <text x=\"158\" y=\"106\" font-size=\"9.5\" fill=\"#b06a6a\" font-weight=\"700\">查错去重</text>\n        </svg>"
      },
      {
        "title": "矿体三维建模",
        "sub": [
          "剖面轮廓连接成矿体线框",
          "生成三维实体模型"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 矿体透镜体（三角网线框） -->\n          <path d=\"M36,72 Q70,26 112,30 Q158,34 180,66 Q150,92 104,88 Q62,86 36,72 Z\"\n                fill=\"rgba(139,95,201,.18)\" stroke=\"#8b5fc9\" stroke-width=\"2.2\"/>\n          <g stroke=\"#8b5fc9\" stroke-width=\"1.1\" opacity=\".8\" fill=\"none\">\n            <path d=\"M36,72 Q76,50 112,30 M60,80 Q92,52 132,32 M90,87 Q122,56 158,35 M128,86 Q156,62 180,66\"/>\n            <path d=\"M48,58 L96,44 L142,48 M58,74 L104,58 L156,58 M76,84 L122,72 L168,68\"/>\n          </g>\n          <!-- 剖面轮廓线 -->\n          <g stroke=\"#6f46a8\" stroke-width=\"2\" fill=\"none\">\n            <path d=\"M56,52 Q68,36 84,38\" opacity=\".0\"/>\n            <line x1=\"88\" y1=\"32\" x2=\"88\" y2=\"88\" stroke-dasharray=\"4 4\" opacity=\".7\"/>\n            <line x1=\"136\" y1=\"34\" x2=\"136\" y2=\"84\" stroke-dasharray=\"4 4\" opacity=\".7\"/>\n          </g>\n          <!-- 标注 -->\n          <g font-size=\"10\" fill=\"#6f46a8\" font-weight=\"700\">\n            <text x=\"184\" y=\"42\">矿体</text>\n            <text x=\"76\" y=\"106\">勘探线剖面</text>\n          </g>\n          <line x1=\"104\" y1=\"106\" x2=\"104\" y2=\"98\" stroke=\"#6f46a8\" stroke-width=\"1.4\"/>\n        </svg>"
      },
      {
        "title": "块体与品位估算",
        "sub": [
          "块体划分 · 克里金插值",
          "矿石量按品位分级"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 块体模型 3x3 -->\n          <g stroke=\"#6f46a8\" stroke-width=\"1.4\">\n            <!-- 后排 -->\n            <polygon points=\"76,40 100,32 124,40 100,48\" fill=\"#a78bdb\"/>\n            <polygon points=\"100,48 124,40 148,48 124,56\" fill=\"#8b5fc9\"/>\n            <polygon points=\"76,40 100,48 100,60 76,52\" fill=\"#7a49b4\"/>\n            <!-- 中排 -->\n            <polygon points=\"52,54 76,46 100,54 76,62\" fill=\"#a78bdb\"/>\n            <polygon points=\"100,54 124,46 148,54 124,62\" fill=\"#9a6fce\"/>\n            <polygon points=\"52,54 76,62 76,74 52,66\" fill=\"#7a49b4\"/>\n            <polygon points=\"100,54 76,62 76,74 100,66\" fill=\"#6f46a8\"/>\n            <polygon points=\"148,54 124,62 124,74 148,66\" fill=\"#6f46a8\"/>\n            <!-- 前排 -->\n            <polygon points=\"52,66 76,74 100,66 76,58\" opacity=\"0\"/>\n            <polygon points=\"76,74 100,66 124,74 100,82\" fill=\"#9a6fce\"/>\n            <polygon points=\"52,66 76,74 76,86 52,78\" fill=\"#5d3a96\"/>\n            <polygon points=\"100,66 76,74 76,86 100,78\" fill=\"#6f46a8\"/>\n            <polygon points=\"100,66 124,74 124,86 100,78\" fill=\"#8257bd\"/>\n            <polygon points=\"124,74 148,66 148,78 124,86\" fill=\"#5d3a96\"/>\n          </g>\n          <!-- 品位标注 -->\n          <g font-size=\"8.5\" fill=\"#fff\" font-weight=\"800\">\n            <text x=\"104\" y=\"53\">2.1%</text>\n            <text x=\"80\" y=\"67\">3.4%</text>\n            <text x=\"104\" y=\"79\">1.8%</text>\n          </g>\n          <!-- 插值示意 -->\n          <g font-size=\"9.5\" fill=\"#6f46a8\" font-weight=\"700\">\n            <text x=\"152\" y=\"44\">克里金插值</text>\n            <text x=\"152\" y=\"60\">距离幂次反比</text>\n            <text x=\"152\" y=\"76\">品位分级赋色</text>\n          </g>\n          <circle cx=\"146\" cy=\"40\" r=\"2.6\" fill=\"#8b5fc9\"/>\n          <circle cx=\"146\" cy=\"56\" r=\"2.6\" fill=\"#8b5fc9\"/>\n          <circle cx=\"146\" cy=\"72\" r=\"2.6\" fill=\"#8b5fc9\"/>\n        </svg>"
      },
      {
        "title": "图纸自动出图",
        "sub": [
          "剖面图 · 平面图 · 柱状图",
          "模板化批量出图"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 平面图 -->\n          <g>\n            <rect x=\"28\" y=\"22\" width=\"62\" height=\"50\" rx=\"5\" fill=\"#fff\" stroke=\"#2f6fd6\" stroke-width=\"2\"/>\n            <ellipse cx=\"59\" cy=\"47\" rx=\"22\" ry=\"14\" fill=\"none\" stroke=\"#9cc4ef\" stroke-width=\"1.6\"/>\n            <ellipse cx=\"59\" cy=\"47\" rx=\"13\" ry=\"8\" fill=\"rgba(47,111,214,.2)\" stroke=\"#2f6fd6\" stroke-width=\"1.8\"/>\n            <line x1=\"30\" y1=\"47\" x2=\"88\" y2=\"47\" stroke=\"#9cc4ef\" stroke-width=\"1.2\" stroke-dasharray=\"4 3\"/>\n            <text x=\"52\" y=\"66\" font-size=\"0\"> </text>\n            <text x=\"40\" y=\"30\" font-size=\"9\" fill=\"#255ab3\" font-weight=\"700\">矿体平面图</text>\n          </g>\n          <!-- 剖面图 -->\n          <g>\n            <rect x=\"104\" y=\"22\" width=\"62\" height=\"50\" rx=\"5\" fill=\"#fff\" stroke=\"#2f6fd6\" stroke-width=\"2\"/>\n            <path d=\"M118,64 L118,40 Q128,30 140,34 Q154,38 158,50 L158,64 Z\" fill=\"rgba(47,111,214,.22)\" stroke=\"#2f6fd6\" stroke-width=\"1.8\"/>\n            <line x1=\"112\" y1=\"64\" x2=\"158\" y2=\"64\" stroke=\"#9cc4ef\" stroke-width=\"1.4\"/>\n            <line x1=\"128\" y1=\"28\" x2=\"128\" y2=\"60\" stroke=\"#9cc4ef\" stroke-width=\"1.2\" stroke-dasharray=\"3 3\"/>\n            <text x=\"114\" y=\"30\" font-size=\"9\" fill=\"#255ab3\" font-weight=\"700\">勘探线剖面</text>\n          </g>\n          <!-- 柱状图 -->\n          <g>\n            <rect x=\"180\" y=\"22\" width=\"14\" height=\"50\" rx=\"3\" fill=\"#fff\" stroke=\"#2f6fd6\" stroke-width=\"1.8\"/>\n            <rect x=\"181\" y=\"26\" width=\"12\" height=\"10\" fill=\"#a3ded1\"/>\n            <rect x=\"181\" y=\"36\" width=\"12\" height=\"12\" fill=\"#c3a6ea\"/>\n            <rect x=\"181\" y=\"48\" width=\"12\" height=\"14\" fill=\"#8b5fc9\" opacity=\".5\"/>\n            <rect x=\"181\" y=\"62\" width=\"12\" height=\"8\" fill=\"#d7b8ec\"/>\n          </g>\n          <!-- 批量出图箭头 -->\n          <g stroke=\"#255ab3\" stroke-width=\"2.4\" fill=\"none\" stroke-linecap=\"round\">\n            <line x1=\"64\" y1=\"84\" x2=\"64\" y2=\"100\"/>\n            <line x1=\"136\" y1=\"84\" x2=\"136\" y2=\"100\"/>\n          </g>\n          <path d=\"M64,84 l-4,6 M64,84 l4,6 M136,84 l-4,6 M136,84 l4,6\" stroke=\"#255ab3\" stroke-width=\"2\" fill=\"none\"/>\n          <text x=\"76\" y=\"102\" font-size=\"10\" fill=\"#255ab3\" font-weight=\"800\">模板化批量出图</text>\n        </svg>"
      },
      {
        "title": "储量报表输出",
        "sub": [
          "保有 / 动用储量",
          "三角形单元报表自动生成"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 储量报表 -->\n          <g>\n            <rect x=\"36\" y=\"22\" width=\"88\" height=\"78\" rx=\"6\" fill=\"#fff\" stroke=\"#2f6fd6\" stroke-width=\"2\"/>\n            <rect x=\"36\" y=\"22\" width=\"88\" height=\"16\" rx=\"6\" fill=\"rgba(47,111,214,.25)\"/>\n            <!-- 饼图 -->\n            <g transform=\"translate(62,60)\">\n              <circle r=\"16\" fill=\"rgba(47,111,214,.25)\" stroke=\"#2f6fd6\" stroke-width=\"1.6\"/>\n              <path d=\"M0,0 L16,0 A16,16 0 0 1 -8,13.8 Z\" fill=\"#2f6fd6\" opacity=\".85\"/>\n            </g>\n            <!-- 表行 -->\n            <g stroke=\"#9cc4ef\" stroke-width=\"1.2\">\n              <line x1=\"88\" y1=\"46\" x2=\"116\" y2=\"46\"/><line x1=\"88\" y1=\"58\" x2=\"116\" y2=\"58\"/>\n              <line x1=\"88\" y1=\"70\" x2=\"116\" y2=\"70\"/><line x1=\"88\" y1=\"82\" x2=\"116\" y2=\"82\"/>\n            </g>\n            <g fill=\"#2f6fd6\">\n              <rect x=\"88\" y=\"42\" width=\"20\" height=\"4\" rx=\"1.5\"/>\n              <rect x=\"88\" y=\"54\" width=\"24\" height=\"4\" rx=\"1.5\"/>\n              <rect x=\"88\" y=\"66\" width=\"18\" height=\"4\" rx=\"1.5\"/>\n              <rect x=\"88\" y=\"78\" width=\"22\" height=\"4\" rx=\"1.5\"/>\n            </g>\n          </g>\n          <!-- 保有/动用标签 -->\n          <g font-size=\"9.5\" fill=\"#255ab3\" font-weight=\"800\">\n            <text x=\"42\" y=\"106\">保有储量</text>\n            <text x=\"90\" y=\"106\">动用储量</text>\n          </g>\n          <!-- 自动生成勾 -->\n          <circle cx=\"172\" cy=\"60\" r=\"15\" fill=\"#2f6fd6\"/>\n          <polyline points=\"165,60 171,66 180,53\" fill=\"none\" stroke=\"#fff\" stroke-width=\"3\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/>\n          <text x=\"146\" y=\"94\" font-size=\"10\" fill=\"#255ab3\" font-weight=\"800\">自动生成</text>\n        </svg>"
      }
    ],
    "artifacts": [
      {
        "title": "勘查综合数据库",
        "sub": "钻孔、品位、勘探线数据一体管理",
        "tag": "阶段成果 ①",
        "icon": "<svg width=\"28\" height=\"28\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#0e8f9b\" stroke-width=\"1.8\" stroke-linecap=\"round\">\n        <ellipse cx=\"12\" cy=\"5.5\" rx=\"7\" ry=\"2.5\"/>\n        <path d=\"M5 5.5v13c0 1.4 3.1 2.5 7 2.5s7-1.1 7-2.5v-13\"/>\n        <path d=\"M5 12c0 1.4 3.1 2.5 7 2.5s7-1.1 7-2.5\"/>\n      </svg>"
      },
      {
        "title": "矿体三维模型",
        "sub": "线框模型与块体品位模型",
        "tag": "阶段成果 ②",
        "icon": "<svg width=\"28\" height=\"28\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#8b5fc9\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <path d=\"M12 3l8 4.5v9L12 21l-8-4.5v-9z\"/>\n        <path d=\"M12 3v9M4 7.5l8 4.5 8-4.5M12 12v9\" opacity=\".55\"/>\n      </svg>"
      },
      {
        "title": "图纸报表成果包",
        "sub": "图报模板化输出，反哺模型更新",
        "tag": "阶段成果 ③",
        "icon": "<svg width=\"28\" height=\"28\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#2f6fd6\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <path d=\"M6 3h9l4 4v14H6z\"/>\n        <path d=\"M14 3v5h5\"/>\n        <path d=\"M9 14l2 2 4-4\"/>\n      </svg>"
      }
    ],
    "feedback": "⟲ 成果反哺 · 矿体模型动态更新闭环"
  },
  {
    "key": "tunnel",
    "label": "巷道测量数字化",
    "desc": "外业采集 → 数字化成图 → 算量出数：断面套绘与储量收方一键出数，成果反哺测量台账。",
    "stages": [
      {
        "label": [
          "外业",
          "采集"
        ],
        "en": "FIELD SURVEY",
        "icon": "<svg width=\"38\" height=\"38\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#0e8f9b\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <path d=\"M12 3v4\"/><path d=\"M8 21l4-14 4 14\"/>\n        <path d=\"M5 21h14\"/><circle cx=\"12\" cy=\"5\" r=\"2\"/>\n        <path d=\"M12 7l7 9M12 7l-7 9\" opacity=\".45\"/>\n      </svg>"
      },
      {
        "label": [
          "数字化",
          "成图"
        ],
        "en": "DIGITIZE & DRAW",
        "icon": "<svg width=\"38\" height=\"38\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#8b5fc9\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <rect x=\"3\" y=\"4\" width=\"8\" height=\"16\" rx=\"1.5\"/>\n        <path d=\"M5.5 8h3M5.5 11h3M5.5 14h2\"/>\n        <path d=\"M14 12h4M14 12l2.5-2.5M14 12l2.5 2.5\"/>\n        <rect x=\"19\" y=\"6\" width=\"2.5\" height=\"12\" rx=\"0.8\" opacity=\".6\"/>\n      </svg>"
      },
      {
        "label": [
          "算量",
          "出数"
        ],
        "en": "VOLUME & REPORT",
        "icon": "<svg width=\"38\" height=\"38\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#2f6fd6\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <path d=\"M4 19h16\"/><path d=\"M4 19V9l5 3 5-6 6 4\"/>\n        <path d=\"M9 12v7M14 6v13\"/>\n        <path d=\"M20 15v4\" opacity=\".6\"/>\n      </svg>"
      }
    ],
    "nodes": [
      {
        "title": "断面测量采集",
        "sub": [
          "全站仪 · 激光测距",
          "掌子面与导线点实测"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 巷道轮廓 -->\n          <path d=\"M28,96 L28,58 Q42,40 60,44 L60,96 Z\" fill=\"#bfe9e0\" opacity=\".5\"/>\n          <path d=\"M28,96 L28,58 Q42,40 60,44\" fill=\"none\" stroke=\"#0b6f78\" stroke-width=\"2\"/>\n          <line x1=\"28\" y1=\"96\" x2=\"188\" y2=\"96\" stroke=\"#7fdcc8\" stroke-width=\"2\"/>\n          <!-- 全站仪三脚架 -->\n          <g stroke=\"#0b6f78\" stroke-width=\"2\" fill=\"none\" stroke-linecap=\"round\">\n            <line x1=\"98\" y1=\"44\" x2=\"84\" y2=\"92\"/>\n            <line x1=\"98\" y1=\"44\" x2=\"112\" y2=\"92\"/>\n            <line x1=\"98\" y1=\"44\" x2=\"98\" y2=\"94\"/>\n          </g>\n          <rect x=\"88\" y=\"28\" width=\"20\" height=\"16\" rx=\"3\" fill=\"#0e8f9b\"/>\n          <circle cx=\"98\" cy=\"24\" r=\"4\" fill=\"#fff\" stroke=\"#0b6f78\" stroke-width=\"1.8\"/>\n          <!-- 照准线与掌子面测点 -->\n          <g stroke=\"#0e8f9b\" stroke-width=\"1.4\" stroke-dasharray=\"4 4\" opacity=\".85\">\n            <line x1=\"104\" y1=\"34\" x2=\"146\" y2=\"48\"/>\n            <line x1=\"104\" y1=\"34\" x2=\"160\" y2=\"66\"/>\n            <line x1=\"104\" y1=\"34\" x2=\"150\" y2=\"86\"/>\n          </g>\n          <path d=\"M136,40 Q168,52 176,96\" fill=\"none\" stroke=\"#0e8f9b\" stroke-width=\"2\"/>\n          <g fill=\"#0e8f9b\">\n            <circle cx=\"146\" cy=\"48\" r=\"3.4\"/><circle cx=\"160\" cy=\"66\" r=\"3.4\"/><circle cx=\"150\" cy=\"86\" r=\"3.4\"/>\n          </g>\n          <text x=\"182\" y=\"44\" font-size=\"10\" fill=\"#0b6f78\" font-weight=\"700\">掌子面</text>\n        </svg>"
      },
      {
        "title": "数据数字化",
        "sub": [
          "原始记录电子化",
          "导线平差与坐标换算"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 纸质记录本 -->\n          <g>\n            <rect x=\"26\" y=\"26\" width=\"46\" height=\"60\" rx=\"5\" fill=\"#fff\" stroke=\"#8b5fc9\" stroke-width=\"2\"/>\n            <line x1=\"34\" y1=\"40\" x2=\"64\" y2=\"40\" stroke=\"#c9b3ec\" stroke-width=\"1.8\"/>\n            <line x1=\"34\" y1=\"50\" x2=\"60\" y2=\"50\" stroke=\"#c9b3ec\" stroke-width=\"1.8\"/>\n            <line x1=\"34\" y1=\"60\" x2=\"64\" y2=\"60\" stroke=\"#c9b3ec\" stroke-width=\"1.8\"/>\n            <line x1=\"34\" y1=\"70\" x2=\"56\" y2=\"70\" stroke=\"#c9b3ec\" stroke-width=\"1.8\"/>\n            <line x1=\"26\" y1=\"34\" x2=\"26\" y2=\"78\" stroke=\"#8b5fc9\" stroke-width=\"3\"/>\n          </g>\n          <!-- 数字化转换 -->\n          <g stroke=\"#8b5fc9\" stroke-width=\"2.4\" fill=\"none\" stroke-linecap=\"round\">\n            <line x1=\"82\" y1=\"56\" x2=\"128\" y2=\"56\"/>\n            <path d=\"M120,48 L130,56 L120,64\" fill=\"none\"/>\n          </g>\n          <circle cx=\"105\" cy=\"42\" r=\"10\" fill=\"#fff\" stroke=\"#8b5fc9\" stroke-width=\"2\"/>\n          <g stroke=\"#8b5fc9\" stroke-width=\"1.6\" stroke-linecap=\"round\">\n            <line x1=\"105\" y1=\"29\" x2=\"105\" y2=\"33\"/><line x1=\"105\" y1=\"51\" x2=\"105\" y2=\"55\"/>\n            <line x1=\"92\" y1=\"42\" x2=\"96\" y2=\"42\"/><line x1=\"114\" y1=\"42\" x2=\"118\" y2=\"42\"/>\n            <line x1=\"96\" y1=\"33\" x2=\"99\" y2=\"36\"/><line x1=\"111\" y1=\"48\" x2=\"114\" y2=\"51\"/>\n          </g>\n          <!-- 电子表格 -->\n          <g>\n            <rect x=\"140\" y=\"26\" width=\"56\" height=\"60\" rx=\"5\" fill=\"#fff\" stroke=\"#8b5fc9\" stroke-width=\"2\"/>\n            <rect x=\"140\" y=\"26\" width=\"56\" height=\"14\" rx=\"5\" fill=\"#8b5fc9\" opacity=\".25\"/>\n            <g stroke=\"#c9b3ec\" stroke-width=\"1.2\">\n              <line x1=\"140\" y1=\"40\" x2=\"196\" y2=\"40\"/><line x1=\"140\" y1=\"54\" x2=\"196\" y2=\"54\"/><line x1=\"140\" y1=\"68\" x2=\"196\" y2=\"68\"/>\n              <line x1=\"159\" y1=\"40\" x2=\"159\" y2=\"86\"/><line x1=\"178\" y1=\"40\" x2=\"178\" y2=\"86\"/>\n            </g>\n            <g fill=\"#8b5fc9\"><circle cx=\"150\" cy=\"47\" r=\"2.4\"/><circle cx=\"169\" cy=\"47\" r=\"2.4\"/><circle cx=\"188\" cy=\"47\" r=\"2.4\"/><circle cx=\"150\" cy=\"61\" r=\"2.4\"/><circle cx=\"169\" cy=\"61\" r=\"2.4\"/></g>\n          </g>\n        </svg>"
      },
      {
        "title": "中心线生成",
        "sub": [
          "导线点拟合巷道中线",
          "标定里程、坡度与方位"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 巷道两帮示意 -->\n          <path d=\"M24,92 Q60,72 108,78 Q160,84 192,66\" fill=\"none\" stroke=\"#c3a6ea\" stroke-width=\"8\" opacity=\".45\" stroke-linecap=\"round\"/>\n          <!-- 巷道中心线 -->\n          <path d=\"M24,84 Q60,64 108,70 Q160,76 192,58\" fill=\"none\" stroke=\"#8b5fc9\" stroke-width=\"2.6\" stroke-dasharray=\"8 5\"/>\n          <!-- 导线点与里程桩 -->\n          <g fill=\"#6f46a8\">\n            <circle cx=\"24\" cy=\"84\" r=\"4.4\"/><circle cx=\"80\" cy=\"70\" r=\"4.4\"/>\n            <circle cx=\"140\" cy=\"72\" r=\"4.4\"/><circle cx=\"192\" cy=\"58\" r=\"4.4\"/>\n          </g>\n          <!-- 横断面刻度 -->\n          <g stroke=\"#c3a6ea\" stroke-width=\"1.6\">\n            <line x1=\"52\" y1=\"62\" x2=\"52\" y2=\"88\"/>\n            <line x1=\"108\" y1=\"58\" x2=\"108\" y2=\"84\"/>\n            <line x1=\"166\" y1=\"54\" x2=\"166\" y2=\"80\"/>\n          </g>\n          <!-- 里程标注 -->\n          <g font-size=\"9.5\" fill=\"#6f46a8\" font-weight=\"700\">\n            <text x=\"66\" y=\"100\">K0+080</text>\n            <text x=\"130\" y=\"98\">K0+140</text>\n          </g>\n          <!-- 坡度标注 -->\n          <path d=\"M26,34 L86,42\" stroke=\"#8b5fc9\" stroke-width=\"1.8\"/>\n          <polygon points=\"92,43 80,38 82,48\" fill=\"#8b5fc9\"/>\n          <text x=\"94\" y=\"46\" font-size=\"10\" fill=\"#6f46a8\" font-weight=\"700\">+3‰</text>\n        </svg>"
      },
      {
        "title": "断面图绘制",
        "sub": [
          "实测断面套绘设计断面",
          "超欠挖自动识别"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 超挖区填充 -->\n          <path d=\"M56,88 L56,52 Q74,26 98,30 Q120,34 130,58 L130,88 Z\" fill=\"rgba(139,95,201,.16)\"/>\n          <!-- 设计轮廓（虚线） -->\n          <path d=\"M62,88 L62,54 Q80,32 100,36 Q118,40 124,58 L124,88\"\n                fill=\"none\" stroke=\"#9cc4ef\" stroke-width=\"2.2\" stroke-dasharray=\"7 5\"/>\n          <!-- 实测轮廓（实线） -->\n          <path d=\"M56,88 L56,52 Q74,26 98,30 Q120,34 130,58 L130,88\"\n                fill=\"none\" stroke=\"#8b5fc9\" stroke-width=\"2.6\"/>\n          <!-- 底板 -->\n          <line x1=\"48\" y1=\"88\" x2=\"140\" y2=\"88\" stroke=\"#6f46a8\" stroke-width=\"2.4\"/>\n          <!-- 图例 -->\n          <g font-size=\"9.5\" font-weight=\"700\">\n            <text x=\"146\" y=\"44\" fill=\"#6f46a8\">实测轮廓</text>\n            <text x=\"146\" y=\"62\" fill=\"#4a7ec4\">设计轮廓</text>\n            <text x=\"146\" y=\"80\" fill=\"#b06a9e\">超挖区</text>\n          </g>\n          <line x1=\"146\" y1=\"34\" x2=\"166\" y2=\"34\" stroke=\"#8b5fc9\" stroke-width=\"2\"/>\n          <line x1=\"146\" y1=\"52\" x2=\"166\" y2=\"52\" stroke=\"#9cc4ef\" stroke-width=\"2\" stroke-dasharray=\"5 4\"/>\n          <rect x=\"146\" y=\"70\" width=\"20\" height=\"10\" fill=\"rgba(139,95,201,.2)\"/>\n          <!-- 超挖标注 -->\n          <path d=\"M132,44 Q140,40 146,40\" stroke=\"#b06a9e\" stroke-width=\"1.6\" fill=\"none\"/>\n          <circle cx=\"132\" cy=\"45\" r=\"2.6\" fill=\"#b06a9e\"/>\n        </svg>"
      },
      {
        "title": "储量断面算量",
        "sub": [
          "断面法计算体积",
          "逐月进度收方与平衡"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 断面1 -->\n          <g>\n            <path d=\"M34,84 L34,58 Q50,40 68,44 Q84,48 90,62 L90,84 Z\" fill=\"rgba(47,111,214,.28)\" stroke=\"#2f6fd6\" stroke-width=\"2.2\"/>\n            <line x1=\"26\" y1=\"84\" x2=\"98\" y2=\"84\" stroke=\"#255ab3\" stroke-width=\"2.2\"/>\n            <text x=\"54\" y=\"30\" font-size=\"11\" fill=\"#255ab3\" font-weight=\"800\">A₁</text>\n          </g>\n          <!-- 断面2 -->\n          <g>\n            <path d=\"M132,84 L132,60 Q148,44 166,48 Q180,52 186,64 L186,84 Z\" fill=\"rgba(47,111,214,.28)\" stroke=\"#2f6fd6\" stroke-width=\"2.2\"/>\n            <line x1=\"124\" y1=\"84\" x2=\"194\" y2=\"84\" stroke=\"#255ab3\" stroke-width=\"2.2\"/>\n            <text x=\"152\" y=\"32\" font-size=\"11\" fill=\"#255ab3\" font-weight=\"800\">A₂</text>\n          </g>\n          <!-- 间距 L -->\n          <g stroke=\"#255ab3\" stroke-width=\"2\">\n            <line x1=\"98\" y1=\"72\" x2=\"124\" y2=\"72\"/>\n            <path d=\"M98,66 L90,72 L98,78 M124,66 L132,72 L124,78\" fill=\"none\"/>\n          </g>\n          <text x=\"104\" y=\"62\" font-size=\"10.5\" fill=\"#255ab3\" font-weight=\"800\">L</text>\n          <!-- 体积公式 -->\n          <rect x=\"52\" y=\"92\" width=\"130\" height=\"0\" fill=\"none\"/>\n          <text x=\"216\" y=\"104\" font-size=\"0\"> </text>\n          <text x=\"66\" y=\"103\" font-size=\"11\" fill=\"#255ab3\" font-weight=\"800\">V = (A₁+A₂)/2 × L</text>\n        </svg>"
      },
      {
        "title": "一键出数",
        "sub": [
          "储量报表 · 断面图册",
          "收方台账自动生成"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 收方台账表 -->\n          <g>\n            <rect x=\"30\" y=\"24\" width=\"96\" height=\"76\" rx=\"6\" fill=\"#fff\" stroke=\"#2f6fd6\" stroke-width=\"2\"/>\n            <rect x=\"30\" y=\"24\" width=\"96\" height=\"16\" rx=\"6\" fill=\"rgba(47,111,214,.25)\"/>\n            <g stroke=\"#9cc4ef\" stroke-width=\"1.2\">\n              <line x1=\"30\" y1=\"40\" x2=\"126\" y2=\"40\"/><line x1=\"30\" y1=\"54\" x2=\"126\" y2=\"54\"/>\n              <line x1=\"30\" y1=\"68\" x2=\"126\" y2=\"68\"/><line x1=\"30\" y1=\"82\" x2=\"126\" y2=\"82\"/>\n              <line x1=\"66\" y1=\"24\" x2=\"66\" y2=\"100\"/><line x1=\"98\" y1=\"24\" x2=\"98\" y2=\"100\"/>\n            </g>\n            <g fill=\"#2f6fd6\">\n              <rect x=\"40\" y=\"58\" width=\"18\" height=\"6\" rx=\"2\"/><rect x=\"72\" y=\"58\" width=\"18\" height=\"6\" rx=\"2\"/>\n              <rect x=\"40\" y=\"72\" width=\"22\" height=\"6\" rx=\"2\"/><rect x=\"72\" y=\"72\" width=\"14\" height=\"6\" rx=\"2\"/>\n            </g>\n          </g>\n          <!-- 断面缩略图 -->\n          <g>\n            <rect x=\"140\" y=\"24\" width=\"52\" height=\"44\" rx=\"6\" fill=\"#fff\" stroke=\"#2f6fd6\" stroke-width=\"2\"/>\n            <path d=\"M148,60 L148,44 Q158,34 168,37 Q176,40 180,48 L180,60\" fill=\"none\" stroke=\"#2f6fd6\" stroke-width=\"1.8\"/>\n            <line x1=\"144\" y1=\"60\" x2=\"186\" y2=\"60\" stroke=\"#9cc4ef\" stroke-width=\"1.6\"/>\n          </g>\n          <!-- 一键出数按钮 -->\n          <g>\n            <rect x=\"140\" y=\"78\" width=\"60\" height=\"20\" rx=\"10\" fill=\"#2f6fd6\"/>\n            <text x=\"170\" y=\"92\" font-size=\"10.5\" fill=\"#fff\" font-weight=\"800\" text-anchor=\"middle\">一键出数</text>\n          </g>\n        </svg>"
      }
    ],
    "artifacts": [
      {
        "title": "数字化测量台账",
        "sub": "导线点、断面数据电子化入库",
        "tag": "阶段成果 ①",
        "icon": "<svg width=\"28\" height=\"28\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#0e8f9b\" stroke-width=\"1.8\" stroke-linecap=\"round\">\n        <ellipse cx=\"12\" cy=\"5.5\" rx=\"7\" ry=\"2.5\"/>\n        <path d=\"M5 5.5v13c0 1.4 3.1 2.5 7 2.5s7-1.1 7-2.5v-13\"/>\n        <path d=\"M5 12c0 1.4 3.1 2.5 7 2.5s7-1.1 7-2.5\"/>\n      </svg>"
      },
      {
        "title": "巷道断面图集",
        "sub": "实测与设计断面套绘图册",
        "tag": "阶段成果 ②",
        "icon": "<svg width=\"28\" height=\"28\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#8b5fc9\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <path d=\"M4 19h16\"/><path d=\"M4 19V13h5v6M9 13V8h6v11M15 8v-4h5v15\"/>\n      </svg>"
      },
      {
        "title": "储量收方成果包",
        "sub": "报表台账自动生成，反哺台账更新",
        "tag": "阶段成果 ③",
        "icon": "<svg width=\"28\" height=\"28\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#2f6fd6\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <path d=\"M6 3h9l4 4v14H6z\"/>\n        <path d=\"M14 3v5h5\"/>\n        <path d=\"M9 14l2 2 4-4\"/>\n      </svg>"
      }
    ],
    "feedback": "⟲ 成果反哺 · 测量台账持续更新闭环"
  },
  {
    "key": "surface",
    "label": "表面模型算量",
    "desc": "数据准备 → 建模分析 → 算量出图：六节点沿数据链流转，成果反哺地表模型迭代闭环。",
    "stages": [
      {
        "label": [
          "数据",
          "准备"
        ],
        "en": "DATA READY",
        "icon": "<svg width=\"38\" height=\"38\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#0e8f9b\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <rect x=\"8\" y=\"9\" width=\"8\" height=\"6\" rx=\"1.5\"/>\n        <path d=\"M8 10L4 7M8 14l-4 3M16 10l4-3M16 14l4 3\"/>\n        <circle cx=\"4\" cy=\"7\" r=\"1.4\"/><circle cx=\"4\" cy=\"17\" r=\"1.4\"/>\n        <circle cx=\"20\" cy=\"7\" r=\"1.4\"/><circle cx=\"20\" cy=\"17\" r=\"1.4\"/>\n        <path d=\"M12 15v3\"/>\n      </svg>"
      },
      {
        "label": [
          "建模",
          "分析"
        ],
        "en": "MODELING",
        "icon": "<svg width=\"38\" height=\"38\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#8b5fc9\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <path d=\"M3 17l5-7 4 5 3-4 6 6\"/>\n        <path d=\"M3 20h18\"/>\n        <path d=\"M8 10l2-3 3 3\"/>\n      </svg>"
      },
      {
        "label": [
          "算量",
          "出图"
        ],
        "en": "VOLUME & OUTPUT",
        "icon": "<svg width=\"38\" height=\"38\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#2f6fd6\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <path d=\"M4 20V8l8-4 8 4v12\"/>\n        <path d=\"M4 20h16M9 20v-6h6v6\"/>\n        <path d=\"M12 4v4\"/>\n      </svg>"
      }
    ],
    "nodes": [
      {
        "title": "数据采集",
        "sub": [
          "无人机航测 · 地形测点",
          "钻孔数据统一汇入"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 地形面 -->\n          <polygon points=\"38,78 108,52 178,78 108,104\" fill=\"#bfe9e0\"/>\n          <polygon points=\"38,78 108,64 178,78 108,92\" fill=\"#a3ded1\" opacity=\".7\"/>\n          <!-- 测点 -->\n          <g fill=\"#0e8f9b\">\n            <circle cx=\"70\" cy=\"80\" r=\"3\"/><circle cx=\"95\" cy=\"72\" r=\"3\"/>\n            <circle cx=\"122\" cy=\"78\" r=\"3\"/><circle cx=\"146\" cy=\"82\" r=\"3\"/>\n            <circle cx=\"108\" cy=\"88\" r=\"3\"/><circle cx=\"84\" cy=\"90\" r=\"3\"/><circle cx=\"132\" cy=\"92\" r=\"3\"/>\n          </g>\n          <!-- 无人机 -->\n          <g stroke=\"#0b6f78\" stroke-width=\"2\" fill=\"#fff\">\n            <rect x=\"96\" y=\"18\" width=\"24\" height=\"12\" rx=\"4\" fill=\"#0e8f9b\"/>\n            <line x1=\"86\" y1=\"16\" x2=\"106\" y2=\"16\"/><line x1=\"110\" y1=\"16\" x2=\"130\" y2=\"16\"/>\n            <line x1=\"86\" y1=\"30\" x2=\"106\" y2=\"30\"/><line x1=\"110\" y1=\"30\" x2=\"130\" y2=\"30\"/>\n          </g>\n          <circle cx=\"86\" cy=\"16\" r=\"4\" fill=\"none\" stroke=\"#0b6f78\" stroke-width=\"1.6\"/>\n          <circle cx=\"106\" cy=\"16\" r=\"4\" fill=\"none\" stroke=\"#0b6f78\" stroke-width=\"1.6\"/>\n          <circle cx=\"110\" cy=\"16\" r=\"4\" fill=\"none\" stroke=\"#0b6f78\" stroke-width=\"1.6\"/>\n          <circle cx=\"130\" cy=\"16\" r=\"4\" fill=\"none\" stroke=\"#0b6f78\" stroke-width=\"1.6\"/>\n          <circle cx=\"86\" cy=\"30\" r=\"4\" fill=\"none\" stroke=\"#0b6f78\" stroke-width=\"1.6\"/>\n          <circle cx=\"106\" cy=\"30\" r=\"4\" fill=\"none\" stroke=\"#0b6f78\" stroke-width=\"1.6\"/>\n          <circle cx=\"110\" cy=\"30\" r=\"4\" fill=\"none\" stroke=\"#0b6f78\" stroke-width=\"1.6\"/>\n          <circle cx=\"130\" cy=\"30\" r=\"4\" fill=\"none\" stroke=\"#0b6f78\" stroke-width=\"1.6\"/>\n          <!-- 扫描射线 -->\n          <g stroke=\"#0e8f9b\" stroke-width=\"1.4\" stroke-dasharray=\"4 4\" opacity=\".8\">\n            <line x1=\"98\" y1=\"34\" x2=\"70\" y2=\"78\"/><line x1=\"108\" y1=\"34\" x2=\"108\" y2=\"86\"/>\n            <line x1=\"118\" y1=\"34\" x2=\"146\" y2=\"80\"/>\n          </g>\n        </svg>"
      },
      {
        "title": "数据预处理",
        "sub": [
          "点云去噪 · 粗差剔除",
          "坐标配准与高程校正"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 左侧散乱点云 -->\n          <g fill=\"#8b5fc9\" opacity=\".55\">\n            <circle cx=\"34\" cy=\"46\" r=\"3\"/><circle cx=\"48\" cy=\"34\" r=\"3\"/><circle cx=\"42\" cy=\"62\" r=\"3\"/>\n            <circle cx=\"60\" cy=\"52\" r=\"3\"/><circle cx=\"56\" cy=\"74\" r=\"3\"/><circle cx=\"38\" cy=\"82\" r=\"3\"/>\n          </g>\n          <g stroke=\"#c9b3ec\" stroke-width=\"1.2\"><line x1=\"40\" y1=\"42\" x2=\"44\" y2=\"58\"/><line x1=\"52\" y1=\"38\" x2=\"58\" y2=\"70\"/></g>\n          <!-- 漏斗过滤器 -->\n          <path d=\"M84 28 L140 28 L122 54 L122 78 L102 78 L102 54 Z\" fill=\"#fff\" stroke=\"#8b5fc9\" stroke-width=\"2.2\" stroke-linejoin=\"round\"/>\n          <line x1=\"112\" y1=\"60\" x2=\"112\" y2=\"74\" stroke=\"#8b5fc9\" stroke-width=\"2.4\" stroke-linecap=\"round\"/>\n          <!-- 右侧规整点云网格 -->\n          <g fill=\"#8b5fc9\">\n            <circle cx=\"164\" cy=\"46\" r=\"3\"/><circle cx=\"180\" cy=\"46\" r=\"3\"/><circle cx=\"196\" cy=\"46\" r=\"3\"/>\n            <circle cx=\"164\" cy=\"62\" r=\"3\"/><circle cx=\"180\" cy=\"62\" r=\"3\"/><circle cx=\"196\" cy=\"62\" r=\"3\"/>\n            <circle cx=\"164\" cy=\"78\" r=\"3\"/><circle cx=\"180\" cy=\"78\" r=\"3\"/><circle cx=\"196\" cy=\"78\" r=\"3\"/>\n          </g>\n          <g stroke=\"#c9b3ec\" stroke-width=\"1\">\n            <line x1=\"164\" y1=\"46\" x2=\"196\" y2=\"46\"/><line x1=\"164\" y1=\"62\" x2=\"196\" y2=\"62\"/><line x1=\"164\" y1=\"78\" x2=\"196\" y2=\"78\"/>\n            <line x1=\"164\" y1=\"46\" x2=\"164\" y2=\"78\"/><line x1=\"180\" y1=\"46\" x2=\"180\" y2=\"78\"/><line x1=\"196\" y1=\"46\" x2=\"196\" y2=\"78\"/>\n          </g>\n          <!-- 剔除的噪点 -->\n          <g stroke=\"#e08a8a\" stroke-width=\"1.6\">\n            <line x1=\"30\" y1=\"20\" x2=\"38\" y2=\"28\"/><line x1=\"38\" y1=\"20\" x2=\"30\" y2=\"28\"/>\n            <line x1=\"66\" y1=\"24\" x2=\"74\" y2=\"32\"/><line x1=\"74\" y1=\"24\" x2=\"66\" y2=\"32\"/>\n          </g>\n        </svg>"
      },
      {
        "title": "地表建模",
        "sub": [
          "TIN 三角网构网",
          "生成三维地表曲面与等高线"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- TIN 三角网曲面 -->\n          <polygon points=\"30,84 108,44 186,84 108,104\" fill=\"#e6dcf7\"/>\n          <g stroke=\"#8b5fc9\" stroke-width=\"1.6\" fill=\"none\">\n            <path d=\"M30,84 L108,44 L186,84 L108,104 Z\"/>\n            <path d=\"M30,84 L78,66 L108,44 M78,66 L108,104 M108,44 L138,64 L186,84 M138,64 L108,104\"/>\n            <path d=\"M78,66 L138,64\"/>\n          </g>\n          <g fill=\"#6f46a8\">\n            <circle cx=\"30\" cy=\"84\" r=\"3\"/><circle cx=\"108\" cy=\"44\" r=\"3\"/><circle cx=\"186\" cy=\"84\" r=\"3\"/>\n            <circle cx=\"108\" cy=\"104\" r=\"3\"/><circle cx=\"78\" cy=\"66\" r=\"3\"/><circle cx=\"138\" cy=\"64\" r=\"3\"/>\n          </g>\n          <!-- 等高线 -->\n          <g stroke=\"#c3a6ea\" stroke-width=\"1.4\" fill=\"none\" stroke-dasharray=\"5 4\">\n            <path d=\"M52,82 Q108,58 164,82\"/>\n            <path d=\"M70,90 Q108,72 146,90\"/>\n          </g>\n          <!-- 高程标注 -->\n          <g font-family=\"inherit\" font-size=\"10\" fill=\"#6f46a8\" font-weight=\"700\">\n            <text x=\"112\" y=\"40\">H₁</text><text x=\"82\" y=\"62\">H₂</text><text x=\"142\" y=\"60\">H₃</text>\n          </g>\n        </svg>"
      },
      {
        "title": "边界圈定",
        "sub": [
          "圈定开采范围",
          "布置设计边坡线与计算单元"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 地形面 -->\n          <polygon points=\"30,80 108,48 186,80 108,102\" fill=\"#e6dcf7\"/>\n          <!-- 开采边界 -->\n          <polygon points=\"62,78 108,56 158,74 124,94 78,94\" fill=\"rgba(139,95,201,.16)\"\n                   stroke=\"#8b5fc9\" stroke-width=\"2.4\" stroke-dasharray=\"7 5\" stroke-linejoin=\"round\"/>\n          <!-- 边界拐点桩 -->\n          <g fill=\"#fff\" stroke=\"#6f46a8\" stroke-width=\"2\">\n            <circle cx=\"62\" cy=\"78\" r=\"4.5\"/><circle cx=\"108\" cy=\"56\" r=\"4.5\"/>\n            <circle cx=\"158\" cy=\"74\" r=\"4.5\"/><circle cx=\"124\" cy=\"94\" r=\"4.5\"/><circle cx=\"78\" cy=\"94\" r=\"4.5\"/>\n          </g>\n          <!-- 边坡线示意 -->\n          <g stroke=\"#c3a6ea\" stroke-width=\"1.4\">\n            <line x1=\"62\" y1=\"78\" x2=\"46\" y2=\"88\"/><line x1=\"158\" y1=\"74\" x2=\"174\" y2=\"84\"/>\n          </g>\n          <!-- 标题旗 -->\n          <line x1=\"108\" y1=\"56\" x2=\"108\" y2=\"34\" stroke=\"#6f46a8\" stroke-width=\"2\"/>\n          <polygon points=\"108,34 128,39 108,44\" fill=\"#8b5fc9\"/>\n          <text x=\"112\" y=\"28\" font-size=\"10\" fill=\"#6f46a8\" font-weight=\"700\">开采范围</text>\n        </svg>"
      },
      {
        "title": "土方算量",
        "sub": [
          "挖方 / 填方分区",
          "DTM 法算体积并平衡比对"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 挖方块 -->\n          <g>\n            <polygon points=\"30,52 66,40 102,52 66,64\" fill=\"#7fb2e8\"/>\n            <polygon points=\"30,52 66,64 66,92 30,80\" fill=\"#4a86cf\"/>\n            <polygon points=\"102,52 66,64 66,92 102,80\" fill=\"#3568ab\"/>\n            <line x1=\"66\" y1=\"22\" x2=\"66\" y2=\"38\" stroke=\"#2f6fd6\" stroke-width=\"2.4\" marker-end=\"url(#arrD)\"/>\n            <text x=\"54\" y=\"18\" font-size=\"11\" fill=\"#255ab3\" font-weight=\"800\">挖方 −</text>\n          </g>\n          <!-- 填方块 -->\n          <g>\n            <polygon points=\"118,58 154,46 190,58 154,70\" fill=\"#7fb2e8\"/>\n            <polygon points=\"118,58 154,70 154,94 118,82\" fill=\"#4a86cf\"/>\n            <polygon points=\"190,58 154,70 154,94 190,82\" fill=\"#3568ab\"/>\n            <line x1=\"154\" y1=\"38\" x2=\"154\" y2=\"26\" stroke=\"#2f6fd6\" stroke-width=\"2.4\"/>\n            <polygon points=\"154,20 149,30 159,30\" fill=\"#2f6fd6\"/>\n            <text x=\"140\" y=\"18\" font-size=\"11\" fill=\"#255ab3\" font-weight=\"800\">填方 +</text>\n          </g>\n          <!-- 中间平衡符号 -->\n          <g stroke=\"#255ab3\" stroke-width=\"2\" fill=\"none\">\n            <line x1=\"108\" y1=\"62\" x2=\"108\" y2=\"86\"/>\n            <path d=\"M100,74 L108,86 L116,74\" fill=\"none\"/>\n          </g>\n          <defs>\n            <marker id=\"arrD\" viewBox=\"0 0 10 10\" refX=\"5\" refY=\"8\" markerWidth=\"7\" markerHeight=\"7\" orient=\"auto\">\n              <path d=\"M0 0L10 0L5 10z\" fill=\"#2f6fd6\"/>\n            </marker>\n          </defs>\n        </svg>"
      },
      {
        "title": "成果输出",
        "sub": [
          "土石方报表 · 断面图",
          "工程量清单自动生成"
        ],
        "pic": "<svg viewBox=\"0 0 216 112\">\n          <!-- 报表 -->\n          <g>\n            <rect x=\"58\" y=\"24\" width=\"62\" height=\"76\" rx=\"6\" fill=\"#fff\" stroke=\"#2f6fd6\" stroke-width=\"2\"/>\n            <polygon points=\"106,24 120,38 106,38\" fill=\"#bcd4f2\"/>\n            <g stroke=\"#9cc4ef\" stroke-width=\"2\" stroke-linecap=\"round\">\n              <line x1=\"68\" y1=\"48\" x2=\"110\" y2=\"48\"/><line x1=\"68\" y1=\"58\" x2=\"102\" y2=\"58\"/>\n              <line x1=\"68\" y1=\"68\" x2=\"110\" y2=\"68\"/>\n            </g>\n            <!-- 柱状图 -->\n            <g fill=\"#2f6fd6\">\n              <rect x=\"68\" y=\"80\" width=\"8\" height=\"12\" rx=\"1.5\"/>\n              <rect x=\"80\" y=\"74\" width=\"8\" height=\"18\" rx=\"1.5\"/>\n              <rect x=\"92\" y=\"78\" width=\"8\" height=\"14\" rx=\"1.5\"/>\n            </g>\n          </g>\n          <!-- 断面图 -->\n          <g>\n            <rect x=\"138\" y=\"24\" width=\"56\" height=\"50\" rx=\"6\" fill=\"#fff\" stroke=\"#2f6fd6\" stroke-width=\"2\"/>\n            <polyline points=\"144,62 154,48 164,54 174,40 186,56\" fill=\"none\" stroke=\"#2f6fd6\" stroke-width=\"2\"/>\n            <line x1=\"144\" y1=\"66\" x2=\"186\" y2=\"66\" stroke=\"#9cc4ef\" stroke-width=\"2\"/>\n          </g>\n          <!-- 清单勾 -->\n          <circle cx=\"166\" cy=\"86\" r=\"13\" fill=\"#2f6fd6\"/>\n          <polyline points=\"160,86 165,91 173,81\" fill=\"none\" stroke=\"#fff\" stroke-width=\"2.6\" stroke-linecap=\"round\" stroke-linejoin=\"round\"/>\n        </svg>"
      }
    ],
    "artifacts": [
      {
        "title": "原始点云数据集",
        "sub": "多源测点统一汇入、清洗入库",
        "tag": "阶段成果 ①",
        "icon": "<svg width=\"28\" height=\"28\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#0e8f9b\" stroke-width=\"1.8\" stroke-linecap=\"round\">\n        <circle cx=\"12\" cy=\"12\" r=\"8\"/><circle cx=\"12\" cy=\"12\" r=\"2.5\"/>\n        <path d=\"M12 4v3M12 17v3M4 12h3M17 12h3\"/>\n      </svg>"
      },
      {
        "title": "地表模型成果",
        "sub": "三维曲面、等高线与开采边界",
        "tag": "阶段成果 ②",
        "icon": "<svg width=\"28\" height=\"28\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#8b5fc9\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <path d=\"M3 17l5-7 4 5 3-4 6 6\"/>\n        <path d=\"M3 20h18\"/>\n      </svg>"
      },
      {
        "title": "算量成果包",
        "sub": "报表图纸清单，反哺模型迭代",
        "tag": "阶段成果 ③",
        "icon": "<svg width=\"28\" height=\"28\" viewBox=\"0 0 24 24\" fill=\"none\" stroke=\"#2f6fd6\" stroke-width=\"1.8\" stroke-linecap=\"round\" stroke-linejoin=\"round\">\n        <path d=\"M6 3h9l4 4v14H6z\"/>\n        <path d=\"M14 3v5h5\"/>\n        <path d=\"M9 14l2 2 4-4\"/>\n      </svg>"
      }
    ],
    "feedback": "⟲ 成果反哺 · 持续迭代闭环"
  }
]
