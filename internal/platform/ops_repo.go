// M7-2 平台运维四件套的数据访问层。
//
// 三个必须写清楚的前提：
//   - sys_audit_log 是**分区表**（按 created_at 季度分区，0001 建、0008 维护）。
//     查询必须带 created_at 范围才能分区裁剪；不带范围的全表检索会扫遍所有分区，
//     设计预估 1000 万行，那就是一次几十秒的等待。
//   - sys_notification / sys_setting / sys_dict_item 都是**可带 mine_id** 的混合表：
//     mine_id IS NULL 表示全局（字典的公共词条、参数的默认值）。
//     读取一律"全局 + 当前矿山"，写入只写矿山级覆盖，不动全局默认值。
//   - 审计表的 tenant_id 列**至今没人写过**（M1~M6 各处 Audit 调用都没带），
//     一期单租户部署靠 mine_id + 角色收窄隔离。多租户前必须回填，否则跨租户能互相看。
//     这是已知缺口，写在注释里而不是假装它不存在。
package platform

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"
)

// auditScope 审计可见范围（由服务层算好，仓储只负责翻译成 SQL）。
type auditScope struct {
	// all 为 true 表示可看全租户，含 mine_id IS NULL 的平台级记录。
	all bool
	// mineIDs 非管理员时可见的矿山集合；为空表示只能看到空结果。
	mineIDs []int64
}

// opsRepo 运维四件套仓储接口（不导出）。
type opsRepo interface {
	ListAudit(ctx context.Context, sc auditScope, q AuditQuery) ([]AuditView, int64, error)
	AuditFacets(ctx context.Context, sc auditScope, q AuditQuery) (objectTypes, actions []string, err error)
	WriteAudit(ctx context.Context, mineID, userID int64, userName, action, objectType, objectID string,
		after map[string]any) error

	ListNotifications(ctx context.Context, userID int64, q NotifyQuery) ([]NotifyView, int64, error)
	UnreadCount(ctx context.Context, userID int64) (int64, error)
	MarkNotifyRead(ctx context.Context, userID, notifyID int64) (bool, error)
	MarkAllNotifyRead(ctx context.Context, userID int64) (int64, error)

	ListDictTypes(ctx context.Context, mineID int64) ([]DictTypeView, error)
	ListDictItems(ctx context.Context, mineID int64, dictType string) ([]DictItemView, error)

	ListSettings(ctx context.Context, mineID int64) ([]SettingView, error)
	SettingByKey(ctx context.Context, mineID int64, key string) (*SettingView, error)
	UpdateSetting(ctx context.Context, mineID int64, key string, value []byte, version int, operatorID int64) (int64, error)
	InsertMineSetting(ctx context.Context, mineID int64, key, valueType string, value []byte, note string, operatorID int64) error

	// SchemaVersion 库里**真实**的迁移版本（读 schema_migrations，不是读 sys_setting）。
	// sys_setting 里的 db.schema_version 是 0009 种下的死副本，之后每版迁移都不会去改它，
	// 参数页直接展示那行等于告诉运维"库还停在 9"。
	SchemaVersion(ctx context.Context) (uint, error)

	UserNameByID(ctx context.Context, userID int64) string
	// MineIDsOfUser 用户被授权的矿山 ID（审计可见范围用）。
	MineIDsOfUser(ctx context.Context, userID int64) ([]int64, error)
}

type gormOpsRepo struct{ db *gorm.DB }

// NewOpsRepo 构造运维仓储。跨模块可见（cmd 层装配用）。
func NewOpsRepo(db *gorm.DB) opsRepo { return &gormOpsRepo{db: db} }

// ---------- 审计 ----------

