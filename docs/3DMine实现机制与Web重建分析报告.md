# 3DMine 2015.3 实现机制逆向分析报告

## 算法内核 · 业务规则 · 模板体系 · 存储设计 · Web 重建指南

> **分析对象**：3DMine 2015.3 x64（北京三地曼），主要取证目标 `bin/nt_x64/MineDrillHole.dll`（SHA-256 `c63e801b26d7296474c983b0ac2a9f4d5a46f41d73cde951eb97d1a7b21cd5b1`），并结合此前对 `MineGe.dll`、`MineBlock.dll`、`MineSQL.dll`、`Module_*` 及安装目录资源的结构化盘点。
> **取证工具**：REA `rea-agents 6.5.0` + Ghidra 12.1.4（静态反汇编/反编译）；辅助使用文件格式与资源目录解析。全程未运行目标程序。
> **分析日期**：2026-11-10。
> **授权口径**：个人学习研究 + 自有产品功能对标；仅做静态盘点，不复制代码、二进制或专有资源。本报告用于指导自研 Web 版矿山地质工程系统的架构与算法设计。

**证据分级**（全文统一）：

| 标记 | 含义 |
|---|---|
| 【观察】 | 反编译/反汇编、字符串、文件内容直接可见的事实，附地址或文件路径 |
| 【推断】 | 基于观察的合理工程推断，未被运行验证 |
| 【未知】 | 当前证据不足，需进一步取证或实测 |

---

## 0. 结论先行

1. 【观察】3DMine 的钻孔业务是**配置驱动**的：`common/database/drillhole_chn.3db`、`surveydb_chn.sdb` 是 XML 映射模板，把"表名/字段名"从代码中彻底剥离；`AcGeDrillHoleConstraint` 再把用户约束编译成 `WHERE` SQL。同一套二进制因此可适配任意 Access/SQL Server 表结构。
2. 【观察】钻孔轨迹解算有两种实现：`CaculateTrace` 按 `轨迹类型` 字段分流——`0` 用**直线段法**，非 `0` 用**圆弧插值法**；另有"无测斜→垂直孔""单测点→沿该点方向外推""超孔底→沿末方向延伸"三类退化分支。
3. 【观察】圆弧插值法的数学模型是精确的圆弧：圆心角 θ（度）→ 半径 `ρ = L / (θ·π/180)`，利用切向量叉积构造起止径向单位向量，圆心 `C = P0 − ρ·n1`，以 **≤3° 角度步长递归细分**，最后用弦长累加校正把折线总长精确拉回段长 `L`。
4. 【观察】样品组合是四段式流水线：**布尔表达式筛选 → 按深度连续性分段（间隙容差）→ 最小长度/权重阈值判定 → 长度加权平均**。筛选规则 = 最多 6 个子句（字段/运算符/阈值，代码内代称 `a`–`f`）以 OR 连接，再叠加用户自定义 `and/or` 表达式。
5. 【观察】组合值的加权平均有两种模式：`db+0x1CC == 1` 时**只统计正值样品**（负值/零值不进分母）；否则负值归零、且**段内空隙按零值计入分母**。逐字段还有上限截断（`min(value, limit)`，即特高品位处理）。
6. 【观察】组合结果写回采用**通用表 + 文本列**：`INSERT INTO [表]([工程号],[从],[至],[MARKVALUE],[COMPOTABLE],[PROCTYPE],[DYNCOLOR],[SAMPLEFIELD])`，其中 `MARKVALUE` 是 `"样长 = %.3f 字段= 值 …"` 形式的键值文本。这是原系统的存储缺陷，Web 版应改为类型化数值列【推断】。
7. 【观察】约束模型是结构化规则项：`{作用域(0=定位表/1=区间表), 表名, 字段名, 值类型, 比较类型, 值, 连接符(0=AND/1=OR)}`；编译时支持 `*` 通配（转 `%`）与 `LIKE / NOT LIKE`，区间表 SQL 在测斜 SQL 基础上追加 `AND ( B.[字段] op 值 … )`。
8. 【观察】"模板"共五类：**映射模板**（`.3db/.sdb` XML）、**算法参数模板**（`var_template/*.ini`，OK/SK/UK/IK 等 6 种估值模型）、**符号/版式模板**（`block_ref/*.3ds`、`holegraphic/*.3ds`、`Slib/*.lib`、`pat`、`color`）、**报表模板**（`excel/*.xls`）、**界面配置**（`cui/3dmine_profile_*` + `common/config/*.ini`）。
9. 【观察】钻孔库逻辑模型固定为五类表：定位表（collar）、测斜表（survey）、区间表（interval，from/to + 任意属性列）、散点样表、体重湿度表；另有内检/外检样品表用于化验质量校核（原值/外检值/绝对误差/相对误差）。
10. 【观察】存储底座是 Access Jet + XML 映射 + 文件型几何对象（`.3ds` 线、`.3dm` 体、`.blk` 块体模型）；跨文件唯一硬键是**层号**，坐标对齐是隐式软约束，这是原系统最大的集成隐患。
11. 【推断】原系统多处采用"静默降级"策略：规则引用的表/字段不存在时自动关闭该条件而非报错（`checkInfo`）；Web 版应改为 fail-fast + 可诊断的规则校验。
12. 【推断】Web 重建的正确路线不是复刻其文件格式，而是**领域模型 + 规则 DSL + 计算服务 + PostGIS/对象存储 + 模板渲染**，同时保留与原软件的数据导入/导出兼容层。

---

## 1. 取证方法与证据边界

### 1.1 环境【观察】

| 项 | 值 |
|---|---|
| REA 服务端 | `rea-agents 6.5.0`，MCP 207 个工具 |
| 反汇编引擎 | Ghidra 12.1.4（JDK 25.0.4.1） |
| 主目标 | `MineDrillHole.dll`，PE x86_64，image base `0x180000000`，9176 个函数，3625 个字符串 |
| PDB | `MineDrillHole.pdb` GUID `6c880c0c-2202-432b-91fb-6ff38e824e26`（符号不可用，函数名来自导出/异常表与 RTTI） |
| 会话状态 | 静态分析，未执行目标；反编译结果为 Ghidra 伪代码，不等价于原始源码 |

### 1.2 主取证函数清单【观察】

