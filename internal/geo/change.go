// change.go 数据集版本与变更留痕（F-B17 / 设计 3.4.4）。
//
// 三件事，职责边界很清楚：
//
//	① 记录：业务写操作在**同一事务**里把行级 before/after 追加进 geo_dataset_change。
//	   设计硬要求"不允许数据改了但没留痕"，所以记录只能跟业务写共享事务，不能事后补。
//	② 对比：按 change_seq 区间从基线重放 delta，压成"每行最终态差异"（NetChanges 是纯函数，可单测）。
//	③ 回滚：把区间 delta 反向逐条应用（id 降序），生成新版本，被取代的版本置 obsolete——不删历史。
//
// 精度约定（设计 3.4.4「精度」条）：numeric 列一律记字符串形式的原始精度（"2.700000"），
// 绝不记格式化后的展示值；null 与 "" 严格区分（null 记 JSON null，"" 记空串）。
package geo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/geom"
)

// 变更操作类型（与 ck_change_op 约束一致）。
const (
	ChangeOpInsert = "insert"
	ChangeOpUpdate = "update"
	ChangeOpDelete = "delete"
)

// 纳入留痕的业务表名（其余表不记；列入白名单的才可被回滚写回）。
const (
	TblHole    = "geo_hole"
	TblSurvey  = "geo_hole_survey"
	TblSample  = "geo_sample"
	TblGrade   = "geo_sample_grade"
	TblDensity = "geo_sample_density"
)

// changeWritable 反向回写白名单：表 → 允许写回的列。
//
// 只列"可回退的标量列"：id、审计列、乐观锁 version 一律不写回
// （回写 version 会把并发编辑的乐观锁判据改坏）。
var changeWritable = map[string][]string{
	TblHole: {"hole_no", "hole_type", "collar", "depth_max", "azimuth", "dip",
		"trajectory_method", "drilled_at", "final_lith_code", "level_id",
		"is_out_of_range", "out_of_range_note"},
	TblSurvey: {"depth", "azimuth", "dip"},
	TblSample: {"sample_no", "depth_from", "depth_to", "lith_code", "assay_no", "sample_method"},
	TblGrade: {"element_code", "grade_raw", "grade_value", "grade_unit",
		"topgrade_mode", "is_processed", "process_note"},
}

// ===== 快照（写进 before_value / after_value 的 map）=====

// num6 numeric 列统一按 6 位小数记字符串（表里是 numeric(x,6)/(x,3)，6 位向上兼容）。
func num6(v float64) string { return fmt.Sprintf("%.6f", v) }

func ptrNum6(v *float64) any {
	if v == nil {
		return nil
	}
	return num6(*v)
}

