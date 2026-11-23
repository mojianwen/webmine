package geo

import (
	"encoding/json"
	"testing"
)

// TestMappingCreateDecode 钉住「前端传 JSON 对象 → 后端能解出来」。
//
// 事故形态：MappingCreate.Mapping 曾声明为 []byte，encoding/json 把 []byte
// 当 base64 字符串解码，前端传 {"钻孔号":"hole_no"} 直接 400：
//
//	请求体不是合法 JSON：json: cannot unmarshal object into Go struct field
//	MappingCreate.mapping of type []uint8
//
// 这里从 HTTP 请求体的原始字节走一遍解码，保证回归时立刻红。
func TestMappingCreateDecode(t *testing.T) {
	body := []byte(`{
		"code": "MAP-01",
		"name": "标准孔口映射",
		"tableType": "collar",
		"mapping": {"钻孔号":"hole_no","东坐标":"collar_e"},
		"typeMap": {"孔深":"numeric(10,2)"},
		"unitMap": {"孔深":0.001},
		"isReusable": true
	}`)

	var in MappingCreate
	if err := json.Unmarshal(body, &in); err != nil {
		t.Fatalf("对象形态的 mapping 必须能解码，实得：%v", err)
	}
	if got := string(in.Mapping); got != `{"钻孔号":"hole_no","东坐标":"collar_e"}` {
		t.Fatalf("mapping 原样保留，实得 %s", got)
	}
	if got := string(in.TypeMap); got != `{"孔深":"numeric(10,2)"}` {
		t.Fatalf("typeMap 原样保留，实得 %s", got)
	}
	if got := string(in.UnitMap); got != `{"孔深":0.001}` {
		t.Fatalf("unitMap 原样保留（数字不能变字符串），实得 %s", got)
	}

	// 出参也不能退化成 base64：前端列表要直接读对象。
	out, err := json.Marshal(FieldMapping{
		ID: 1, Code: "MAP-01", TableType: "collar",
		Mapping: in.Mapping, TypeMap: in.TypeMap, UnitMap: in.UnitMap,
	})
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	var view struct {
		Mapping map[string]string `json:"mapping"`
	}
	if err := json.Unmarshal(out, &view); err != nil {
		t.Fatalf("mapping 必须是 JSON 对象，实得 %s", out)
	}
	if view.Mapping["钻孔号"] != "hole_no" {
		t.Fatalf("回读内容不对：%v", view.Mapping)
	}
}

func TestNormalizeJSONObject(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    string
		wantErr int // 0 = 通过
	}{
		{"未传", "", "{}", 0},
		{"显式 null", "null", "{}", 0},
		{"空白", "   ", "{}", 0},
		{"空对象", "{}", "{}", 0},
		{"正常对象", `{"a":"b"}`, `{"a":"b"}`, 0},
		{"带前后空白", `  {"a":"b"}  `, `{"a":"b"}`, 0},
		{"数组不接受", `["a"]`, "", 10001},
		{"字符串不接受", `"abc"`, "", 10001},
		{"数字不接受", `42`, "", 10001},
		{"非法 JSON", `{"a":`, "", 10001},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, e := normalizeJSONObject("字段映射", json.RawMessage(c.raw))
			if c.wantErr != 0 {
				if e == nil {
					t.Fatalf("期望错误码 %d，实得通过（%s）", c.wantErr, got)
				}
				if e.Code != c.wantErr {
					t.Fatalf("期望码 %d，实得 %d（%s）", c.wantErr, e.Code, e.Msg)
				}
				return
			}
			if e != nil {
				t.Fatalf("期望通过，实得 %v", e)
			}
			if string(got) != c.want {
				t.Fatalf("期望 %s，实得 %s", c.want, got)
			}
		})
	}
}

// TestMappingUpdateDecode 钉住编辑入参的解码语义。
//
// 两个容易踩的点：
//   - isReusable 用 *bool：前端漏传时必须是 nil（服务层据此保持原值），
//     不能解码成 false 把「可复用」方案的勾悄悄取消；
//   - version 用 *int：nil 才是「不校验」，0 是合法版本号，不能被当成没传。
func TestMappingUpdateDecode(t *testing.T) {
	body := []byte(`{
		"code": "MAP-01",
		"name": "标准孔口映射（改）",
		"tableType": "collar",
		"mapping": {"钻孔号":"hole_no"},
		"version": 3
	}`)
	var in MappingUpdate
	if err := json.Unmarshal(body, &in); err != nil {
		t.Fatalf("编辑入参解码失败：%v", err)
	}
	if in.IsReusable != nil {
		t.Fatalf("未传 isReusable 必须是 nil，实得 %v", *in.IsReusable)
	}
	if in.Version == nil || *in.Version != 3 {
		t.Fatalf("version 应解析为 3，实得 %v", in.Version)
	}
	if string(in.Mapping) != `{"钻孔号":"hole_no"}` {
		t.Fatalf("mapping 应原样保留，实得 %s", in.Mapping)
	}
	if in.DatasetID != nil {
		t.Fatalf("未传 datasetId 应是 nil（全矿通用），实得 %v", *in.DatasetID)
	}

	// 显式 false 必须能区分出来，否则「取消可复用」这个动作就不生效。
	var off MappingUpdate
	if err := json.Unmarshal([]byte(`{"code":"X","name":"Y","tableType":"survey","isReusable":false}`), &off); err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	if off.IsReusable == nil || *off.IsReusable {
		t.Fatalf("显式 false 应解出非 nil 的 false，实得 %v", off.IsReusable)
	}

	// 关键：0 是合法版本号（历史数据 GORM 写进去的就是 0），不能和「没传」共用一个零值，
	// 否则最早那批方案永远跳过并发校验。
	var zero MappingUpdate
	if err := json.Unmarshal(
		[]byte(`{"code":"X","name":"Y","tableType":"collar","version":0}`), &zero); err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	if zero.Version == nil || *zero.Version != 0 {
		t.Fatalf("显式 version=0 应解出非 nil 的 0，实得 %v", zero.Version)
	}
	var absent MappingUpdate
	if err := json.Unmarshal([]byte(`{"code":"X","name":"Y","tableType":"collar"}`), &absent); err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	if absent.Version != nil {
		t.Fatalf("未传 version 应为 nil，实得 %v", *absent.Version)
	}
}