| 地址 | 符号/函数 | 作用 |
|---|---|---|
| `0x1800B21F0` | `AcGeDrillHole::CaculateTrace` | 轨迹解算总入口，按轨迹类型分流 |
| `0x1800B1CD0` | `CalculateLinaryTrace` | 直线段法 |
| `0x1800B15B0` | `CalculateCurveTrace` | 圆弧插值法主循环 |
| `0x1800B14F0` | `GetCurveStep1` | 起始直线段 |
| `0x1800B1090` | `GetCurveStep2` | 单段圆弧插值核心 |
| `0x1800B0D40` | `GetNestPoint` | 递归细分加点（≤3°） |
| `0x1800B0970` | `FixSmallLength` | 弦长/折线长度校正 |
| `0x180055FF0` | `CDrillHoleDatabase::compositeByGrade` | 样品组合入口（对话框 + 参数回写） |
| `0x18009B3E0` | `AcGeInfoComposite::parseFromText` | 组合规则反序列化（逗号分隔） |
| `0x18009D450` | `AcGeInfoComposite::getSubRagulation` | 6 组阈值子句生成（a–f） |
| `0x18009DE70` | `AcGeInfoComposite::GetCompositeString` | 生成表达式（别名替换 + And/Or 转换） |
| `0x18009CEA0` | `AcGeInfoComposite::checkInfo` | 规则校验与默认值修正 |
| `0x180083CB0` | 组合执行入口 | 逐孔读区间、逐行求值、选样标志 |
| `0x180082930` | 组合核心 | 分段、阈值判定、加权汇总、输出调度 |
| `0x180080E20` | 组合加权计算 | 长度加权平均（两种模式 + 上限截断） |
| `0x180081E30` | 组合写回 | 生成 INSERT 并批量执行 |
| `0x1800A16E0` | `AcGeDrillHoleConstraint::getSQLForReadCollar` | 定位表约束 SQL |
| `0x1800A1C60` | `getSQLForReadIntervalTable` | 区间表约束 SQL（叠加测斜 SQL） |
| `0x1800A1150` | `getSQLForReadSurvey` | 测斜表约束 SQL |
| `0x1800A0A10` | `getSQLForReadDecreteTable` | 散点样表约束 SQL |

### 1.3 已知限制

- 【未知】`GetDNormVectFromAzimuthDip`（方位角/倾角→单位向量）的函数体不在本次取证范围内，方位角起算方向、倾角符号约定未直接确认；本文按矿业惯例（方位角自北顺时针、倾角自水平向下为正）描述【推断】。
- 【未知】`HC_DCompute_Vector_Angle` 在近共线情况下的数值行为；主流程已用 `θ < 0.01°` 与 `θ > 179.99°` 双阈值兜底。
- 【未知】组合输入中 `param_6`（列偏移）的最终来源与组合表字段定义；写回列顺序以 INSERT 语句为准，`MARKVALUE` 内部键值对的字段名来自用户配置的数值列名。
- 【推断】部分常量偏移（如 `db+0x1E8/+0x1F0` 与组合对象 `+0x20/+0x28` 的对应）由对象基址 `db+0x1C8` 推导，未做运行期验证。
- 【观察】反编译显示第 5、6 组条件校验失败时写入 `this+0x98`（而非各自 `+0xB8/+0xD8`），可能为反编译别名或原实现缺陷【推断】。

---

## 2. 实现机制总览

### 2.1 四层架构【观察】

```
外壳 exe
  └─ 36 个 Module_N_*.dll（33 个注册为命令提供者）— 业务功能模块
       └─ 宿主服务层：MineDB / MineBcg / MineLayout / MineDlg / MineUI / MineRes / MineHoops
            └─ 算法内核层：MineGe / MineBlock / MineSQL / MineDrillHole / Module_DEM_PROC
                 └─ 图形底座与模板资源：ODA Teigha 4.01 / HOOPS 18.13 / GDAL 2.0 / CUI / common 资源
```

模块契约：`Module_N_*.dll` ⇔ 命令命名空间 `AppServerM<N>` ⇔ CUI 菜单 XML。模块通过导出的平铺 C 函数注册命令，不是 COM/接口插件。

### 2.2 数据访问机制：映射模板 + SQL 编译【观察】

- **映射模板**：`common/database/*.3db`（钻孔库）与 `*.sdb`（测量库）为 XML，声明物理数据库来源（`LOCAL_MDB` 或服务器）、表名、字段名。
- **约束编译**：`AcGeDrillHoleConstraint` 把界面上的约束项编译为 SQL `WHERE` 片段；再与 `SELECT` 模板拼接，交给 `AcSqlEngine` 执行。
- **方言**：`[表].[字段]` 方括号标识符、`%` 通配符、`LIKE/NOT LIKE`，符合 Access Jet SQL；`database_information` 也允许 `server_name/user_id/password`，说明可切换 SQL Server【推断】。
- **精度**：`CDrillHoleDatabase::getDecimalCount` 决定数值格式化精度；写回时起止深度固定 `%0.3f`【观察】。

### 2.3 计算与显示分离【观察】

- 计算层：`AcGeDrillHole`/`AcGeDrillHoleDatabase`/`AcGeInfoComposite`/`AcGeDrillHoleConstraint`。
- 显示层：`CDrillholeDispManage`（HOOPS 显示、按切平面裁剪 `filterHoleBufByCutPlane`、构建显示缓冲 `readDatabaseDrawTraceAndBuildHoleBufList`）。
- 批次任务有 `Start_Progress` / `End_progress`，写回失败累计后统一提示（`"%d条组合记录失败"`）。

### 2.4 端到端数据流【观察 + 推断】

```
.3db 映射模板 ──┐
                ├─→ AcSqlEngine ─→ collar/survey/interval 行集
用户约束/组合规则 ┘                     │
                                       ├─→ AcGeDrillHole::CaculateTrace ─→ 轨迹折线（vector<DPoint>）
                                       ├─→ AcGeInfoComposite 组合 ─→ 组合样记录 / 点 / 3D 多段线
                                       └─→ MineGe 克里格估值 ─→ MineBlock 块体属性
```

---

## 3. 算法内核

### 3.1 钻孔轨迹解算（Desurvey）

#### 3.1.1 数据模型【观察】

`AcGeDrillHole` 关键字段：

| 偏移 | 含义 |
|---|---|
| `this+0x18/+0x20/+0x28` | 孔口 X/Y/Z（collar） |
| `this+0x30` | 最大孔深 |
| `this+0x38` | 轨迹类型（`0`=直线段法，非 0=曲线法） |
| `this+0x40` | `AcGeSurvey*`：`+0x00` 深度数组、`+0x20` 方位角数组、`+0x40` 倾角数组 |
| `this+0xA0` | 输出 `vector<DPoint>`（轨迹折线） |

#### 3.1.2 分支决策【观察】

`CaculateTrace` 依次判断：

1. `maxDepth ≤ 0.0001` → 输出两点退化线：`(collar, collar.z − 0.0001)`。
2. 测点数 `== 0` → 自孔口垂直向下到孔底（两步折线）。
3. 测点数 `== 1` → 用该测点的 `GetDNormVectFromAzimuthDip(azimuth, dip)` 方向，从孔口外推至孔底。
4. `轨迹类型 == 0` → `CalculateLinaryTrace`（直线段法）。
5. 否则 → `CalculateCurveTrace`（圆弧插值法）。

#### 3.1.3 直线段法【观察】

`CalculateLinaryTrace`（`0x1800B1CD0`）：