// auditCond 把可见范围与筛选条件翻译成 WHERE 片段。
//
// 占位符一律参数化：审计的筛选值里有用户输入的模糊串（操作人、对象号），
// 拼字符串就是注入入口，且这类表只追加不修订，被注入一次改不回来。
func auditCond(sc auditScope, q AuditQuery) (string, []any) {
	conds := []string{"a.created_at >= ?", "a.created_at < ?"}
	args := []any{q.From, q.To}

	if sc.all {
		if q.MineID > 0 {
			conds = append(conds, "a.mine_id = ?")
			args = append(args, q.MineID)
		}
		// 不指定矿山 = 全租户，含平台级（mine_id IS NULL）。
	} else if q.MineID > 0 {
		// 服务层已校验该矿在可见集合内。
		conds = append(conds, "a.mine_id = ?")
		args = append(args, q.MineID)
	} else if len(sc.mineIDs) > 0 {
		conds = append(conds, "a.mine_id IN ("+placeholders(len(sc.mineIDs))+")")
		for _, id := range sc.mineIDs {
			args = append(args, id)
		}
	} else {
		// 没有任何可见矿山：返回空集而不是报错。
		// 报错会让"新同事还没被授权"变成一个刺眼的红条，而它其实是正常状态。
		conds = append(conds, "false")
	}

	if q.ObjectType != "" {
		conds = append(conds, "a.object_type = ?")
		args = append(args, q.ObjectType)
	}
	if q.ObjectID != "" {
		conds = append(conds, "a.object_id = ?")
		args = append(args, q.ObjectID)
	}
	if q.Action != "" {
		// 动作按前缀匹配：action 是"域.动作"格式（user.create / reserve_version.publish），
		// 用户在下拉里选的是整条，但手输时常常只记得"user"这一段。
		conds = append(conds, "a.action LIKE ?")
		args = append(args, q.Action+"%")
	}
	if q.Operator != "" {
		conds = append(conds, "a.user_name ILIKE ?")
		args = append(args, "%"+q.Operator+"%")
	}
	return strings.Join(conds, " AND "), args
}

