package geo

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/daoyuntech/webmine/pkg/geom"
)

// mkChange 造一条变更（before/after 用 map，nil 表示该侧无值）。
func mkChange(table, key, op string, before, after map[string]any) DatasetChange {
	c := DatasetChange{Table: table, RowKey: key, Op: op}
	if before != nil {
		c.BeforeValue, _ = json.Marshal(before)
	}
	if after != nil {
		c.AfterValue, _ = json.Marshal(after)
	}
	return c
}

// TestNetChanges_InsertThenDelete 建了又删 → 净无变化，不能出现在 diff 里。
func TestNetChanges_InsertThenDelete(t *testing.T) {
	rows := []DatasetChange{
		mkChange(TblSample, "S-1", ChangeOpInsert, nil, map[string]any{"sample_no": "S-1"}),
		mkChange(TblSample, "S-1", ChangeOpDelete, map[string]any{"sample_no": "S-1"}, nil),
	}
	if got := NetChanges(rows); len(got) != 0 {
		t.Fatalf("建了又删应净无变化，实得 %d 条：%+v", len(got), got)
	}
}

// TestNetChanges_UpdateChain 多次修改只看首尾，且给出字段级差异。
func TestNetChanges_UpdateChain(t *testing.T) {
	rows := []DatasetChange{
		mkChange(TblSample, "S-1", ChangeOpUpdate,
			map[string]any{"depth_to": "3.000000", "lith_code": "L1"},
			map[string]any{"depth_to": "4.000000", "lith_code": "L1"}),
		mkChange(TblSample, "S-1", ChangeOpUpdate,
			map[string]any{"depth_to": "4.000000", "lith_code": "L1"},
			map[string]any{"depth_to": "5.000000", "lith_code": "L2"}),
	}
	got := NetChanges(rows)
	if len(got) != 1 {
		t.Fatalf("应压成 1 条，实得 %d", len(got))
	}
	it := got[0]
	if it.Op != ChangeOpUpdate {
		t.Fatalf("op 应为 update，实得 %s", it.Op)
	}
	if it.Before["depth_to"] != "3.000000" || it.After["depth_to"] != "5.000000" {
		t.Fatalf("应取首尾值（3.000000 → 5.000000），实得 %v → %v", it.Before["depth_to"], it.After["depth_to"])
	}
	if len(it.Changes) != 2 {
		t.Fatalf("应有 2 个字段变化（depth_to / lith_code），实得 %d：%+v", len(it.Changes), it.Changes)
	}
	// 字段按名排序，输出必须稳定
	if it.Changes[0].Field != "depth_to" || it.Changes[1].Field != "lith_code" {
		t.Fatalf("字段顺序应按名排序，实得 %s / %s", it.Changes[0].Field, it.Changes[1].Field)
	}
}

// TestNetChanges_BackToOriginal 改了又改回来 → 净无变化。
func TestNetChanges_BackToOriginal(t *testing.T) {
	rows := []DatasetChange{
		mkChange(TblHole, "ZK-1", ChangeOpUpdate,
			map[string]any{"depth_max": "100.000000"},
			map[string]any{"depth_max": "120.000000"}),
		mkChange(TblHole, "ZK-1", ChangeOpUpdate,
			map[string]any{"depth_max": "120.000000"},
			map[string]any{"depth_max": "100.000000"}),
	}
	if got := NetChanges(rows); len(got) != 0 {
		t.Fatalf("改回原值应净无变化，实得 %+v", got)
	}
}

// TestNetChanges_InsertAndDelete 只新增 / 只删除。
func TestNetChanges_InsertAndDelete(t *testing.T) {
	rows := []DatasetChange{
		mkChange(TblGrade, "S-1#Au", ChangeOpInsert, nil, map[string]any{"grade_value": "1.200000"}),
		mkChange(TblSample, "S-9", ChangeOpDelete, map[string]any{"sample_no": "S-9"}, nil),
	}
	got := NetChanges(rows)
	if len(got) != 2 {
		t.Fatalf("应得 2 条，实得 %d", len(got))
	}
	byKey := map[string]DiffItem{}
	for _, it := range got {
		byKey[it.RowKey] = it
	}
	if byKey["S-1#Au"].Op != ChangeOpInsert || byKey["S-1#Au"].Before != nil {
		t.Fatalf("新增项不该有 before：%+v", byKey["S-1#Au"])
	}
	if byKey["S-9"].Op != ChangeOpDelete || byKey["S-9"].After != nil {
		t.Fatalf("删除项不该有 after：%+v", byKey["S-9"])
	}
}

// TestSummarizeDiff 按表汇总。
func TestSummarizeDiff(t *testing.T) {
	items := []DiffItem{
		{TableName: TblHole, RowKey: "ZK-1", Op: ChangeOpInsert},
		{TableName: TblHole, RowKey: "ZK-2", Op: ChangeOpUpdate},
		{TableName: TblSample, RowKey: "S-1", Op: ChangeOpDelete},
	}
	sum := summarizeDiff(items)
	if sum[TblHole].Added != 1 || sum[TblHole].Modified != 1 {
		t.Fatalf("孔口汇总应为 +1/~1，实得 %+v", sum[TblHole])
	}
	if sum[TblSample].Removed != 1 {
		t.Fatalf("样品汇总应为 -1，实得 %+v", sum[TblSample])
	}
}