- 强制 `survey.depth[0] = 0`。
- 每个区间 `[depth[i−1], depth[i]]` 使用**段起点测斜**的方向向量：`P_i = P_{i−1} + (depth[i] − depth[i−1]) · dir_i`。
- 孔底超过最后一个测点时，沿最后方向直线延伸到 `maxDepth`。
- 首点为孔口坐标。

这是"切线法/平衡切线法"的简化：一个区间内方向不变，折线在测点处转折。

#### 3.1.4 圆弧插值法（核心数学）【观察】

`CalculateCurveTrace`（`0x1800B15B0`）逐段处理相邻测点，单段调用 `GetCurveStep2`（`0x1800B1090`）。设：

- `P0`：段起点；`d0`、`d1`：起、止测点单位方向向量；`L = depth[i+1] − depth[i]`：段长（沿孔轴弧长）。

算法：

1. `θ = HC_DCompute_Vector_Angle(d0, d1)`（度）。
2. 若 `θ < 0.01°` 或 `θ > 179.99°`：退化为直线，`P = P0 + L·normalize(d0)`。
3. 否则：
   - `θr = θ · π / 180`
   - **圆弧半径** `ρ = L / θr`（弧长 = 半径 × 圆心角）
   - `c = d0 × d1`
   - `n1 = normalize(d0 × c)`（起点径向，垂直于 `d0`）
   - `n2 = normalize(d1 × c)`（终点径向，垂直于 `d1`）
   - **圆心** `C = P0 − ρ·n1`
   - 以 `GetNestPoint(d0, d1, C, ρ, out, 3.0)` 递归加点：若 `angle(d0,d1) > 3°`，取 `dm = normalize(d0 + d1)`，先递归 `(d0→dm)`，追加点 `C + ρ·dm`，再递归 `(dm→d1)`；否则不插点。
   - 追加终点 `P_end = C + ρ·n2`。
   - `FixSmallLength(out, startIdx−1, L)`：累加该段折线各点欧氏距离 `Σ`，令 `delta = L − Σ`，把末点沿最后一段方向平移 `delta`，使折线总长精确等于 `L`。

首段若首个测点深度 `≥0.0001`，用 `GetCurveStep1`（`P = P0 + L·dir`）沿首方向补直线；孔底超出最后测点同样沿末方向直线延伸。

**数学要点**：

- 起止切线决定唯一圆弧（同一平面内），半径由弧长与圆心角决定；叉积 `c` 定义圆弧平面法向，`n1/n2` 是旋转 90° 后的径向。
- 折线以 ≤3° 的角度步长逼近圆弧；角度越小越平滑，点数约 `⌈θ/3°⌉`。
- `FixSmallLength` 不改变中间点，只把弦长误差推给末点，保证累计孔深与测斜数据严格一致。

**退化与边界**（【观察】+【推断】）：

| 情况 | 行为 |
|---|---|
| 两方向近平行（θ<0.01°） | 直线，归一化 `d0` |
| 两方向近反向（θ>179.99°） | 直线，归一化 `d0`（避免圆心在无穷远/数值失稳） |
| 段长 L≤0 | 只输出点，不推进 |
| 首测点深度 >0 | 先沿首方向补直线到首测点 |
| 孔底超出最后测点 | 沿末方向直线延伸 |
| 测点深度乱序 | 未取证到显式排序逻辑【未知】；Web 实现应强制排序并去重 |

#### 3.1.5 Web 实现配方（建议）

输入：`collar(x,y,z)`、`max_depth`、`trace_type`、按深度升序的 `surveys[{depth, azimuth, dip}]`。
输出：`polyline[{x,y,z,depth}]`（`depth` 为累计弧长）。

伪代码：

```python
def desurvey(collar, max_depth, trace_type, surveys):
    if max_depth <= 1e-4:
        return [collar, collar - (0, 0, 1e-4)]
    surveys = sorted(surveys, key=lambda s: s.depth)
    if not surveys:
        return [collar, collar - (0, 0, max_depth)]
    if len(surveys) == 1:
        d = dir_from_azimuth_dip(surveys[0])
        return [collar, collar + d * max_depth]
    if trace_type == 0:
        return linear_trace(collar, max_depth, surveys)
    return curve_trace(collar, max_depth, surveys)
```

`curve_trace` 关键实现：单位向量化、角度阈值、`rho = L / radians(theta)`、`n1/n2` 归一化、递归细分、`fix_length`。

**验收用例**（建议作为算法单元测试基线）：

1. 垂直孔：全部倾角 −90°，输出为竖直线，累计深度=孔深。
2. 单斜直孔：相邻测点方向相同，圆弧法退化为直线。
3. 90° 狗腿：θ=90°，验证圆弧半径 `L/(π/2)`、圆心位置、终点切向。
4. 反向折返（θ>179.99°）：不应产生 NaN/Inf。
5. 首测点深度非 0、孔底超最后测点：验证补直线逻辑。
6. 细分点数与角度步长：θ=30° 时应插入约 10 段。
7. 折线总长与 `Σ(depth[i+1]−depth[i]) + 延伸段` 的误差 ≤ 1e-6。

### 3.2 样品组合（Composite）

#### 3.2.1 规则模型【观察】

`AcGeInfoComposite` 序列化格式（`parseFromText`）为逗号分隔：

- 头部：区间表名、用户筛选表达式、若干开关与阈值；
- **6 组重复结构**：`{启用开关, 字段名, 比较符码, 阈值, 附加 int}`，分别落在 `+0x38/+0x40/+0x48/+0x50/+0x58` … `+0xD8/+0xE0/+0xE8/+0xF0`；
- 组内阈值双精度，字段名经 `ExistIntervalField(区间表, 字段)` 校验。

`getSubRagulation`（`0x18009D450`）为每组生成 `"(字段 运算符 阈值)"`，存入 `map`，键依次为 `"a"`…`"f"`；阈值格式 `"%.*g"`（12 位有效数字）。比较符码经 `FUN_180084BA0` 转操作符字符串（映射表【未知】）。

`GetCompositeString`（`0x18009DE70`）：

- 校验区间表存在；
- 取 6 组子句，若用户表达式非空则与子句以 `" or "` 连接；
- 内部表示：`"or" → "|"`、`"and" → "&"`；
- 逐字符扫描，遇 `a`–`f` 单字母用真实字段条件替换；
- 输出展示版：`"&" → "And"`、`"|" → "Or"`；最后用区间表字段列表调用 `AcGeMathFormulaParse::CompileText` 验证语法。

即：**筛选表达式 = (c1 OR c2 OR … OR c6) OR 用户自定义表达式**，用户表达式中可用 `a`–`f` 引用各子句【推断：连接方式由实现拼接顺序决定，OR 为主】。

#### 3.2.2 校验与默认值【观察】

`checkInfo`（`0x18009CEA0`）：

- `+0x00 == 1` 时校验区间表存在，否则关闭该标志；
- 六组开关为 1 时逐组校验字段存在于区间表，不存在则**静默关闭该组**；
- `+0x10 ≤ 0 → 1.0`；`+0x20 ≤ 0 → 0.001`；`+0x28` 为负 → 0。