func placeholders(n int) string {
	if n <= 0 {
		return "NULL"
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func (r *gormOpsRepo) ListAudit(ctx context.Context, sc auditScope, q AuditQuery) ([]AuditView, int64, error) {
	where, args := auditCond(sc, q)

	// 总数封顶 10000：审计表 1000 万行，精确 count(*) 在宽时间窗下要扫全部分区。
	// 客户端要的不是"一共 8723412 条"，而是"还能不能往下翻"。
	var total int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT count(*) FROM (SELECT 1 FROM sys_audit_log a WHERE `+where+` LIMIT 10001) t`,
		args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}

	// jsonb 列一律先扫成 string 再转 json.RawMessage：
	// database/sql 不认 `*json.RawMessage` 作为 Scan 目标，直接扫会报
	// "unsupported Scan, storing driver.Value type string into type *json.RawMessage"，
	// 整条查询 500——而这个错只在"这批记录里恰好有值"时触发，空表测不出来。
	type row struct {
		ID         int64     `gorm:"column:id"`
		MineID     *int64    `gorm:"column:mine_id"`
		MineName   string    `gorm:"column:mine_name"`
		UserID     int64     `gorm:"column:user_id"`
		UserName   string    `gorm:"column:user_name"`
		Source     string    `gorm:"column:source"`
		Action     string    `gorm:"column:action"`
		ObjectType string    `gorm:"column:object_type"`
		ObjectID   string    `gorm:"column:object_id"`
		Before     string    `gorm:"column:before"`
		After      string    `gorm:"column:after"`
		IP         string    `gorm:"column:ip"`
		UserAgent  string    `gorm:"column:user_agent"`
		TraceID    string    `gorm:"column:trace_id"`
		CreatedAt  time.Time `gorm:"column:created_at"`
	}
	raw := make([]row, 0, q.Size)
	// 排序必须带 id 兜底：同一毫秒内可能写入多条（批量授权），只按 created_at 排
	// 会让翻页时同一条记录出现两次、另一条消失。
	err := r.db.WithContext(ctx).Raw(`
		SELECT a.id,
		       a.mine_id,
		       COALESCE(m.name, '')                        AS mine_name,
		       a.user_id,
		       a.user_name,
		       a.source,
		       a.action,
		       a.object_type,
		       COALESCE(a.object_id, '')                   AS object_id,
		       COALESCE(a.before_value::text, '')          AS before,
		       COALESCE(a.after_value::text, '')           AS after,
		       COALESCE(host(a.ip), '')                    AS ip,
		       COALESCE(a.user_agent, '')                  AS user_agent,
		       COALESCE(a.trace_id, '')                    AS trace_id,
		       a.created_at
		FROM sys_audit_log a
		LEFT JOIN sys_mine m ON m.id = a.mine_id
		WHERE `+where+`
		ORDER BY a.created_at DESC, a.id DESC
		LIMIT ? OFFSET ?`,
		append(args, q.Size, (q.Page-1)*q.Size)...).Scan(&raw).Error
	if err != nil {
		return nil, 0, err
	}

	out := make([]AuditView, 0, len(raw))
	for _, it := range raw {
		out = append(out, AuditView{
			ID: it.ID, MineID: it.MineID, MineName: it.MineName,
			UserID: it.UserID, UserName: it.UserName, Source: it.Source,
			Action: it.Action, ObjectType: it.ObjectType, ObjectID: it.ObjectID,
			Before: rawJSON(it.Before), After: rawJSON(it.After),
			IP: it.IP, UserAgent: it.UserAgent, TraceID: it.TraceID,
			CreatedAt: it.CreatedAt,
		})
	}
	return out, total, nil
}

// rawJSON 空串 → nil，其余转成 json.RawMessage。
// 空串必须给 nil 而不是 `""`：前端 JSON.parse(”) 会抛错，而 `null` 它认得。
func rawJSON(s string) json.RawMessage {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return json.RawMessage(s)
}

func (r *gormOpsRepo) AuditFacets(ctx context.Context, sc auditScope, q AuditQuery) ([]string, []string, error) {
	where, args := auditCond(sc, q)

	var types []string
	if err := r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT a.object_type FROM sys_audit_log a WHERE `+where+
			` ORDER BY 1 LIMIT 100`, args...).Scan(&types).Error; err != nil {
		return nil, nil, err
	}
	var actions []string
	if err := r.db.WithContext(ctx).Raw(
		`SELECT DISTINCT a.action FROM sys_audit_log a WHERE `+where+
			` ORDER BY 1 LIMIT 200`, args...).Scan(&actions).Error; err != nil {
		return nil, nil, err
	}
	return types, actions, nil
}

func (r *gormOpsRepo) WriteAudit(ctx context.Context, mineID, userID int64, userName, action, objectType, objectID string,
	after map[string]any) error {
	if userID <= 0 {
		return nil
	}
	var mine any
	if mineID > 0 {
		mine = mineID
	}
	return r.db.WithContext(ctx).Exec(`
		INSERT INTO sys_audit_log
		(mine_id, user_id, user_name, source, action, object_type, object_id, after_value)
		VALUES (?, ?, ?, 'web', ?, ?, ?, ?::jsonb)`,
		mine, userID, userName, action, objectType, objectID, jsonText(after)).Error
}

// ---------- 通知 ----------

func (r *gormOpsRepo) ListNotifications(ctx context.Context, userID int64, q NotifyQuery) ([]NotifyView, int64, error) {
	conds := []string{"n.user_id = ?"}
	args := []any{userID}
	if q.UnreadOnly {
		conds = append(conds, "NOT n.is_read")
	}
	if q.Category != "" {
		conds = append(conds, "n.category = ?")
		args = append(args, q.Category)
	}
	where := strings.Join(conds, " AND ")

	var total int64
	if err := r.db.WithContext(ctx).Raw(
		`SELECT count(*) FROM sys_notification n WHERE `+where, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}

	out := make([]NotifyView, 0, q.Size)
	err := r.db.WithContext(ctx).Raw(`
		SELECT n.id, n.mine_id, COALESCE(m.name, '') AS mine_name, n.category,
		       n.title, COALESCE(n.body, '') AS body, COALESCE(n.link_route, '') AS link_route,
		       COALESCE(n.biz_type, '') AS biz_type, n.biz_id, n.is_read, n.read_at, n.created_at
		FROM sys_notification n
		LEFT JOIN sys_mine m ON m.id = n.mine_id
		WHERE `+where+`
		ORDER BY n.is_read, n.created_at DESC, n.id DESC
		LIMIT ? OFFSET ?`,
		append(args, q.Size, (q.Page-1)*q.Size)...).Scan(&out).Error
	if err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func (r *gormOpsRepo) UnreadCount(ctx context.Context, userID int64) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Raw(
		`SELECT count(*) FROM sys_notification WHERE user_id = ? AND NOT is_read`, userID).Scan(&n).Error
	return n, err
}

// MarkNotifyRead 标记单条已读。返回 false 表示这条不属于该用户（或不存在）。
//
// WHERE 里必须带 user_id：只按 id 更新等于"任何人可以标记任何人的通知已读"，
// 而通知内容包含"某某的储量方案已审批"这种信息，被人提前消掉就是掩盖。
func (r *gormOpsRepo) MarkNotifyRead(ctx context.Context, userID, notifyID int64) (bool, error) {
	res := r.db.WithContext(ctx).Exec(
		`UPDATE sys_notification SET is_read = true, read_at = now()
		 WHERE id = ? AND user_id = ? AND NOT is_read`, notifyID, userID)
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected > 0 {
		return true, nil
	}
	// 0 行有两种可能：已经读过了（幂等，算成功）或不是你的（算失败）。
	// 区分它们只需再查一次 is_read，比让前端猜强。
	var read bool
	if err := r.db.WithContext(ctx).Raw(
		`SELECT is_read FROM sys_notification WHERE id = ? AND user_id = ?`,
		notifyID, userID).Scan(&read).Error; err != nil {
		return false, err
	}
	return read, nil
}

func (r *gormOpsRepo) MarkAllNotifyRead(ctx context.Context, userID int64) (int64, error) {
	res := r.db.WithContext(ctx).Exec(
		`UPDATE sys_notification SET is_read = true, read_at = now()
		 WHERE user_id = ? AND NOT is_read`, userID)
	return res.RowsAffected, res.Error
}

// ---------- 字典 ----------

func (r *gormOpsRepo) ListDictTypes(ctx context.Context, mineID int64) ([]DictTypeView, error) {
	out := make([]DictTypeView, 0, 16)
	err := r.db.WithContext(ctx).Raw(`
		SELECT dict_type AS type, count(*) AS count
		FROM sys_dict_item
		WHERE deleted_at IS NULL AND is_active AND (mine_id IS NULL OR mine_id = ?)
		GROUP BY dict_type ORDER BY dict_type`, mineID).Scan(&out).Error
	return out, err
}

func (r *gormOpsRepo) ListDictItems(ctx context.Context, mineID int64, dictType string) ([]DictItemView, error) {
	type row struct {
		Code   string `gorm:"column:code"`
		Name   string `gorm:"column:name"`
		SortNo int    `gorm:"column:sort_no"`
		Extra  string `gorm:"column:extra"`
		MineID *int64 `gorm:"column:mine_id"`
	}
	raw := make([]row, 0, 32)
	err := r.db.WithContext(ctx).Raw(`
		SELECT code, name, sort_no, COALESCE(extra::text, '') AS extra, mine_id
		FROM sys_dict_item
		WHERE dict_type = ? AND deleted_at IS NULL AND is_active
		  AND (mine_id IS NULL OR mine_id = ?)
		ORDER BY sort_no, code`, dictType, mineID).Scan(&raw).Error
	if err != nil {
		return nil, err
	}

	// 矿山级覆盖全局：同一 code 两行时只留矿山那条。
	// 先按 code 归并再排序，而不是让 SQL 的 ORDER BY 决定——SQL 的排序是
	// (sort_no, code)，两条同 code 记录谁先谁后取决于执行计划。
	merged := make(map[string]DictItemView, len(raw))
	order := make([]string, 0, len(raw))
	for _, it := range raw {
		scope := "global"
		if it.MineID != nil {
			scope = "mine"
		}
		prev, seen := merged[it.Code]
		// 矿山级已存在时，全局值不再覆盖它（一条矿山级就够，多出来的只会让人困惑）。
		if seen && prev.Scope == "mine" && scope == "global" {
			continue
		}
		if !seen {
			order = append(order, it.Code)
		}
		merged[it.Code] = DictItemView{
			Code: it.Code, Name: it.Name, SortNo: it.SortNo, Extra: rawJSON(it.Extra), Scope: scope,
		}
	}
	out := make([]DictItemView, 0, len(order))
	for _, code := range order {
		out = append(out, merged[code])
	}
	return out, nil
}

// ---------- 系统参数 ----------

func (r *gormOpsRepo) ListSettings(ctx context.Context, mineID int64) ([]SettingView, error) {
	type row struct {
		Key       string    `gorm:"column:key"`
		Value     string    `gorm:"column:value"`
		ValueType string    `gorm:"column:value_type"`
		Note      string    `gorm:"column:note"`
		MineID    *int64    `gorm:"column:mine_id"`
		Version   int       `gorm:"column:version"`
		UpdatedAt time.Time `gorm:"column:updated_at"`
		UpdatedBy string    `gorm:"column:updated_by_name"`
	}
	raw := make([]row, 0, 40)
	err := r.db.WithContext(ctx).Raw(`
		SELECT s.key, s.value::text AS value, s.value_type, COALESCE(s.note, '') AS note,
		       s.mine_id, s.version, s.updated_at,
		       COALESCE(u.username, '') AS updated_by_name
		FROM sys_setting s
		LEFT JOIN sys_user u ON u.id = s.updated_by
		WHERE s.mine_id IS NULL OR s.mine_id = ?
		ORDER BY s.key`, mineID).Scan(&raw).Error
	if err != nil {
		return nil, err
	}

	merged := make(map[string]SettingView, len(raw))
	order := make([]string, 0, len(raw))
	for _, it := range raw {
		if prev, ok := merged[it.Key]; ok && prev.MineID != nil && it.MineID == nil {
			continue // 已有矿山级，全局值不覆盖它
		}
		if _, ok := merged[it.Key]; !ok {
			order = append(order, it.Key)
		}
		merged[it.Key] = SettingView{
			Key: it.Key, Value: rawJSON(it.Value), ValueType: it.ValueType, Note: it.Note,
			Editable: keyEditable(it.Key), MineID: it.MineID, Version: it.Version,
			UpdatedAt: it.UpdatedAt, UpdatedBy: it.UpdatedBy,
		}
	}
	out := make([]SettingView, 0, len(order))
	for _, k := range order {
		out = append(out, merged[k])
	}
	return out, nil
}

// SchemaVersion 库里真实的迁移版本。读 schema_migrations 而不是 sys_setting：
// 后者那行是 0009 种下的死副本，之后每版迁移都不去改它，照它展示等于
// 告诉运维"库还停在 9"，而实际已经 28 了。
func (r *gormOpsRepo) SchemaVersion(ctx context.Context) (uint, error) {
	var rows []struct {
		Version uint `gorm:"column:version"`
	}
	if err := r.db.WithContext(ctx).Raw(`SELECT version FROM schema_migrations LIMIT 1`).Scan(&rows).Error; err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil // 没迁移过：0 表示"空库"，与 MigrateVersion 口径一致
	}
	return rows[0].Version, nil
}