func strOrNil(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// dateOnly 日期列按 YYYY-MM-DD 记，null 保持 null。
func dateOnly(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Format("2006-01-02")
}

// holeSnapshot 孔口标量快照（collar 单独存 e/n/z，回写时还原成 PointZ）。
func holeSnapshot(h *Hole) map[string]any {
	return map[string]any{
		"hole_no":           h.HoleNo,
		"hole_type":         h.HoleType,
		"collar":            map[string]any{"e": num6(h.Collar.E), "n": num6(h.Collar.N), "z": num6(h.Collar.Z)},
		"depth_max":         num6(h.DepthMax),
		"azimuth":           num6(h.Azimuth),
		"dip":               num6(h.Dip),
		"trajectory_method": h.TrajectoryMethod,
		"drilled_at":        dateOnly(h.DrilledAt),
		"final_lith_code":   strOrNil(h.FinalLithCode),
		"level_id":          h.LevelID,
		"is_out_of_range":   h.IsOutOfRange,
		"out_of_range_note": strOrNil(h.OutOfRangeNote),
	}
}

// sampleSnapshot 样品快照。
func sampleSnapshot(s *Sample) map[string]any {
	return map[string]any{
		"sample_no":  s.SampleNo,
		"depth_from": num6(s.DepthFrom),
		"depth_to":   num6(s.DepthTo),
		"lith_code":  strOrNil(s.LithCode),
		"assay_no":   strOrNil(s.AssayNo),
	}
}

// gradeSnapshot 品位快照（grade_raw 永久保留，回滚时按快照原样写回）。
func gradeSnapshot(g *SampleGrade) map[string]any {
	return map[string]any{
		"element_code":  g.ElementCode,
		"grade_raw":     ptrNum6(g.GradeRaw),
		"grade_value":   ptrNum6(g.GradeValue),
		"grade_unit":    g.GradeUnit,
		"topgrade_mode": strOrNil(g.TopgradeMode),
	}
}

// ===== 记录器 =====

// changeSet 一次业务操作的变更集合（同事务落库才叫留痕）。
type changeSet struct {
	mineID    int64
	datasetID int64
	versionID int64
	userID    int64
	rows      []DatasetChange
}

func newChangeSet(mineID, datasetID, versionID, userID int64) *changeSet {
	return &changeSet{mineID: mineID, datasetID: datasetID, versionID: versionID, userID: userID}
}

func (cs *changeSet) empty() bool { return cs == nil || len(cs.rows) == 0 }

// record 追加一条变更；before/after 为 nil 表示该侧无值（insert 无 before、delete 无 after）。
func (cs *changeSet) record(table, key, op string, before, after map[string]any) {
	if cs == nil {
		return
	}
	row := DatasetChange{
		MineID:           cs.mineID,
		DatasetID:        cs.datasetID,
		DatasetVersionID: cs.versionID,
		Table:            table,
		RowKey:           key,
		Op:               op,
		ChangedBy:        cs.userID,
	}
	if before != nil {
		if b, err := json.Marshal(before); err == nil {
			row.BeforeValue = b
		}
	}
	if after != nil {
		if a, err := json.Marshal(after); err == nil {
			row.AfterValue = a
		}
	}
	cs.rows = append(cs.rows, row)
}

// recordUpdate 只记真正变了的列；没变化就什么都不记（避免 diff 里全是噪声）。
func (cs *changeSet) recordUpdate(table, key string, before, after map[string]any) {
	b, a := diffMaps(before, after)
	if len(b) == 0 && len(a) == 0 {
		return
	}
	cs.record(table, key, ChangeOpUpdate, b, a)
}

// flush 把变更写进事务。
//
// versionID 允许「先记录、后定版本」：回滚必须先把 delta 反向应用完，才知道
// （或者说才能插入）新版本行。record 在记录瞬间就把 versionID 写进了每行，
// 所以这里统一补齐一遍——否则那些行会带着 dataset_version_id=0 去撞外键。
func (s *Service) flushChanges(ctx context.Context, tx *gorm.DB, cs *changeSet) error {
	if cs.empty() {
		return nil
	}
	if cs.versionID != 0 {
		for i := range cs.rows {
			if cs.rows[i].DatasetVersionID == 0 {
				cs.rows[i].DatasetVersionID = cs.versionID
			}
		}
	}
	return s.repo.ChangeInsert(ctx, tx, cs.rows)
}

// diffMaps 取两张快照的交集差异（键以 before/after 的并集为准，值用 any 比较）。
func diffMaps(before, after map[string]any) (map[string]any, map[string]any) {
	b := map[string]any{}
	a := map[string]any{}
	keys := make([]string, 0, len(before)+len(after))
	seen := map[string]bool{}
	for k := range before {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	for k := range after {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	for _, k := range keys {
		bv, av := before[k], after[k]
		if valueEqual(bv, av) {
			continue
		}
		b[k] = bv
		a[k] = av
	}
	return b, a
}

// valueEqual 快照值比较：都按 JSON 化后的文本比，nl 与 "" 天然不同（"null" vs "\"\""）。
func valueEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	ja, ea := json.Marshal(a)
	jb, eb := json.Marshal(b)
	if ea != nil || eb != nil {
		return false
	}
	return string(ja) == string(jb)
}

// ===== 对比（重放 delta）=====

// FieldChange 单列差异（前端"字段级对照"用）。
type FieldChange struct {
	Field  string `json:"field"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

// DiffItem 行级净差异。
type DiffItem struct {
	TableName string         `json:"tableName"`
	RowKey    string         `json:"rowKey"`
	Op        string         `json:"op"`
	Before    map[string]any `json:"before,omitempty"`
	After     map[string]any `json:"after,omitempty"`
	Changes   []FieldChange  `json:"changes,omitempty"`
}

// TableSummary 按表汇总（新增/修改/删除条数）。
type TableSummary struct {
	Added    int `json:"added"`
	Modified int `json:"modified"`
	Removed  int `json:"removed"`
}

// VersionDiff 两版本之间的差异。
type VersionDiff struct {
	FromVersionID int64                   `json:"fromVersionId"`
	ToVersionID   int64                   `json:"toVersionId"`
	FromSeq       int64                   `json:"fromSeq"`
	ToSeq         int64                   `json:"toSeq"`
	Items         []DiffItem              `json:"items"`
	Summary       map[string]TableSummary `json:"summary"`
	Truncated     bool                    `json:"truncated"`
}

// NetChanges 把按时间顺序的变更明细压成"每行最终态差异"。
//
// 规则（这就是"从基线重放 delta"的净效果）：
//   - 先 insert 后 delete → 净无变化，不出现（否则 diff 里全是"建了又删"的噪声）；
//   - 只 insert → 新增，after 取最后一次的值；
//   - 最后是 delete → 删除，before 取第一次的值；
//   - 其余 → 修改，before 取第一次、after 取最后一次；若两者相等同样不出现。
func NetChanges(rows []DatasetChange) []DiffItem {
	type key struct{ table, row string }
	type state struct {
		firstBefore map[string]any
		lastAfter   map[string]any
		hasInsert   bool
		lastOp      string
		seq         []DatasetChange
	}
	order := make([]key, 0, len(rows))
	states := make(map[key]*state, len(rows))

	for _, r := range rows {
		k := key{r.Table, r.RowKey}
		st, ok := states[k]
		if !ok {
			st = &state{}
			states[k] = st
			order = append(order, k)
		}
		if st.firstBefore == nil && r.BeforeValue != nil {
			st.firstBefore = decodeSnapshot(r.BeforeValue)
		}
		if r.AfterValue != nil {
			st.lastAfter = decodeSnapshot(r.AfterValue)
		}
		if r.Op == ChangeOpInsert {
			st.hasInsert = true
		}
		st.lastOp = r.Op
		st.seq = append(st.seq, r)
	}

	out := make([]DiffItem, 0, len(order))
	for _, k := range order {
		st := states[k]
		it := DiffItem{TableName: k.table, RowKey: k.row}

		switch {
		case st.hasInsert && st.lastOp == ChangeOpDelete:
			continue // 建了又删：净无变化
		case st.hasInsert:
			it.Op = ChangeOpInsert
			it.After = st.lastAfter
		case st.lastOp == ChangeOpDelete:
			it.Op = ChangeOpDelete
			it.Before = st.firstBefore
		default:
			if valueEqual(st.firstBefore, st.lastAfter) {
				continue // 改了又改回来：净无变化
			}
			it.Op = ChangeOpUpdate
			it.Before, it.After = st.firstBefore, st.lastAfter
			it.Changes = fieldChanges(st.firstBefore, st.lastAfter)
		}
		out = append(out, it)
	}
	return out
}

// fieldChanges 生成字段级差异（按字段名排序，保证输出稳定可比对）。
func fieldChanges(before, after map[string]any) []FieldChange {
	b, a := diffMaps(before, after)
	keys := make([]string, 0, len(b))
	for k := range b {
		keys = append(keys, k)
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := make([]FieldChange, 0, len(keys))
	for _, k := range keys {
		bv, av := before[k], after[k]
		if _, ok := b[k]; !ok && before != nil {
			bv = nil
		}
		if _, ok := a[k]; !ok && after != nil {
			av = nil
		}
		out = append(out, FieldChange{Field: k, Before: bv, After: av})
	}
	return out
}

func decodeSnapshot(raw []byte) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return m
}

// summarizeDiff 按表汇总。
func summarizeDiff(items []DiffItem) map[string]TableSummary {
	out := map[string]TableSummary{}
	for _, it := range items {
		s := out[it.TableName]
		switch it.Op {
		case ChangeOpInsert:
			s.Added++
		case ChangeOpUpdate:
			s.Modified++
		case ChangeOpDelete:
			s.Removed++
		}
		out[it.TableName] = s
	}
	return out
}

// DiffVersions 对比两个版本的数据状态。
//
// fromVersionID 传 0 表示"从空基线开始"（即整个数据集的全部留痕），
// 用来回答"这个库是怎么长出来的"。
func (s *Service) DiffVersions(ctx context.Context, mineID, datasetID, fromVersionID, toVersionID int64) (*VersionDiff, error) {
	if _, err := s.repo.DatasetGet(ctx, mineID, datasetID); err != nil {
		return nil, err
	}
	to, err := s.versionOfDataset(ctx, mineID, datasetID, toVersionID)
	if err != nil {
		return nil, err
	}
	var fromSeq int64
	var fromID int64
	if fromVersionID > 0 {
		from, err := s.versionOfDataset(ctx, mineID, datasetID, fromVersionID)
		if err != nil {
			return nil, err
		}
		fromSeq, fromID = from.ChangeSeq, from.ID
	}
	if to.ChangeSeq < fromSeq {
		return nil, errs.New(errs.CodeRollbackBad, "目标版本的变更水位低于基准版本（版本顺序反了）")
	}

	rows, cut, err := s.repo.ChangeRange(ctx, datasetID, fromSeq, to.ChangeSeq, 5000)
	if err != nil {
		return nil, err
	}
	items := NetChanges(rows)
	return &VersionDiff{
		FromVersionID: fromID,
		ToVersionID:   to.ID,
		FromSeq:       fromSeq,
		ToSeq:         to.ChangeSeq,
		Items:         items,
		Summary:       summarizeDiff(items),
		Truncated:     cut,
	}, nil
}

// versionOfDataset 取版本并校验它属于该数据集（跨数据集一律 40031）。
func (s *Service) versionOfDataset(ctx context.Context, mineID, datasetID, versionID int64) (*DatasetVersion, error) {
	if versionID <= 0 {
		v, err := s.repo.VersionCurrent(ctx, datasetID)
		if err != nil {
			return nil, err
		}
		if v == nil {
			return nil, errs.New(errs.CodeRollbackBad, "该数据集还没有任何版本")
		}
		return v, nil
	}
	v, err := s.repo.VersionGet(ctx, mineID, versionID)
	if err != nil {
		if err == ErrNotFound {
			return nil, errs.New(errs.CodeRollbackBad, "版本不存在或不属于该矿山")
		}
		return nil, err
	}
	if v.DatasetID != datasetID {
		return nil, errs.New(errs.CodeRollbackBad, "回滚/对比目标不属于当前数据集，已阻止")
	}
	return v, nil
}

// ===== manifest（API-064）=====

// Manifest 计算输入凭据：算量/统计提交前先拿它，结果随参数一起存，
// 溯源链才说得清"这个数是哪个版本算的"。
type Manifest struct {
	DatasetID        int64      `json:"datasetId"`
	DatasetVersionID int64      `json:"datasetVersionId"`
	VersionNo        int        `json:"versionNo"`
	ChangeSeq        int64      `json:"changeSeq"`
	Status           string     `json:"status"`
	ElementList      []string   `json:"elementList"`
	HoleCount        int64      `json:"holeCount"`
	SampleCount      int64      `json:"sampleCount"`
	TotalLength      float64    `json:"totalLength"`
	ManifestHash     string     `json:"manifestHash"`
	LockedAt         *time.Time `json:"lockedAt"`
}

// DatasetManifest 组装 manifest。
//
// manifestHash 只覆盖"会影响计算结果"的字段：版本 + 水位 + 元素清单 + 原始规模。
// 它必须能在前端原样回传后由后端重算比对，因此不允许把时间戳之类易变值算进去。
func (s *Service) DatasetManifest(ctx context.Context, mineID, datasetID, versionID int64) (*Manifest, error) {
	ds, err := s.repo.DatasetGet(ctx, mineID, datasetID)
	if err != nil {
		return nil, err
	}
	v, err := s.versionOfDataset(ctx, mineID, datasetID, versionID)
	if err != nil {
		return nil, err
	}
	if v.Status == "draft" {
		return nil, errs.New(errs.CodeBadParam, "草稿版本不能作为计算输入，请先提交")
	}
	m := &Manifest{
		DatasetID:        datasetID,
		DatasetVersionID: v.ID,
		VersionNo:        v.VersionNo,
		ChangeSeq:        v.ChangeSeq,
		Status:           v.Status,
		ElementList:      ds.ElementCodes,
		HoleCount:        int64(ds.CollarCount),
		SampleCount:      int64(ds.SampleCount),
		TotalLength:      ds.TotalLength,
		LockedAt:         v.LockedAt,
	}
	m.ManifestHash = manifestHashOf(m)
	return m, nil
}

// manifestHashOf 生成稳定哈希（字段顺序固定，元素清单排序后参与）。
func manifestHashOf(m *Manifest) string {
	elems := append([]string(nil), m.ElementList...)
	sort.Strings(elems)
	raw := fmt.Sprintf("v=%d|seq=%d|ds=%d|elems=%s|holes=%d|samples=%d|len=%.3f",
		m.VersionNo, m.ChangeSeq, m.DatasetID, strings.Join(elems, ","),
		m.HoleCount, m.SampleCount, m.TotalLength)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// ===== 回滚（反向应用 delta）=====

// RollbackResult 回滚结果。
type RollbackResult struct {
	VersionID       int64 `json:"versionId"`
	VersionNo       int   `json:"versionNo"`
	RolledBackFrom  int64 `json:"rolledBackFrom"`
	RolledBackTo    int64 `json:"rolledBackTo"`
	RevertedChanges int   `json:"revertedChanges"`
	Obsoleted       int64 `json:"obsoletedVersions"`
}

// RollbackVersion 回滚到历史版本的数据状态：**生成新版本，不删历史**。
//
// 机制：取 (target.change_seq, current.change_seq] 区间的 delta，按 id 降序反向应用，
// 再把这次反向操作本身记成新变更（op 取实际写入动作），最后提交为新版本。
// 被取代的版本（version_no > 目标）置 obsolete：仍可查，不可再被新计算引用。
func (s *Service) RollbackVersion(ctx context.Context, mineID, userID, targetVersionID int64, note string) (*RollbackResult, error) {
	note = strings.TrimSpace(note)
	if len([]rune(note)) < 5 {
		return nil, errs.New(errs.CodeBadParam, "回滚说明必填且不少于 5 个字（要能解释为什么回滚）")
	}
	if len(note) > 500 {
		return nil, errs.New(errs.CodeBadParam, "回滚说明不超过 500 字")
	}

	target, err := s.repo.VersionGet(ctx, mineID, targetVersionID)
	if err != nil {
		if err == ErrNotFound {
			return nil, errs.New(errs.CodeRollbackBad, "回滚目标不存在或不属于该矿山")
		}
		return nil, err
	}
	if target.Status == "locked" {
		return nil, errs.New(errs.CodeVersionLocked, "该版本已锁定，如需修改请提交新版本")
	}
	if target.Status == "obsolete" {
		return nil, errs.New(errs.CodeRollbackBad, "该版本已作废，不能作为回滚目标")
	}

	current, err := s.repo.VersionCurrent(ctx, target.DatasetID)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, errs.New(errs.CodeRollbackBad, "该数据集还没有当前版本")
	}
	if current.ID == target.ID {
		return nil, errs.New(errs.CodeBadParam, "目标就是当前版本，无需回滚")
	}
	if current.Status == "locked" {
		return nil, errs.New(errs.CodeVersionLocked, "当前版本已锁定，禁止回滚")
	}

	rows, _, err := s.repo.ChangeRange(ctx, target.DatasetID, target.ChangeSeq, current.ChangeSeq, 20000)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errs.New(errs.CodeBadParam, "目标版本与当前版本之间没有数据变更，无需回滚")
	}

	res := &RollbackResult{
		RolledBackFrom:  current.ID,
		RolledBackTo:    target.ID,
		RevertedChanges: len(rows),
	}
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// ① 反向逐条应用（id 降序 = 时间倒放）
		undo := newChangeSet(mineID, target.DatasetID, 0, userID)
		for i := len(rows) - 1; i >= 0; i-- {
			if e := s.revertChange(ctx, tx, target.DatasetID, rows[i], undo); e != nil {
				return e
			}
		}

		// ② 被取代的版本置 obsolete —— 必须排在「插入新版本」之前。
		//    VersionObsoleteAfter 的语义是「把 version_no 大于目标版本的全作废」，
		//    若等新版本插完再作废，新版本自己（version_no 最大）会被一起置 obsolete，
		//    表现为「回滚成功、但当前版本已作废」，后续锁定/提交/回滚全部连锁报 40005。
		obsoleted, e := s.repo.VersionObsoleteAfter(ctx, tx, target.DatasetID, target.VersionNo)
		if e != nil {
			return e
		}
		res.Obsoleted = obsoleted

		// ③ 新版本
		maxNo, e := s.repo.VersionNextNo(ctx, tx, target.DatasetID)
		if e != nil {
			return e
		}
		nv := &DatasetVersion{
			MineID:    mineID,
			DatasetID: target.DatasetID,
			VersionNo: maxNo,
			ChangeSeq: current.ChangeSeq,
			Summary: []byte(fmt.Sprintf(
				`{"rollback":{"from":%d,"to":%d,"reverted":%d}}`,
				current.ID, target.ID, len(rows))),
			Note:        note,
			Status:      "committed",
			CommittedBy: userID,
		}
		if e := s.repo.VersionInsert(ctx, tx, nv); e != nil {
			return e
		}
		res.VersionID, res.VersionNo = nv.ID, nv.VersionNo

		// ④ 把反向操作本身记成变更（挂在新版本上，溯源不断链）
		undo.versionID = nv.ID
		if e := s.flushChanges(ctx, tx, undo); e != nil {
			return e
		}
		// ⑤ 水位补齐到最新：否则新版本的水位比它自己产生的变更还小，
		//    下次按区间重放时这段 delta 会被漏掉（diff 看起来"回滚没生效"）
		var maxSeq int64
		if e := tx.WithContext(ctx).Raw(
			`SELECT COALESCE(MAX(id),0) FROM geo_dataset_change WHERE dataset_id = ?`,
			target.DatasetID).Scan(&maxSeq).Error; e != nil {
			return e
		}
		nv.ChangeSeq = maxSeq
		if e := s.repo.VersionSetChangeSeq(ctx, tx, nv.ID, maxSeq); e != nil {
			return e
		}

		return s.repo.DatasetSetCurrentVersion(ctx, tx, target.DatasetID, nv.ID)
	})
	if err != nil {
		return nil, err
	}
	_ = s.repo.QualityReportMarkStale(ctx, target.DatasetID)
	return res, nil
}

// revertChange 反向应用一条变更，并把"这次写回"登记进 undo 变更集。
func (s *Service) revertChange(ctx context.Context, tx *gorm.DB, datasetID int64, c DatasetChange, undo *changeSet) error {
	before := decodeSnapshot(c.BeforeValue)
	after := decodeSnapshot(c.AfterValue)

	switch c.Table {
	case TblHole:
		return s.revertRow(ctx, tx, undo, datasetID, c, before, after, holeWhere, []any{datasetID, c.RowKey})
	case TblSample:
		return s.revertRow(ctx, tx, undo, datasetID, c, before, after, sampleWhere, []any{datasetID, c.RowKey})
	case TblGrade:
		key, elem, ok := splitCompoundKey(c.RowKey)
		if !ok {
			return errs.New(errs.CodeRollbackBad, fmt.Sprintf("品位变更的业务键格式不对：%s", c.RowKey))
		}
		return s.revertRow(ctx, tx, undo, datasetID, c, before, after,
			`g.id = (SELECT g2.id FROM geo_sample_grade g2 JOIN geo_sample s2 ON s2.id = g2.sample_id
			         WHERE s2.dataset_id = ? AND s2.sample_no = ? AND g2.element_code = ? ORDER BY g2.id DESC LIMIT 1)`,
			[]any{datasetID, key, elem})
	case TblSurvey:
		key, depthStr, ok := splitCompoundKey(c.RowKey)
		if !ok {
			return errs.New(errs.CodeRollbackBad, fmt.Sprintf("测斜变更的业务键格式不对：%s", c.RowKey))
		}
		return s.revertRow(ctx, tx, undo, datasetID, c, before, after,
			`sv.id = (SELECT sv2.id FROM geo_hole_survey sv2 JOIN geo_hole h2 ON h2.id = sv2.hole_id
			         WHERE h2.dataset_id = ? AND h2.hole_no = ? AND sv2.depth = ?::numeric ORDER BY sv2.id DESC LIMIT 1)`,
			[]any{datasetID, key, depthStr})
	default:
		return errs.New(errs.CodeRollbackBad,
			fmt.Sprintf("表 %s 未纳入回滚白名单（一期只回滚孔口/测斜/样品/品位）", c.Table))
	}
}

// revertRow 通用单行回退：
//
//	insert 的反向 = 软删除；update 的反向 = 写回 before；delete 的反向 = 清软删并写回 before。
func (s *Service) revertRow(ctx context.Context, tx *gorm.DB, undo *changeSet, datasetID int64,
	c DatasetChange, before, after map[string]any, whereSQL string, whereArgs []any) error {

	cols := changeWritable[c.Table]

	// 反向动作对应的快照：insert→删除，其余→before
	undoOp := ChangeOpUpdate
	snap := before
	if c.Op == ChangeOpInsert {
		undoOp = ChangeOpDelete
		snap = after // 删除前留一份"被删掉的样子"，便于再次回滚回来
	}

	if undoOp == ChangeOpDelete {
		// 软删（不物理删：留痕体系里不存在真删除）
		if err := s.execSoftDelete(ctx, tx, c.Table, whereSQL, whereArgs); err != nil {
			return err
		}
		undo.record(c.Table, c.RowKey, ChangeOpDelete, snap, nil)
		return nil
	}

	if snap == nil {
		return errs.New(errs.CodeRollbackBad,
			fmt.Sprintf("变更 #%d 缺少可回写的快照，无法回滚（建议改为提交新版本覆盖）", c.ID))
	}
	sets := make([]string, 0, len(cols))
	args := make([]any, 0, len(cols)+len(whereArgs))
	for _, col := range cols {
		v, ok := snap[col]
		if !ok {
			continue // 快照里没有这列（老记录/该列不在白名单），保持现值
		}
		cv, err := snapshotValue(col, v)
		if err != nil {
			return errs.New(errs.CodeRollbackBad, fmt.Sprintf("字段 %s 的快照值无法还原：%v", col, err))
		}
		// 注意：PostgreSQL 的 SET 子句**不允许**带表别名前缀（SET t.col 会报 42703），
		// 即使 FROM/WHERE 里用了别名，这里也只能写裸列名。
		sets = append(sets, fmt.Sprintf("%s = ?", col))
		args = append(args, cv)
	}
	if len(sets) == 0 {
		return nil
	}
	// 回写一律顺带清掉软删标记（delete 的反向就是"复活"）
	sets = append(sets, "deleted_at = NULL")
	args = append(args, whereArgs...)

	sql := fmt.Sprintf(`UPDATE %s AS t SET %s WHERE %s`, c.Table, strings.Join(sets, ", "), whereSQL)
	if err := tx.WithContext(ctx).Exec(sql, args...).Error; err != nil {
		return fmt.Errorf("回退 %s/%s 失败：%w", c.Table, c.RowKey, err)
	}
	undo.record(c.Table, c.RowKey, ChangeOpUpdate, after, before)
	return nil
}

// execSoftDelete 软删一行（表名来自白名单常量，拼接安全）。
func (s *Service) execSoftDelete(ctx context.Context, tx *gorm.DB, table, whereSQL string, args []any) error {
	sql := fmt.Sprintf(`UPDATE %s AS t SET t.deleted_at = now() WHERE %s`, table, whereSQL)
	if err := tx.WithContext(ctx).Exec(sql, args...).Error; err != nil {
		return fmt.Errorf("回退时软删 %s 失败：%w", table, err)
	}
	return nil
}

// snapshotValue 把 JSON 快照值还原成可写库的值（只有日期与点位需要特殊处理）。
func snapshotValue(col string, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch col {
	case "collar":
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("collar 快照不是对象")
		}
		return geom.PointZ{E: toFloat(m["e"]), N: toFloat(m["n"]), Z: toFloat(m["z"])}, nil
	case "drilled_at":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("drilled_at 快照不是字符串")
		}
		t, err := time.Parse("2006-01-02", str)
		if err != nil {
			return nil, err
		}
		return t, nil
	}
	return v, nil
}

func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case string:
		var f float64
		fmt.Sscanf(n, "%g", &f)
		return f
	}
	return 0
}

// holeWhere / sampleWhere 业务键定位（纯常量，无拼接注入面）。
var (
	holeWhere   = `t.dataset_id = ? AND t.hole_no = ?`
	sampleWhere = `t.dataset_id = ? AND t.sample_no = ?`
)

// splitCompoundKey 拆 "S-001#Au" / "ZK-001#2.500" 形式的复合键。
func splitCompoundKey(key string) (string, string, bool) {
	i := strings.LastIndex(key, "#")
	if i <= 0 || i == len(key)-1 {
		return "", "", false
	}
	return key[:i], key[i+1:], true
}

// compoundKey 组复合键（写留痕时用，和 splitCompoundKey 必须对称）。
func compoundKey(parts ...string) string { return strings.Join(parts, "#") }