【推断】按对象基址 `db+0x1C8` 推算，执行期读取的 `db+0x1E8/+0x1F0` 对应组合对象 `+0x20/+0x28`，即"最小组合长度"与"间隙容差"；`+0x10`（默认 1.0）的具体用途未在已取证路径中出现【未知】。实际默认值应以界面配置为准。

【观察】第 5、6 组校验失败写回 `this+0x98`，而非各自开关 `+0xB8/+0xD8`；可能是反编译别名或原实现缺陷【推断】。

#### 3.2.3 执行管线【观察】

```
compositeByGrade（对话框参数回写）
  → attachGeDatabase
  → GetCompositeString（生成筛选表达式）
  → GetFiledByIntervelTable（区间表字段列表）
  → AcGeMathFormulaParse::CompileText（编译表达式）
  → AcGeDrillHoleDatabase::ReadInterval（逐孔读取区间行）
  → 外层：遍历孔；内层：遍历行
       每行 evaluate(expression) → result > 0.5 ? 1 : 0，写入选样标志数组
  → 每孔：segmentAndAggregate(...)
  → 输出：写回组合表 / 建点 / 建 3D 多段线 / 数值汇总
```

#### 3.2.4 分段与加权平均【观察】

**第一遍：分段**

- 按行序把选中行加入当前段；
- 若 `(from[i] − prevTo) − 容差 < −0.0001`（即间隙超过容差）→ 新建段，否则并入当前段；
- `prevTo = to[i]`；记录每段行数。

**第二遍：逐段判定**

- 段厚 `T = Σ(to_i − from_i)`；
- 若启用权重（`db+0x2C8 != 0`）：解析每行文本中权重字段（索引 `db+0x2CC`）并累加 `W = Σ w_i`；
- 接受条件：`T ≥ Lmin` **或**（启用权重 且 `W ≥ Wmin`）；后一支在逻辑上只对 `T < Lmin` 有意义【推断】。

**第三遍：组合值计算**（`0x180080E20`）

对段内每一行 `i` 与每个数值列 `j`：

- `t_i = to_i − from_i`（>0 才参与）；
- `v_ij` = 行文本第 `j + 1 + skip` 列（跳过前导列）；
- 上限截断：若 `v_ij > limit_j`（NaN 安全比较）→ `v_ij = limit_j`；`limit_j` 来自传入的数值容器 `FUN_180043690`（特高品位处理）【推断：limit 的业务含义】；
- 模式 A（`db+0x1CC == 1`）：仅 `v_ij > 0` 参与：
  `num_j += v_ij·t_i`，`den_j += t_i`；
- 模式 B（否则）：`v_ij = max(v_ij, 0)`；
  `num_j += v_ij·t_i`，`den_j += t_i`；
  若 `from_i > prevTo`（段内空隙）→ `den_j += (from_i − prevTo)`；
- 结果：`den_j == 0 ? 0 : num_j / den_j`（**长度加权平均**）。

**输出**（`0x180082930` + `0x180081E30`）：

- 记录文本：各列数值（4 位精度 `FUN_180085AB0`）逗号连接，再追加 `"孔号,%0.3f,%0.3f"`（起/止深度）；
- 写回表：`INSERT INTO [表]([工程号],[从],[至],[MARKVALUE],[COMPOTABLE],[PROCTYPE],[DYNCOLOR],[SAMPLEFIELD]) VALUES(...)`；
  - `MARKVALUE` = `"样长 = %.3f "` + 每个数值列 `"字段= 值 "`；
  - `COMPOTABLE` = 来源区间表名（`db+0x1F8`）；
  - `PROCTYPE`/`DYNCOLOR` 为整型显示/处理标志；
  - `SAMPLEFIELD` 仅在开关打开时写入（取记录文本最后一个逗号后的子串）；
- 每孔结束批量执行，失败计数汇总提示 `"%d条组合记录失败"`；
- 图形输出：`db+0x2D4==1` 在段中心建 `AcDbPoint`；`==2` 沿段轨迹建 `AcDb3DPolyline`，图层名资源为 `"品位组合样"`；另有一条数值汇总输出路径（`FUN_180081A20`，相对深度数组 + 轨迹 + 数值汇总）。

【观察】资源字符串：`"品位组合样"`、`"样长 = %.3f "`、`"%s= %s "`、`"SELECT DISTINCT [%s] from [%s] WHERE [%s"`、`"%d条组合记录失败"`。

#### 3.2.5 已知缺陷与风险【推断】

1. **文本列存储**：`MARKVALUE` 把数值编码为键值文本，无法建索引、无法类型约束、难以跨表查询。
2. **静默降级**：字段缺失自动关闭条件，用户可能误以为规则生效。
3. **隐式列顺序**：数值列依赖行文本的列序与偏移，字段增删会破坏组合结果。
4. **两种加权模式的语义未在界面显式表达**，易造成口径不一致。
5. **段内空隙在模式 B 计入分母**，相当于"无样段按零品位"，需在报告中显式声明。
6. 组合记录起止深度固定 3 位小数，深孔/高精度场景可能损失精度。

#### 3.2.6 Web 重建设计（建议）

**规则 DSL（JSON）示例**：

```json
{
  "rule_id": "COMP-001",
  "version": 3,
  "source_table": "assay_interval",
  "filter": {
    "clauses": [
      {"id": "a", "enabled": true, "field": "grade_TFe", "op": ">=", "value": 15},
      {"id": "b", "enabled": true, "field": "lithology", "op": "in", "value": ["MAG", "HEM"]}
    ],
    "user_expression": "a and (b or c)"
  },
  "segmentation": {"gap_tolerance": 0.001},
  "acceptance": {"min_length": 2.0, "weight": {"enabled": false}},
  "aggregation": {"method": "length_weighted", "negative_policy": "clamp_zero", "gap_policy": "include_as_zero", "top_cut": {"grade_TFe": 60}},
  "output": {"table": "composite_sample", "geometry": "polyline"}
}
```

实现建议：

- 表达式编译为 AST，`a`–`f` 作为命名子表达式；禁止字符串拼接 SQL，全部参数化。
- 分段与聚合在服务端流式处理（按孔、按深度排序），结果写类型化列：
  `hole_id, from_depth, to_depth, length, grade_TFe, grade_mFe, weight_sum, rule_version, computed_at`。
- 保留"正品位模式 / 负值归零模式 / 空隙计入分母"三种口径为显式枚举，并在报表中标注。
- 规则版本化 + 结果快照，支持回溯"某次组合用的哪版规则"。

### 3.3 地质统计估值（MineGe，要点复述）

以下结论来自前期取证（详见 `3DMine功能模块算法与模板分析深度报告.md` §3.4 与本报告 §5.3 参数模板）：