func (r *gormOpsRepo) SettingByKey(ctx context.Context, mineID int64, key string) (*SettingView, error) {
	list, err := r.ListSettings(ctx, mineID)
	if err != nil {
		return nil, err
	}
	for _, s := range list {
		if s.Key == key {
			v := s
			return &v, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *gormOpsRepo) UpdateSetting(ctx context.Context, mineID int64, key string, value []byte, version int, operatorID int64) (int64, error) {
	res := r.db.WithContext(ctx).Exec(`
		UPDATE sys_setting
		SET value = ?::jsonb, updated_at = now(), updated_by = ?, version = version + 1
		WHERE key = ? AND COALESCE(mine_id, 0) = ? AND version = ?`,
		string(value), operatorID, key, mineID, version)
	return res.RowsAffected, res.Error
}

func (r *gormOpsRepo) InsertMineSetting(ctx context.Context, mineID int64, key, valueType string, value []byte, note string, operatorID int64) error {
	return r.db.WithContext(ctx).Exec(`
		INSERT INTO sys_setting (mine_id, key, value, value_type, note, updated_by, version)
		VALUES (?, ?, ?::jsonb, ?, ?, ?, 1)`,
		mineID, key, string(value), valueType, note, operatorID).Error
}

func (r *gormOpsRepo) UserNameByID(ctx context.Context, userID int64) string {
	if userID <= 0 {
		return ""
	}
	var name string
	if err := r.db.WithContext(ctx).Raw(
		`SELECT username FROM sys_user WHERE id = ?`, userID).Scan(&name).Error; err != nil {
		return ""
	}
	return name
}

func (r *gormOpsRepo) MineIDsOfUser(ctx context.Context, userID int64) ([]int64, error) {
	out := make([]int64, 0, 4)
	// 与 RequireMine / CanAccessMine 同一判据（scope_type='mine' AND scope_id）：
	// 可见范围若与"能进哪个矿"用了两套算法，迟早出现"进得去但看不到审计"的怪事。
	err := r.db.WithContext(ctx).Raw(`
		SELECT DISTINCT scope_id FROM sys_mine_member
		WHERE user_id = ? AND scope_type = 'mine' AND is_active AND deleted_at IS NULL
		ORDER BY scope_id`, userID).Scan(&out).Error
	return out, err
}