// TestDiffMaps_OnlyChangedKeys 只返回真正变了的列（含 null ↔ "" 的区分）。
func TestDiffMaps_OnlyChangedKeys(t *testing.T) {
	before := map[string]any{"a": "1", "b": nil, "c": ""}
	after := map[string]any{"a": "1", "b": "", "c": nil}
	bc, ac := diffMaps(before, after)
	if _, ok := bc["a"]; ok {
		t.Fatal("未变化的列不该出现在差异里")
	}
	if len(bc) != 2 || len(ac) != 2 {
		t.Fatalf("应只有 b/c 两列变化，实得 %v / %v", bc, ac)
	}
	if bc["b"] != nil || ac["b"] != "" {
		t.Fatalf("null 与 \"\" 必须严格区分，实得 %v → %v", bc["b"], ac["b"])
	}
}

// TestManifestHash 元素顺序不影响哈希，但任一影响计算的字段变了哈希必变。
func TestManifestHash_Stable(t *testing.T) {
	a := &Manifest{DatasetID: 9, VersionNo: 12, ChangeSeq: 88231,
		ElementList: []string{"TFe", "S", "P"}, HoleCount: 4821, SampleCount: 30012, TotalLength: 51234.567}
	b := &Manifest{DatasetID: 9, VersionNo: 12, ChangeSeq: 88231,
		ElementList: []string{"P", "TFe", "S"}, HoleCount: 4821, SampleCount: 30012, TotalLength: 51234.567}
	if manifestHashOf(a) != manifestHashOf(b) {
		t.Fatal("元素清单顺序不应影响 manifest 哈希")
	}
	c := *a
	c.ChangeSeq = 88232
	if manifestHashOf(&c) == manifestHashOf(a) {
		t.Fatal("变更水位变了，哈希必须变（否则锁不住输入）")
	}
	d := *a
	d.SampleCount = 30013
	if manifestHashOf(&d) == manifestHashOf(a) {
		t.Fatal("样品数变了，哈希必须变")
	}
}

// TestSplitCompoundKey 复合业务键的拆分（与 compoundKey 对称）。
func TestSplitCompoundKey(t *testing.T) {
	key, elem, ok := splitCompoundKey(compoundKey("S-001", "Au"))
	if !ok || key != "S-001" || elem != "Au" {
		t.Fatalf("应拆成 S-001/Au，实得 %q/%q/%v", key, elem, ok)
	}
	// 样品号里本身带 # 时，按最后一个 # 拆
	key, elem, ok = splitCompoundKey("S#1#TFe")
	if !ok || key != "S#1" || elem != "TFe" {
		t.Fatalf("按最后一个 # 拆，实得 %q/%q/%v", key, elem, ok)
	}
	for _, bad := range []string{"", "#Au", "S-1#"} {
		if _, _, ok := splitCompoundKey(bad); ok {
			t.Fatalf("%q 不是合法复合键", bad)
		}
	}
}

// TestSnapshotValue 点位与日期快照的还原。
func TestSnapshotValue(t *testing.T) {
	v, err := snapshotValue("collar", map[string]any{"e": "452000.000000", "n": 3000000.0, "z": "100.000000"})
	if err != nil {
		t.Fatalf("collar 还原失败：%v", err)
	}
	p, ok := v.(geom.PointZ)
	if !ok {
		t.Fatalf("collar 应还原为 geom.PointZ，实得 %T", v)
	}
	if p.E != 452000 || p.N != 3000000 || p.Z != 100 {
		t.Fatalf("collar 还原值不对：%+v", p)
	}

	tv, err := snapshotValue("drilled_at", "2026-03-15")
	if err != nil {
		t.Fatalf("日期还原失败：%v", err)
	}
	if tv.(time.Time).Format("2006-01-02") != "2026-03-15" {
		t.Fatalf("日期应为 2026-03-15，实得 %v", tv)
	}
	if _, err := snapshotValue("drilled_at", "2026/03/15"); err == nil {
		t.Fatal("非法日期应报错，而不是静默写零值")
	}
	if v, err := snapshotValue("depth_max", nil); err != nil || v != nil {
		t.Fatalf("nil 快照应原样返回 nil，实得 %v/%v", v, err)
	}
}

// TestChangeWritable_WhitelistSound 白名单里的表必须都是已定义的表名常量。
func TestChangeWritable_WhitelistSound(t *testing.T) {
	known := map[string]bool{TblHole: true, TblSurvey: true, TblSample: true, TblGrade: true}
	for table := range changeWritable {
		if !known[table] {
			t.Errorf("表 %s 不在留痕表常量里", table)
		}
	}
	// id/审计列/乐观锁一律不许回写，否则会把并发判据改坏
	for table, cols := range changeWritable {
		for _, c := range cols {
			switch c {
			case "id", "created_at", "updated_at", "created_by", "updated_by", "version", "mine_id", "dataset_id":
				t.Errorf("%s 白名单里混进了不可回写列 %s", table, c)
			}
		}
	}
}