- 【观察】支持普通克里格（OK）、简单克里格（SK）、泛克里格（UK）、指示克里格（IK），以及距离反比、最近点等估计器。
- 【观察】搜索采用**各向异性椭球**：由 `bearing/dip/plunge` 与 `ratio1/ratio2` 定义主/次/第三轴；按八分象限统计样本数（`m_searchUseOctand`、`m_searchMinOctandCount` 等），可附加"每孔最多样本数"约束（`m_searchHoleConstCount`、`m_searchUseHoleConst`）。
- 【观察】变差函数支持球状/指数/高斯/线性等模型，参数为 `range/sill/nugget/type`（模板 `varRangeArray/varSillArray/varTypeArray`）。
- 【观察】块体估值输出到 `.blk` 块模型的属性字段；`m_okFieldID` 选择属性列，`m_blockFillDirection` 控制填充方向。
- 【未知】具体求解器实现（高斯消元/共轭梯度）与协方差矩阵分解细节已在前期报告中记录为推断，未在本轮重新验证。

### 3.4 块体模型（MineBlock，要点复述）

- 【观察】`.blk` 采用分页属性表 + 块索引编码 `(((((i<<19)|j)<<19|k)<<5)|sub)`；支持八叉树子块细分。
- 【观察】`CBlockIndexTable` 提供 `readBinFile/writeBinFile/setByDataTable`，索引与属性数据分离；块估计通过 `AcBlockBaseEstimate` 多态接口。
- 【推断】Web 版可用"八叉树/稀疏列存 + PostGIS 点云/体素"替代，块索引编码仅用于兼容导入。

---

## 4. 业务规则体系

### 4.1 规则分类清单【观察 + 推断】

| 规则域 | 触发点 | 条件 | 结果 | 证据 |
|---|---|---|---|---|
| 表/字段映射 | 打开钻孔库 | `.3db/.sdb` XML 声明 | 决定 SQL 读写列名 | `common/database/*.3db`、`*.sdb` |
| 轨迹类型 | 解算轨迹 | `轨迹类型==0` | 直线段法；否则圆弧法 | `CaculateTrace` |
| 测点缺失 | 解算轨迹 | 0 个/1 个测点 | 垂直孔/单方向外推 | `CaculateTrace` |
| 约束编译 | 读取数据 | 约束项作用域/字段/比较/值/连接符 | 生成 `WHERE` 片段 | `getSQLForRead*` |
| 通配匹配 | 约束编译 | 值含 `*` 且为字符串类型 | `LIKE`；比较类型 5 → `NOT LIKE`；`*→%` | `getSQLForReadCollar` |
| 组合筛选 | 组合执行 | 6 组阈值子句 OR + 用户表达式 | 行级布尔选样 | `getSubRagulation` / `GetCompositeString` |
| 组合连续性 | 分段 | 相邻行间隙 > 容差 | 断段 | `FUN_180082930` |
| 组合接受 | 段判定 | 段厚 ≥ 最小长度 或 权重和 ≥ 阈值 | 生成组合样 | 同上 |
| 组合加权 | 值计算 | 模式 A/B、逐字段上限 | 长度加权平均 | `FUN_180080E20` |
| 组合输出 | 写回 | 输出模式（表/点/线/数值） | 记录或图元 | `FUN_180082930`/`FUN_180081E30` |
| 规则校验 | 组合前 | 区间表/字段是否存在 | 不存在则关闭条件 | `checkInfo` |
| 化验质量 | 内检/外检 | 原值/外检值/绝对误差/相对误差 | 质量报告 | `*.3db` 映射 |

### 4.2 约束模型与 SQL 编译【观察】

约束项结构（`AcGeDrillHoleConstraint` 内部，按反编译偏移）：

| 偏移 | 含义 |
|---|---|
| `+0x08` | 作用域：`0`=定位表，`1`=区间表（其他值对应测斜/散点样等【推断】） |
| `+0x10` | 表名（CString） |
| `+0x18` | 字段名（CString） |
| `+0x20` | 值类型码（`3/4` 为字符串类） |
| `+0x24` | 比较类型（`0` 普通、`5` 表示否定） |
| `+0x28` | 值文本（CString） |
| `+0x30` | 连接符：`0`=AND，`1`=OR |

**定位表 SQL**（`getSQLForReadCollar`）：

```
WHERE ( [字段] 运算符 值 )  AND|OR  ( ... )
```

- 无约束 → 返回单个空格；
- 运算符由 `GetConstraintOp(opCode)` 给出（操作符码映射表【未知】）；
- 若值含 `*` 且值类型为字符串、比较类型为普通 → `LIKE`；比较类型 5 → `NOT LIKE`；
- 值中 `*` 全部替换为 `%`。

**区间表 SQL**（`getSQLForReadIntervalTable`）：

```
<测斜约束 SQL>  AND (  B.[字段] 运算符 值 ) ...
```

- 以 `getSQLForReadSurvey` 的结果为基底，说明区间查询与测斜表联查，别名 `B` 指区间表；
- 仅纳入作用域 `1` 且表名比较通过的条件项（表名比较函数的精确语义【未知】）；
- 其余逻辑与定位表一致。

**其他模板**（字符串直接证据）：

```
SELECT DISTINCT [%s] from [%s] WHERE [%s
```

用于读取某字段的去重值（如筛选下拉框）。

### 4.3 规则执行顺序【推断】

1. 加载映射模板 → 解析物理连接信息；
2. 收集约束项 → 按作用域分组 → 编译 SQL；
3. 执行查询 → 读取 collar/survey/interval；
4. 轨迹解算（与约束无关，纯几何）；
5. 组合规则校验（字段存在性）→ 编译表达式 → 求值 → 分段 → 加权；
6. 输出/写回/建图元；
7. 失败计数与提示。

### 4.4 校验策略：原系统 vs Web 建议

| 维度 | 原系统 | Web 建议 |
|---|---|---|
| 缺表/缺字段 | 静默关闭条件（`checkInfo`） | **fail-fast**：打开规则即校验，返回结构化错误 |
| 表达式语法 | 编译期验证（`CompileText`） | 编译为 AST，保存时验证 + 试运行 |
| 约束通配 | `*→%`，LIKE | 参数化 `LIKE`，转义 `%/_` |
| 规则变更 | 参数散落在对象/ini | 规则表 + 版本号 + 审计 |
| 结果追溯 | 无（覆盖写） | 计算快照：规则版本、输入哈希、时间 |

### 4.5 规则版本化（建议）

- 每条组合规则/估值方案有 `rule_id + version`；
- 结果记录 `rule_version`、`input_hash`、`engine_version`；
- 支持"规则草案/发布"两态；发布后不可原地修改，只能新建版本。

---

## 5. 模板体系

### 5.1 模板目录全景【观察】

