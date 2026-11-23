package geo

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// TestIntegrationCreateMapping 覆盖 F-B01 建字段映射方案的真实落库路径。
//
// 三件必须成立的事：
//   - 前端传 JSON 对象（不是 base64 串）能建成功 —— 本轮线上报错就是这条断了；
//   - jsonb 三列 NOT NULL DEFAULT '{}'，前端不传时不能写 NULL 撞 23502；
//   - 读回来的 mapping 仍然是对象，别在出参上退化成 base64。
func TestIntegrationCreateMapping(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)

	// ① 带完整对象
	m, err := svc.CreateMapping(ctx, mineID, MappingCreate{
		Code:      "MAP-INT-01",
		Name:      "标准孔口映射",
		TableType: "collar",
		Mapping:   json.RawMessage(`{"钻孔号":"hole_no","东坐标":"collar_e"}`),
		TypeMap:   json.RawMessage(`{"孔深":"numeric(10,2)"}`),
		UnitMap:   json.RawMessage(`{"孔深":0.001}`),
	})
	if err != nil {
		t.Fatalf("建映射方案失败：%v", err)
	}
	if m.ID <= 0 {
		t.Fatalf("应回填主键，实得 %d", m.ID)
	}

	var mapping, typeMap, unitMap string
	if err := db.Raw(
		`SELECT mapping::text, type_map::text, unit_map::text
		   FROM geo_field_mapping WHERE id = ?`, m.ID,
	).Row().Scan(&mapping, &typeMap, &unitMap); err != nil {
		t.Fatalf("读回落库值失败：%v", err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(mapping), &got); err != nil {
		t.Fatalf("落库的 mapping 不是 JSON 对象：%s（%v）", mapping, err)
	}
	if got["钻孔号"] != "hole_no" {
		t.Fatalf("mapping 落库内容不对：%s", mapping)
	}
	if typeMap != `{"孔深": "numeric(10,2)"}` {
		t.Fatalf("type_map 落库内容不对：%s", typeMap)
	}
	// 单位系数必须还是数字，不能被当成字符串存进去。
	var unit map[string]float64
	if err := json.Unmarshal([]byte(unitMap), &unit); err != nil {
		t.Fatalf("unit_map 不是数字映射：%s（%v）", unitMap, err)
	}
	if unit["孔深"] != 0.001 {
		t.Fatalf("unit_map 落库内容不对：%s", unitMap)
	}

	// ② 三列都不传：兜成 {}，不能撞 NOT NULL
	blank, err := svc.CreateMapping(ctx, mineID, MappingCreate{
		Code:      "MAP-INT-02",
		Name:      "空映射",
		TableType: "sample",
	})
	if err != nil {
		t.Fatalf("不传 mapping 应兜成空对象，实得：%v", err)
	}
	if err := db.Raw(
		`SELECT mapping::text, type_map::text, unit_map::text
		   FROM geo_field_mapping WHERE id = ?`, blank.ID,
	).Row().Scan(&mapping, &typeMap, &unitMap); err != nil {
		t.Fatalf("读回默认值失败：%v", err)
	}
	for _, v := range []string{mapping, typeMap, unitMap} {
		if v != "{}" {
			t.Fatalf("未传时应落空对象，实得 %q", v)
		}
	}

	// ③ 数组不是映射表：入口就该拦掉，且不落库
	_, err = svc.CreateMapping(ctx, mineID, MappingCreate{
		Code:      "MAP-INT-03",
		Name:      "数组映射",
		TableType: "collar",
		Mapping:   json.RawMessage(`["hole_no"]`),
	})
	if err == nil {
		t.Fatal("数组形态的 mapping 应被拒绝")
	}
	if e, ok := err.(*errs.Error); ok && e.Code != 10001 {
		t.Fatalf("期望 10001，实得 %d", e.Code)
	}
	var cnt int64
	if err := db.Raw(
		`SELECT count(*) FROM geo_field_mapping WHERE mine_id = ? AND code = 'MAP-INT-03'`, mineID,
	).Row().Scan(&cnt); err != nil {
		t.Fatalf("计数失败：%v", err)
	}
	if cnt != 0 {
		t.Fatalf("被拒的映射不应落库，实得 %d 条", cnt)
	}

	// ④ 列表接口读回来的 mapping 仍是对象（前端表格直接渲染，不能是 base64）
	list, err := svc.ListMappings(ctx, mineID)
	if err != nil {
		t.Fatalf("列表失败：%v", err)
	}
	var found bool
	for _, it := range list {
		if it.Code != "MAP-INT-01" {
			continue
		}
		found = true
		if err := json.Unmarshal(it.Mapping, &got); err != nil {
			t.Fatalf("列表里的 mapping 不是对象：%s", it.Mapping)
		}
		if got["东坐标"] != "collar_e" {
			t.Fatalf("列表里的 mapping 内容不对：%s", it.Mapping)
		}
	}
	if !found {
		t.Fatal("列表里应能查到 MAP-INT-01")
	}
}

