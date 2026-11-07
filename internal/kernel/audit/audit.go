// Package audit 数据版本与审计（骨架）。
//
// 依据《webMine 系统概要设计说明书》3.4.4：
//   - 版本 = 变更集上界序号；事实表原地更新，行级前后值追加进 change 表（append-only）。
//   - 计算绑定 manifest 快照（BR-01）；写入走拦截器式记录，保证不漏。
//   - 一期为占位：Record 目前只留接口签名，落库逻辑待 M2 数据层接入。
package audit

// Change 行级变更记录（append-only）。
type Change struct {
	Table    string `json:"table"`
	RowID    int64  `json:"rowId"`
	Field    string `json:"field"`
	Before   string `json:"before,omitempty"`
	After    string `json:"after,omitempty"`
	Version  int64  `json:"version"`
}

// Recorder 审计写入接口；由数据层实现（拦截器式）。
type Recorder interface {
	Record(changes []Change) error
}