| 目录 | 内容 | 作用 |
|---|---|---|
| `common/database/` | `drillhole_chn.3db`、`drillhole_eng.3db`、`surveydb_chn.sdb`、`local_drillhole_config.mdb`、`PictureManage.mdb` | 映射模板 + 本地配置库 |
| `common/var_template/` | `block_ordinary_kriging.ini`、`block_simple_kriging.ini`、`block_universe_kriging.ini`、`block_indicator_kriging.ini`、`block_inverse_dist_info.ini`、`block_nearest_dist_info.ini`、`default.ini` | 六类估值模型的参数模板 |
| `common/config/` | `drillhole_oreblock.ini`、`drillhole_zone.ini`、`appsetting.txt`、`cptype.txt`、`dimstyle.txt`、`slice.plane`、`user_paper_def.ini` 等 | 业务参数/界面/打印配置 |
| `common/holegraphic/`、`common/block_ref/` | `type*.3ds`、`collar/*.3ds`、`zonelabel/*.3ds`、`altitude_plate/*.3ds`、`paper_label/*.3ds` | 钻孔符号与标注版式模板 |
| `common/Slib/` | `Fillgrph.lib`、`Pcolor.lib`、`Subgraph.lib`、`alias_name_*.txt` | 填充/颜色/子图符号库 |
| `common/cui/` | `3dmine_profile_chinese/english`、`user_profile`、`multi_language.csv` | 界面配置（菜单/工具栏/命令映射） |
| `common/excel/` | `report.xls`、`model.xls`、`cut_report.xls`、`TradResourceReport.xls`、`BlockReport.mdb` | 报表模板 |
| `common/vent/` | `branch_name.txt`、`branch_wall.txt`、`config.txt`、`fan_database.csv`、`fan.3dm`、`fixQ.3dm`、`surface.3dm` | 通风网络模板与解算参数 |
| `common/color/`、`common/pat/`、`common/linetype/`、`common/fonts/` | 调色板、填充图案、线型、字体 | 图形样式资源 |
| `common/dwgTemplate/` | `acadiso.dwg` | 图纸模板 |

### 5.2 映射模板（`.3db` / `.sdb`）【观察】

`drillhole_chn.3db` 完整结构：

```xml
<3dmine_database_config>
  <database_information_1.0>
    <database_source value="LOCAL_MDB" />
    <server_name value="" />
    <database_name value="" />
    <user_id value="" />
    <password value="" />
  </database_information_1.0>
  <table_field_information>
    <collar_table value="定位表" />
    <hole_id value="工程号" />
    <coord_x value="开孔坐标E" />
    <coord_y value="开孔坐标N" />
    <coord_z value="开孔坐标R" />
    <hole_path value="轨迹类型" />
    <max_depth value="最大孔深" />
    <survey_table value="测斜表" />
    <depth_at value="深度" />
    <azimuth_at value="方位角" />
    <dip_at value="倾角" />
    <depth_from value="从" />
    <depth_to value="至" />
    <descrete_sample_id value="散点样号" />
    <weiHum_table value="体重湿度表" />
    <weiHum_oreSolid_id value="矿体编号" />
    <weiHum_sample_id value="样品编号" />
    <weiHum_sample_place value="采样地点" />
    <weiHum_ore_type value="矿石类型" />
    <weiHum_ore_grade value="品级" />
    <weiHum_weight_other value="小体重" />
    <weiHum_humidity_param value="湿度" />
    <sample_table value="内检样品表" />
    <sample_outtable value="外检样品表" />
    <sample_analyse_id value="分析编号" />
    <sample_sample_id value="样品编号" />
    <sample_x1_result value="原分析结果" />
    <sample_x1_out_Result value="外检分析结果" />
    <sample_x1_absolute value="绝对误差" />
    <sample_x1_relative value="相对误差" />
    <sample_remarks value="备注" />
  </table_field_information>
</3dmine_database_config>
```

【观察】`surveydb_chn.sdb` 结构相同，映射：测站表（名称/水平/X/Y/Z/顶板高/底板高）、导线表（巷道名称/前点/后点/图形ID）、支距法表（巷道名称/前点/后点/步距/左宽/右宽/高度）。

【推断】区间表本身的表名不在该 XML 中，而由"矿带/矿体配置"（如 `drillhole_zone.ini` 的 `m_gradeTable`）或界面选择决定；Web 版应把"区间表"建模为一等实体（矿体/表绑定）。

**Web 映射模板设计**：JSON Schema + 版本号 + 字段类型/单位/必填标记；启动时校验；支持"字段映射向导"与"试读前 100 行"。

### 5.3 算法参数模板（`var_template/*.ini`）【观察】

`block_ordinary_kriging.ini` 实测键值（节选，默认值保留原样）：

```
FILE_TAG = 3dmine_ordinary_kriging_1.0
m_attriName1..8                    估值属性名（最多 8 个）
m_bOutputBlockAndSamples           输出块与样本
m_bOverwriteAllData                覆盖已有值
m_bSamplesUseBlockConstraint       样本受块约束
m_bSmplesOnlyInsideSolid           仅实体内部样本
m_bVaryingAnisotropy               各向异性随空间变化
m_blockFillDirection               块填充方向
m_nuggetValue = 10.00000           块金值
m_okBlockName = TFe                目标块属性
m_okFieldID = 0                    目标字段索引
m_referenceTriFile = ...           参考三角网文件
m_reportName = ...                 报告名
m_sampeFileName = ...              样本文件（.3ds）
m_sampleConstraintSolidFile        样本约束实体
m_seachBearing = 20.00000          搜索椭球方位角
m_seachDip1/2 = 30/40              搜索椭球倾角（两轴）
m_seachRadius = 500.00000          搜索半径
m_seachRate1/2 = 2/3               各轴比率
m_searchHoleConstCount = 5         每孔约束样本数
m_searchHoleFiledId = -1           孔约束字段
m_searchMaxOctandSampleCount = 5   每象限最大样本数
m_searchMaxSample = 15             全局最大样本数
m_searchMinOctandCount = 3         最少有效象限数
m_searchMinOctandSampleCount = 2   每象限最少样本数
m_searchMinSample = 5              全局最少样本数
m_searchSubX/Y/Z = 3               搜索子块划分
m_searchUseHoleConst = 0           启用孔约束
m_searchUseOctand = 0              启用八分象限
m_structBearing = 20               构造方位
m_structDip = 40                   构造倾角
m_structPlunge = 30                构造侧伏角
m_structRatio1/2 = 2/3             构造轴比
varRangeArray = 150.00000          变程
varSillArray = 20.00000            基台值
varTypeArray = 0                   变差函数类型
```

其余模型模板（`simple/universe/indicator_kriging`、`inverse_dist`、`nearest_dist`）结构同源，参数子集不同【观察：文件存在且命名对应模型；逐键差异未逐一枚举】。

**Web 版建议**：以 JSON Schema 定义每个估值方案的参数，含单位、范围、默认值、互斥条件；模板存库并版本化；前端表单由 Schema 驱动生成。

### 5.4 矿块/矿带配置模板【观察】

`drillhole_oreblock.ini`：

```
3dmine_system_config_1.0
m_X_size=5, m_Y_size=5, m_Z_size=5,
m_bComineOre=1, m_dtm_path=, m_oreBlock_type=0,
m_resourceFrom=0, m_solid_path=
```