// TestIntegrationUpdateMapping 覆盖 F-B01 编辑映射方案的落库路径。
//
// 编辑比新建多几件必须成立的事：
//   - 三个 jsonb 列是全量覆盖（不是"只改名字"的补丁语义），空值要真的落 {}；
//   - dataset_id 允许从「绑数据集」改回「全矿通用」（NULL），这正是不能用
//     gorm 结构体 Updates 的原因——它会跳过 nil 字段；
//   - version 传旧值必须回 10005 且**不落库**；
//   - 改编码撞了矿内已有方案要回 40001，不能静默成功。
func TestIntegrationUpdateMapping(t *testing.T) {
	db := openTestDB(t)
	svc := NewService(NewRepo(db))
	ctx := context.Background()
	mineID := setupMine(t, db)

	ds, err := svc.CreateDataset(ctx, mineID, DatasetCreate{
		Code: "DS-UPD-01", Name: "编辑用钻孔库", DatasetType: "drillhole",
		ElementCodes: []string{"Au"},
	})
	if err != nil {
		t.Fatalf("建数据集失败：%v", err)
	}
	other, err := svc.CreateMapping(ctx, mineID, MappingCreate{
		Code: "MAP-UPD-02", Name: "占位方案", TableType: "survey",
	})
	if err != nil {
		t.Fatalf("建占位方案失败：%v", err)
	}

	m, err := svc.CreateMapping(ctx, mineID, MappingCreate{
		Code: "MAP-UPD-01", Name: "孔口映射", TableType: "collar",
		Mapping: json.RawMessage(`{"钻孔号":"hole_no"}`),
	})
	if err != nil {
		t.Fatalf("建方案失败：%v", err)
	}
	// 初始版本必须为正：服务层把 version=0 当作「不校验」，若库里从 0 起，
	// 前端的第一次编辑就等于没有并发保护（DDL 的 default 1 要靠 default 标签才生效）。
	var v0 int
	if err := db.Raw(`SELECT version FROM geo_field_mapping WHERE id = ?`, m.ID).
		Row().Scan(&v0); err != nil {
		t.Fatalf("读取初始版本失败：%v", err)
	}
	if v0 <= 0 {
		t.Fatalf("初始版本必须为正（version=0 会被服务层当作「不校验」），实得 %d", v0)
	}

	// ① 正常编辑：改名字、补全映射、绑数据集、打开可复用
	yes := true
	upd, err := svc.UpdateMapping(ctx, mineID, m.ID, MappingUpdate{
		DatasetID: &ds.ID,
		Code:      "MAP-UPD-01",
		Name:      "孔口映射（修订）",
		TableType: "collar",
		Mapping: json.RawMessage(
			`{"孔号":"hole_no","东坐标":"collar_e","北坐标":"collar_n","标高":"collar_z","孔深":"depth_max"}`),
		TypeMap:    json.RawMessage(`{"孔深":"numeric(10,2)"}`),
		UnitMap:    json.RawMessage(`{"孔深":0.001}`),
		IsReusable: &yes,
		Version:    &v0,
	})
	if err != nil {
		t.Fatalf("编辑失败：%v", err)
	}
	if upd.Version != v0+1 {
		t.Fatalf("版本应自增到 %d，实得 %d", v0+1, upd.Version)
	}

	var (
		name, mapping, typeMap, unitMap string
		datasetID                       *int64
		reusable                        bool
		version                         int
	)
	if err := db.Raw(
		`SELECT name, mapping::text, type_map::text, unit_map::text,
		        dataset_id, is_reusable, version
		   FROM geo_field_mapping WHERE id = ?`, m.ID,
	).Row().Scan(&name, &mapping, &typeMap, &unitMap, &datasetID, &reusable, &version); err != nil {
		t.Fatalf("读回编辑结果失败：%v", err)
	}
	if name != "孔口映射（修订）" {
		t.Fatalf("名称未更新，实得 %q", name)
	}
	if datasetID == nil || *datasetID != ds.ID {
		t.Fatalf("dataset_id 应改为 %d，实得 %v", ds.ID, datasetID)
	}
	if !reusable {
		t.Fatal("is_reusable 应改为 true")
	}
	if version != v0+1 {
		t.Fatalf("库里的 version 应为 %d，实得 %d", v0+1, version)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(mapping), &got); err != nil {
		t.Fatalf("落库的 mapping 不是对象：%s（%v）", mapping, err)
	}
	if got["孔深"] != "depth_max" || len(got) != 5 {
		t.Fatalf("mapping 应被全量覆盖成 5 条，实得 %s", mapping)
	}
	if unitMap != `{"孔深": 0.001}` {
		t.Fatalf("unit_map 落库内容不对：%s", unitMap)
	}

	// ② 旧版本号：回 10005，且库里一个字都不能变
	_, err = svc.UpdateMapping(ctx, mineID, m.ID, MappingUpdate{
		Code: "MAP-UPD-01", Name: "不该生效的名字", TableType: "collar",
		Mapping: json.RawMessage(`{"孔号":"hole_no"}`),
		Version: &v0, // 已过期（现在是 v0+1）
	})
	if e, ok := err.(*errs.Error); !ok || e.Code != errs.CodeStateConflict {
		t.Fatalf("旧版本号应回 10005，实得 %v", err)
	}
	var nameAfter string
	if err := db.Raw(`SELECT name FROM geo_field_mapping WHERE id = ?`, m.ID).
		Row().Scan(&nameAfter); err != nil {
		t.Fatalf("读回名称失败：%v", err)
	}
	if nameAfter != "孔口映射（修订）" {
		t.Fatalf("冲突请求不应落库，名称被改成 %q", nameAfter)
	}

	// ③ 编码撞矿内已有方案：40001
	_, err = svc.UpdateMapping(ctx, mineID, m.ID, MappingUpdate{
		Code: other.Code, Name: "抢编码", TableType: "collar",
		Mapping: json.RawMessage(`{"孔号":"hole_no"}`),
	})
	if e, ok := err.(*errs.Error); !ok || e.Code != errs.CodeCodeDup {
		t.Fatalf("编码重复应回 40001，实得 %v", err)
	}

	// ④ 数组形态的 mapping：入口拦掉
	_, err = svc.UpdateMapping(ctx, mineID, m.ID, MappingUpdate{
		Code: "MAP-UPD-01", Name: "数组", TableType: "collar",
		Mapping: json.RawMessage(`["hole_no"]`),
	})
	if e, ok := err.(*errs.Error); !ok || e.Code != 10001 {
		t.Fatalf("数组应回 10001，实得 %v", err)
	}

	// ⑤ dataset_id 传 nil：改回「全矿通用」，必须真的写 NULL
	upd2, err := svc.UpdateMapping(ctx, mineID, m.ID, MappingUpdate{
		Code: "MAP-UPD-01", Name: "孔口映射（通用）", TableType: "collar",
		Mapping: json.RawMessage(`{"孔号":"hole_no"}`),
		Version: &upd.Version,
	})
	if err != nil {
		t.Fatalf("改回全矿通用失败：%v", err)
	}
	var dsAfter *int64
	if err := db.Raw(`SELECT dataset_id FROM geo_field_mapping WHERE id = ?`, m.ID).
		Row().Scan(&dsAfter); err != nil {
		t.Fatalf("读回 dataset_id 失败：%v", err)
	}
	if dsAfter != nil {
		t.Fatalf("dataset_id 应被清成 NULL，实得 %v", *dsAfter)
	}
	if upd2.Version != upd.Version+1 {
		t.Fatalf("第二次编辑版本应为 %d，实得 %d", upd.Version+1, upd2.Version)
	}

	// ⑥ 不存在的 id：ErrNotFound（http 层统一翻成"记录不存在"）
	_, err = svc.UpdateMapping(ctx, mineID, 99999999, MappingUpdate{
		Code: "MAP-UPD-09", Name: "幽灵", TableType: "collar",
	})
	if err != ErrNotFound {
		t.Fatalf("不存在的方案应回 ErrNotFound，实得 %v", err)
	}
}
