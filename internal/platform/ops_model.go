// M7-2 平台运维四件套的视图与入参：审计检索、通知中心、受控词表、系统参数。
//
// 为什么和 admin_model.go 分开放而不是继续往里加：
// admin_* 是"谁能进这个系统"（账号、角色、矿山授权），ops_* 是"系统里发生了什么"
// （留痕、通知、词表、阈值）。两组数据的读者不同——前者只有管理员，后者人人有份——
// 混在一个文件里，后来者很难判断某条规则该守哪一组。
package platform

import (
	"encoding/json"
	"time"
)

// ---------- 审计检索（API-017 / PG-17） ----------

// AuditQuery 审计检索条件。
//
// 四个维度是设计 7.2.1 写明的"对象 / 操作人 / 时间 / 动作"，一个不多一个不少。
// 不提供"关键字全文搜"：审计的 before/after 是任意 jsonb，全表 ILIKE 会把它变成
// 一个慢查询入口，且搜出来的结果一半是噪音（客户的备注里本来就有"导出"两个字）。
type AuditQuery struct {
	// MineID 指定矿山；0 表示按调用者可见范围自动收窄（见 auditScope）。
	MineID     int64
	ObjectType string
	ObjectID   string
	Action     string
	// Operator 按操作人用户名模糊匹配。
	Operator   string
	From, To   time.Time
	Page, Size int
}

// AuditView 一条审计记录。
type AuditView struct {
	ID         int64           `json:"id"`
	MineID     *int64          `json:"mineId"`
	MineName   string          `json:"mineName"`
	UserID     int64           `json:"userId"`
	UserName   string          `json:"userName"`
	Source     string          `json:"source"`
	Action     string          `json:"action"`
	ObjectType string          `json:"objectType"`
	ObjectID   string          `json:"objectId"`
	Before     json.RawMessage `json:"before,omitempty"`
	After      json.RawMessage `json:"after,omitempty"`
	IP         string          `json:"ip"`
	UserAgent  string          `json:"userAgent"`
	TraceID    string          `json:"traceId"`
	CreatedAt  time.Time       `json:"createdAt"`
}

// AuditListResult 审计列表 + 筛选用的候选值。
//
// ObjectTypes / Actions 随列表一起返回，是为了让前端的筛选下拉"从数据里长出来"：
// 写死一份清单，等 M2 加了新动作就会漏，用户看到的现象是"明明有这条记录却筛不出来"。
type AuditListResult struct {
	Items       []AuditView `json:"items"`
	Total       int64       `json:"total"`
	Page        int         `json:"page"`
	Size        int         `json:"size"`
	ObjectTypes []string    `json:"objectTypes"`
	Actions     []string    `json:"actions"`
	// Scope 本次查询实际生效的可见范围：all / mines / none。
	// 前端据此提示"你看到的是平台全部记录，还是仅你所属矿山"——
	// 不提示的话，矿长会以为系统丢了别矿的记录。
	Scope   string  `json:"scope"`
	MineIDs []int64 `json:"mineIds"`
}

// ---------- 通知中心（API-018/019 / PG-05） ----------

// NotifyQuery 通知列表条件。
type NotifyQuery struct {
	UnreadOnly bool
	// Category 为空表示全部；取值 task / approval / alert / system。
	Category   string
	Page, Size int
}

// NotifyView 一条通知。
type NotifyView struct {
	ID       int64  `json:"id"`
	MineID   int64  `json:"mineId"`
	MineName string `json:"mineName"`
	Category string `json:"category"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	// LinkRoute 前端可直接 router.push 的站内路径（任务详情、成果版本等）。
	LinkRoute string     `json:"linkRoute"`
	BizType   string     `json:"bizType"`
	BizID     *int64     `json:"bizId"`
	IsRead    bool       `json:"isRead"`
	ReadAt    *time.Time `json:"readAt"`
	CreatedAt time.Time  `json:"createdAt"`
}

// NotifyListResult 通知列表。
//
// UnreadCount 是**该用户全部未读**（不受 UnreadOnly / Category 影响），
// 顶栏铃铛靠它显示角标；用"当前页有多少条未读"当角标是错的，
// 用户点开列表看到 3 条未读、角标写着 12，只会以为系统坏了。
type NotifyListResult struct {
	Items       []NotifyView `json:"items"`
	Total       int64        `json:"total"`
	UnreadCount int64        `json:"unreadCount"`
	Page        int          `json:"page"`
	Size        int          `json:"size"`
}

// ---------- 受控词表（API-020） ----------

// DictItemView 一个字典项。
type DictItemView struct {
	Code   string          `json:"code"`
	Name   string          `json:"name"`
	SortNo int             `json:"sortNo"`
	Extra  json.RawMessage `json:"extra,omitempty"`
	// Scope 取值 global / mine：矿山级覆盖项与全局项同 code 时只返回矿山级那条，
	// 但要把来源讲清楚，否则运维会以为"我改的全局值没生效"。
	Scope string `json:"scope"`
}

// DictTypeView 字典类型清单项。
type DictTypeView struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// ---------- 系统参数（API-021/022 / PG-80） ----------

// SettingView 一条系统参数。
type SettingView struct {
	Key       string          `json:"key"`
	Value     json.RawMessage `json:"value"`
	ValueType string          `json:"valueType"`
	Note      string          `json:"note"`
	// Editable 是否允许改。db.schema_version 恒为 false——
	// 改它等于告诉服务"库已经是最新版本"，服务会带着旧库结构跑起来。
	Editable  bool      `json:"editable"`
	MineID    *int64    `json:"mineId"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy"`
}

// SettingGroup 参数分组（按键前缀）。
type SettingGroup struct {
	Key   string        `json:"key"`
	Label string        `json:"label"`
	Items []SettingView `json:"items"`
}

// SettingsResult 分组后的参数 + 本次查询的矿山上下文。
type SettingsResult struct {
	Groups []SettingGroup `json:"groups"`
	// MineID 为 nil 表示看的是全局默认值。
	MineID *int64 `json:"mineId"`
}

// SettingUpdateInput 改参数入参。
type SettingUpdateInput struct {
	Key   string
	Value json.RawMessage
	// Version 乐观锁：调用方传上来的版本号，不是服务端刚查到的那个。
	Version int
	// MineID > 0 时改该矿山的覆盖值（不存在则新建），0 改全局默认值。
	MineID int64
}