→ 矿块尺寸 5×5×5，是否合并矿石，块类型，资源来源，DTM/实体路径。

`drillhole_zone.ini`：

```
m_decCount=2, m_defautGadeValue=0.00000, m_gradeArray=TFe,
m_gradeMthod=2, m_gradeTable=..., m_oreSgValue=1.00000,
m_oreZoneTextHeight=1.00000, m_resourceColor=,
m_resourceFrom=, m_resourceIDArray=, m_resourceTo=,
m_selectHoleEpsDist=0.01000
```

→ 小数位、默认品位、品位字段数组、品位计算方法、矿带表、矿石体重、文字高度、选择孔容差等。

【推断】这些 ini 即"业务参数模板"的原始形态：无版本、无 Schema、键名为 MFC 成员名，适合一次性迁移为强类型配置。

### 5.5 符号/版式/报表/界面模板

- **钻孔符号与标注**：`holegraphic/type1..5.3ds`、`block_ref/collar/{标准,默认}.3ds`、`zonelabel/{金属矿01..09, 煤矿样式01..03}.3ds`、`altitude_plate/style_1..7.3ds`、`paper_label/*.3ds`【观察】。
- **符号库**：`Slib/Fillgrph.lib`（填充）、`Pcolor.lib`（点颜色）、`Subgraph.lib`（子图），配套 `alias_name_*.txt`、`user_*.txt` 别名表【观察】。
- **报表**：`excel/report.xls`、`cut_report.xls`、`model.xls`、`TradResourceReport.xls`、`BlockReport.mdb`【观察】；报表输出由 Excel 模板驱动【推断】。
- **界面**：`cui/3dmine_profile_chinese|english`（四套行业界面之一）、`user_profile`、`multi_language.csv`；命令行与菜单通过 CUI XML 绑定到模块命令【观察/既有报告】。
- **通风**：`vent/config.txt` 为 8 个纯数值（无键名），`fan_database.csv` 风机库，`branch_name.txt/branch_wall.txt` 分支命名与壁面参数【观察】；各数值含义【未知】。

### 5.6 Web 模板设计建议

1. **统一模板注册表**：`template(id, type, version, schema_json, payload_json, is_active)`。
2. **类型枚举**：`mapping`（表字段映射）、`algorithm`（估值/组合参数）、`symbol`、`layout`、`report`、`ui_profile`。
3. **校验**：JSON Schema + 业务校验（字段存在、单位、范围、互斥）。
4. **渲染分离**：模板只描述"是什么"，渲染器（3D/报表/表单）负责"怎么画"。
5. **合规**：不复制原软件 `.3ds/.lib/.xls` 资源；仅参考其分类与参数组织方式，重绘自有符号与版式。

---

## 6. 存储设计

### 6.1 三层结构【观察】

| 层 | 载体 | 说明 |
|---|---|---|
| 物理层 | Access Jet（`.mdb`） | 表与数据 |
| 逻辑层 | XML 映射（`.3db/.sdb`） | 表名/字段名/数据源声明 |
| 业务层 | 五类标准表 | 定位、测斜、区间、散点样、体重湿度；另内检/外检样品 |

系统表：`local_drillhole_config.mdb`（本地配置）、`PictureManage.mdb`（图片管理）【观察：文件存在；表结构未逐表展开】。

### 6.2 钻孔库五类表【观察】

| 表 | 关键列（映射模板中的中文名） |
|---|---|
| 定位表（collar） | 工程号、开孔坐标 E/N/R、轨迹类型、最大孔深 |
| 测斜表（survey） | 深度、方位角、倾角 |
| 区间表（interval） | 从、至 + 任意属性列（品位/岩性/体重等） |
| 散点样表 | 散点样号 |
| 体重湿度表 | 矿体编号、样品编号、采样地点、矿石类型、品级、小体重、湿度 |
| 内检/外检样品表 | 分析编号、样品编号、原分析结果、外检分析结果、绝对误差、相对误差、备注 |

### 6.3 组合表结构与缺陷【观察 + 推断】

写回列（实测 SQL 模板）：`[工程号],[从],[至],[MARKVALUE],[COMPOTABLE],[PROCTYPE],[DYNCOLOR],[SAMPLEFIELD]`。

- 数值结果被编码进 `MARKVALUE` 文本（`样长 = 12.340 TFe= 25.100 …`）；
- `COMPOTABLE` 指回来源区间表；
- `PROCTYPE`/`DYNCOLOR` 为显示/处理枚举；
- `SAMPLEFIELD` 可选，存"样品字段"末列。

**问题**：无法索引/约束/聚合；字段名存在于文本中；跨版本字段顺序脆弱；报表需二次解析。

**Web 目标结构**（建议）：

```sql
CREATE TABLE composite_sample (
  id            bigserial PRIMARY KEY,
  project_id    bigint NOT NULL REFERENCES project(id),
  hole_id       text NOT NULL,
  from_depth    numeric(10,3) NOT NULL,
  to_depth      numeric(10,3) NOT NULL,
  length        numeric(10,3) GENERATED ALWAYS AS (to_depth - from_depth) STORED,
  rule_id       text NOT NULL,
  rule_version  int  NOT NULL,
  values        jsonb NOT NULL,          -- 或按品位字段拆列
  weight_sum    numeric,
  geometry      geometry(LineStringZ, 0),
  computed_at   timestamptz NOT NULL DEFAULT now(),
  CHECK (to_depth > from_depth)
);
```

若品位字段固定，优先拆为类型化列（`grade_tfe numeric(8,3)` 等）并建 B-tree/GiST 索引；`jsonb` 仅用于动态属性。

### 6.4 文件型对象【观察 + 既有报告】

- `.3ds`：线/点/注记文本格式，两代语法共存；层号是跨文件硬键。
- `.3dm`：体对象（`solids` 行字段定义），2011 版含二进制变体。
- `.blk`：块体模型，分页属性表 + 块索引 + 八叉树子块。
- `.zinfo`、`.clr`、`.lib`、`.glog` 等辅助对象。
- 坐标对齐依赖约定，无全局 SRID/变换矩阵 → Web 版必须引入项目级 CRS 与显式变换。

### 6.5 迁移规则（建议）

1. 先做**只读导入器**：映射模板 → 领域模型；保留原文件校验和。
2. 钻孔/测斜/区间/样品 → 规范化表；区间表按矿体拆表或统一表 + `domain` 列。
3. 组合规则 → JSON DSL；历史组合结果重新计算生成，不迁移 `MARKVALUE`。
4. `.blk` → 块模型元数据 + 块值表（或 Parquet/稀疏列存），保留原索引编码用于反向导出。
5. `.3ds/.3dm` → PostGIS 几何 + 对象存储（原始文件留档）。
6. 双向兼容：提供"导出为原格式"服务，保证现场可回读。

---

## 7. Web 版重建蓝图

### 7.1 服务架构（建议）

```
[Web 前端 / 3D 查看器]
        │ REST/GraphQL
[API 网关 + 认证/权限]
        │
┌───────┼────────────┬──────────────┬──────────────┐
│ 项目/数据服务      │ 钻孔服务     │ 规则/组合引擎 │ 估值/块体服务 │
│ (导入/映射/CRS)    │ (轨迹/查询)  │ (DSL/AST)    │ (克里格/搜索) │
└───────┴────────────┴──────────────┴──────────────┘
        │              │              │
     PostgreSQL+PostGIS   对象存储(MinIO/S3)   任务队列(Temporal/Celery)
```

- 计算密集任务（轨迹、组合、克里格、块体）异步化，结果落库 + 版本号。
- 3D 展示：Cesium/Three.js（地形/钻孔/块体），矢量图元按需切片（对应原 HOOPS 裁剪逻辑的思想）。
- 模板渲染：服务端生成报表（替代 Excel 模板），前端表单由 JSON Schema 驱动。

### 7.2 API 草案

```
POST /projects/{id}/drillholes:import        导入钻孔库（映射模板）
GET  /projects/{id}/drillholes/{hid}/trace   轨迹解算（缓存）
POST /projects/{id}/composite-rules          创建/校验规则
POST /projects/{id}/composite-runs           执行组合（异步）
GET  /composite-runs/{runId}                 规则版本/进度/结果
POST /projects/{id}/estimations              提交估值任务
GET  /estimations/{id}/blocks                块体结果分页
GET  /templates/{type}/{id}                  模板读取（版本化）
```

### 7.3 算法移植优先级

| 优先级 | 算法 | 理由 |
|---|---|---|
| P0 | 轨迹解算（直线+圆弧） | 所有钻孔展示/组合/估值的基础 |
| P0 | 组合筛选/分段/加权 | 储量与品位统计的核心口径 |
| P1 | 约束→查询编译器 | 数据筛选与视图 |
| P1 | DTM/三角网基础 | 地表、剖面、储量边界 |
| P2 | 克里格 + 搜索椭球 | 块体估值 |
| P2 | 块体模型/八叉树 | 资源量计算 |
| P3 | 通风网络/配矿 LP | 独立模块，可后置 |

### 7.4 分阶段路线

- **P0 数据底座**：项目/CRS/钻孔四表 + 映射导入 + 2D/3D 钻孔查看 + 轨迹解算。
- **P1 规则与组合**：规则 DSL/校验/执行 + 组合结果类型化 + 报表。
- **P2 地质统计**：样本搜索/变差函数/克里格 + 块体模型 + 储量报表。
- **P3 专业模块**：通风、配矿优化、测量导线/支距、剖面/切图。
- **P4 兼容与迁移**：原格式导入导出、批量迁移工具、差异报告。

### 7.5 验收策略

1. **黄金样本**：用 `demo/金属矿山示例` 的钻孔数据，分别运行原软件与 Web 算法，逐孔对比轨迹点、累计深度（容差 1e-6）。
2. **组合口径**：构造覆盖"负值/零值/间隙/超限/单行段/跨段"的合成数据，对比两种加权模式的结果。
3. **规则回归**：班级规则（缺字段、非法表达式、通配值）必须返回明确错误而非静默跳过。
4. **性能基线**：1 万孔 × 50 测点轨迹解算、10 万区间组合的耗时与内存。

### 7.6 风险与未知

| 风险 | 说明 | 缓解 |
|---|---|---|
| 方位角/倾角约定 | 未验证原函数符号约定 | 用 demo 数据反推；提供配置项 |
| 圆弧法与真实钻孔偏差 | 原实现为几何近似，非测量平差 | 保留"直线/圆弧"可选项，输出偏差报告 |
| 组合字段顺序 | 依赖行文本列序 | DSL 显式绑定字段名，不依赖位置 |
| 规则静默降级 | 原系统会隐藏错误 | Web fail-fast + 诊断面板 |
| 块体索引兼容 | `(((((i<<19)|j)<<19|k)<<5)|sub)` 复杂 | 仅导入导出使用，内部用八叉树 |
| 模板资源版权 | `.3ds/.lib/.xls` 为专有资源 | 不复制，按分类重制 |
| 未知求解器细节 | 克里格矩阵求解未逐行验证 | 用标准公式实现 + 与 demo 结果对比 |

---

## 8. 附录

### A. 取证函数索引（本轮）

| 功能 | 地址 | 关键观察 |
|---|---|---|
| 轨迹总入口 | `0x1800B21F0` | 分支：退化/垂直/单点/直线/曲线 |
| 直线法 | `0x1800B1CD0` | 段起点方向推进 |
| 曲线法 | `0x1800B15B0` | 相邻测点圆弧 |
| 圆弧核心 | `0x1800B1090` | ρ=L/θ、n1/n2、圆心、细分、校正 |
| 细分 | `0x1800B0D40` | ≤3° 递归 |
| 长度校正 | `0x1800B0970` | 末点平移补差 |
| 组合入口 | `0x180055FF0` | 对话框参数、执行链 |
| 规则反序列化 | `0x18009B3E0` | 6 组阈值条件 |
| 规则生成 | `0x18009D450` | `"(field op value)"`，a–f |
| 表达式生成 | `0x18009DE70` | 别名替换、And/Or |
| 规则校验 | `0x18009CEA0` | 表/字段存在性、默认值 |
| 组合执行 | `0x180083CB0` | 逐孔逐行求值 |
| 分段汇总 | `0x180082930` | 容差分段、长度/权重判定 |
| 加权计算 | `0x180080E20` | 两模式、上限截断、间隙 |
| 写回 | `0x180081E30` | INSERT、MARKVALUE、失败计数 |
| 定位约束 SQL | `0x1800A16E0` | WHERE、LIKE、AND/OR |
| 区间约束 SQL | `0x1800A1C60` | 测斜 SQL + B.[字段] |
| 去重值查询 | 资源字符串 | `SELECT DISTINCT [%s] from [%s] WHERE [%s` |

### B. 既有报告索引（工作区）

| 文件 | 内容 |
|---|---|
| `3DMine功能模块算法与模板深度分析报告.md` | 全模块架构、算法、模板、35 条设计要点 |
| `3DMine数据存储层结构解析.md` | `.mdb/.3ds/.3dm/.blk` 等格式与依赖 |
| `Web版存储架构选型建议.md` | PG+PostGIS/MinIO/Parquet 选型与迁移路线 |
| `金属矿山示例_文件分析报告.md` | demo 19 个文件逐项解析 |
| `_rea_analysis/3DMine逆向分析与重建方案.html` | 总报告与结构化清单 |

### C. 证据边界声明

本报告的全部函数级结论均来自 `MineDrillHole.dll`（SHA-256 见首部）的静态反编译；未运行目标程序，未验证运行时数值行为。涉及数值语义的推断已在正文标注【推断】，未确认项标注【未知】。任何用于生产的设计决策，建议先用 demo 数据做黄金样本对比后再固化。

---

*报告完。*