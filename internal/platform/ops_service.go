// M7-2 平台运维四件套的服务层：审计检索、通知、字典、系统参数。
//
// 这一层的价值不在"转发仓储调用"，而在四条规则：
//   - 审计的可见范围必须由**权限码**推导，不能由前端传的 mineId 决定；
//   - 参数里有几个键改了会让系统起不来，必须拦住；
//   - 乐观锁的版本号必须用调用方传上来的那个（否则等于没锁）；
//   - 改参数要留痕，且留痕本身不能再触发一次参数校验。
package platform

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// 审计检索的时间窗与翻页上限。
//
// 为什么要有上限：审计表按 created_at 季度分区，设计预估 1000 万行。
// 不限时间 = 扫遍所有分区；不限翻页深度 = 第 500 页要做 1 万行 OFFSET 排序。
// 两者叠加就是"点一下等半分钟"，而人其实只关心最近几天。
const (
	auditDefaultDays = 7
	auditMaxDays     = 366
	// auditMaxWindow 允许翻到的最大行数（10000 / 20 页）。
	// 超过它不报错，而是截断总数（前端显示"1 万+"并禁用下一页）——
	// 报错会让"我想看全部审计"这件事变成不可能，而那恰恰是审计最该支持的诉求。
	auditMaxWindow = 10000
)

// settingGroupLabels 参数分组的中文名。
//
// 未知前缀回落到前缀本身而不是"其他"：把所有新前缀都塞进"其他"，
// 下次加一组参数时，界面上会出现一大坨互相无关的键值对。
var settingGroupLabels = map[string]string{
	"db": "数据库", "app": "应用", "sys": "系统",
	"geo": "地质数据", "reserve": "储量估算", "surface": "表面模型",
	"survey": "井下测量", "output": "成图出表", "check": "检查项",
}

// settingGroupOrder 分组展示顺序（与导航里的模块顺序一致）。
var settingGroupOrder = []string{"db", "app", "sys", "geo", "reserve", "surface", "survey", "output", "check"}

// dictTypeLabels 字典类型的中文名。查不到时回落 type 本身。
var dictTypeLabels = map[string]string{
	"lithology":          "岩性",
	"hole_type":          "孔别",
	"element":            "元素",
	"section_type":       "断面类型",
	"support_type":       "支护类型",
	"check_item":         "检查项",
	"crs_template":       "坐标系模板",
	"vdatum_template":    "高程基准模板",
	"layer_template":     "图层模板",
	"tunnel_type":        "巷道类型",
	"sample_type":        "样品类型",
	"quality_check_type": "质检类型",
}

// readOnlySettings 由构建或迁移维护、不允许在界面上改的键。
//
//   - db.schema_version：改它等于告诉服务"库已经是最新版本"，服务会带着旧库结构启动，
//     然后在第一个查询上崩掉，而现场看到的现象是"升级后打不开"；
//   - app.version：报告依据页要打印它，必须与二进制一致，改了会出现
//     "报告写着 1.0.0、程序是 1.2.0"这种无法自证的情况。
var readOnlySettings = map[string]string{
	"db.schema_version": "数据库迁移版本由迁移工具维护，改这里会让服务带着旧库结构启动",
	"app.version":       "应用版本号随构建生成，改了会与程序实际版本不一致",
}

func keyEditable(key string) bool {
	_, ro := readOnlySettings[key]
	return !ro
}

// OpsService 平台运维服务。跨模块可见。
type OpsService interface {
	ListAudit(ctx context.Context, caller *AuthUser, q AuditQuery) (*AuditListResult, error)
	ListNotifications(ctx context.Context, caller *AuthUser, q NotifyQuery) (*NotifyListResult, error)
	MarkNotificationRead(ctx context.Context, caller *AuthUser, id int64) error
	MarkAllNotificationsRead(ctx context.Context, caller *AuthUser) (int64, error)
	DictTypes(ctx context.Context, mineID int64) ([]DictTypeView, error)
	DictItems(ctx context.Context, mineID int64, dictType string) ([]DictItemView, error)
	Settings(ctx context.Context, mineID int64) (*SettingsResult, error)
	UpdateSetting(ctx context.Context, caller *AuthUser, in SettingUpdateInput) (*SettingView, error)
}

type opsService struct{ repo opsRepo }

// NewOpsService 构造运维服务。
func NewOpsService(repo opsRepo) OpsService { return &opsService{repo: repo} }

// ---------- 审计 ----------

func (s *opsService) ListAudit(ctx context.Context, caller *AuthUser, q AuditQuery) (*AuditListResult, error) {
	if caller == nil {
		return nil, errs.New(errs.CodeUnauthenticated, "未登录")
	}

	from, to, err := normalizeAuditWindow(q.From, q.To)
	if err != nil {
		return nil, err
	}
	q.From, q.To = from, to
	q.Page, q.Size = normalizePage(q.Page, q.Size)

	if int64(q.Page)*int64(q.Size) > auditMaxWindow {
		return nil, errs.New(errs.CodeBadParam,
			"审计结果只支持翻到前 1 万条，请收窄时间范围或补充筛选条件后再翻页")
	}

	sc, err := s.auditScopeFor(ctx, caller, q.MineID)
	if err != nil {
		return nil, err
	}

	items, total, err := s.repo.ListAudit(ctx, sc, q)
	if err != nil {
		return nil, asInternal(err)
	}
	types, actions, err := s.repo.AuditFacets(ctx, sc, q)
	if err != nil {
		return nil, asInternal(err)
	}
	if items == nil {
		items = []AuditView{}
	}

	scopeName := "none"
	switch {
	case sc.all:
		scopeName = "all"
	case len(sc.mineIDs) > 0:
		scopeName = "mines"
	}
	if total > auditMaxWindow {
		total = auditMaxWindow
	}

	return &AuditListResult{
		Items: items, Total: total, Page: q.Page, Size: q.Size,
		ObjectTypes: nonNilStrings(types), Actions: nonNilStrings(actions),
		Scope: scopeName, MineIDs: nonNilIDs(sc.mineIDs),
	}, nil
}

// auditScopeFor 计算可见范围。
//
// 判据是 `platform:user:update` 而不是角色编码 R-ADM：权限码是唯一真相
// （设计 10.4.1「服务端以 DB 展开结果为准」）。能改账号的人本来就该能审计——
// 反过来，"能改账号却查不到改账号的记录"才是失控。
//
// 非管理员传了不在自己授权范围内的矿山 → 直接 403，不静默忽略：
// 静默换成"你所有矿"会让用户以为筛选生效了，实际在看别处的数。
func (s *opsService) auditScopeFor(ctx context.Context, caller *AuthUser, mineID int64) (auditScope, error) {
	if caller.HasPerm("platform:user:update") {
		return auditScope{all: true}, nil
	}
	ids, err := s.repo.MineIDsOfUser(ctx, caller.UserID)
	if err != nil {
		return auditScope{}, asInternal(err)
	}
	if mineID > 0 {
		for _, id := range ids {
			if id == mineID {
				return auditScope{mineIDs: []int64{mineID}}, nil
			}
		}
		return auditScope{}, errs.New(errs.CodeForbidden, "无权查看该矿山的审计记录")
	}
	return auditScope{mineIDs: ids}, nil
}

// normalizeAuditWindow 时间窗：缺省最近 7 天，最长 366 天，结束时间不早于开始。
func normalizeAuditWindow(from, to time.Time) (time.Time, time.Time, error) {
	now := time.Now()
	if to.IsZero() {
		// 多给 1 秒余量。审计记录的 created_at 来自**数据库**的 now()，
		// 这里的 to 来自**应用进程**的 time.Now()——两个时钟源差几毫秒，
		// 就会把"刚刚写进去的那条"切在窗口外。表现是用户刚改完参数去审计页
		// 查不到自己的操作，而这恰恰是审计最该可靠的地方。
		// 未来 1 秒不可能有记录，多给不会多查出东西。
		to = now.Add(time.Second)
	}
	if from.IsZero() {
		from = to.AddDate(0, 0, -auditDefaultDays)
	}
	if !from.Before(to) {
		return from, to, errs.New(errs.CodeBadParam, "开始时间必须早于结束时间")
	}
	if to.Sub(from) > auditMaxDays*24*time.Hour {
		return from, to, errs.New(errs.CodeBadParam,
			"审计检索时间范围不能超过 366 天，请分段查询")
	}
	return from, to, nil
}

// normalizePage 分页默认值与上限（沿用全库约定：size 上限 200）。
func normalizePage(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size <= 0 {
		size = 20
	}
	if size > 200 {
		size = 200
	}
	return page, size
}

// ---------- 通知 ----------

func (s *opsService) ListNotifications(ctx context.Context, caller *AuthUser, q NotifyQuery) (*NotifyListResult, error) {
	if caller == nil {
		return nil, errs.New(errs.CodeUnauthenticated, "未登录")
	}
	q.Page, q.Size = normalizePage(q.Page, q.Size)

	items, total, err := s.repo.ListNotifications(ctx, caller.UserID, q)
	if err != nil {
		return nil, asInternal(err)
	}
	// 未读数单独查一次：它不受 unreadOnly / category 影响，
	// 与"当前筛选结果里有多少未读"是两个数。
	unread, err := s.repo.UnreadCount(ctx, caller.UserID)
	if err != nil {
		return nil, asInternal(err)
	}
	if items == nil {
		items = []NotifyView{}
	}
	return &NotifyListResult{
		Items: items, Total: total, UnreadCount: unread, Page: q.Page, Size: q.Size,
	}, nil
}

func (s *opsService) MarkNotificationRead(ctx context.Context, caller *AuthUser, id int64) error {
	if caller == nil {
		return errs.New(errs.CodeUnauthenticated, "未登录")
	}
	if id <= 0 {
		return errs.New(errs.CodeBadParam, "通知标识无效")
	}
	ok, err := s.repo.MarkNotifyRead(ctx, caller.UserID, id)
	if err != nil {
		return asInternal(err)
	}
	if !ok {
		// 给 10001/400 而不是 404：前端拿到它该刷新列表（可能是别人的通知，
		// 也可能是已经被清掉了），跳错误页没有意义。
		return errs.New(errs.CodeBadParam, "通知不存在或不属于当前用户")
	}
	return nil
}

func (s *opsService) MarkAllNotificationsRead(ctx context.Context, caller *AuthUser) (int64, error) {
	if caller == nil {
		return 0, errs.New(errs.CodeUnauthenticated, "未登录")
	}
	n, err := s.repo.MarkAllNotifyRead(ctx, caller.UserID)
	if err != nil {
		return 0, asInternal(err)
	}
	return n, nil
}

// ---------- 字典 ----------

func (s *opsService) DictTypes(ctx context.Context, mineID int64) ([]DictTypeView, error) {
	types, err := s.repo.ListDictTypes(ctx, mineID)
	if err != nil {
		return nil, asInternal(err)
	}
	for i := range types {
		if label, ok := dictTypeLabels[types[i].Type]; ok {
			types[i].Name = label
		} else {
			types[i].Name = types[i].Type
		}
	}
	return types, nil
}

func (s *opsService) DictItems(ctx context.Context, mineID int64, dictType string) ([]DictItemView, error) {
	dictType = strings.TrimSpace(dictType)
	if dictType == "" {
		return nil, errs.New(errs.CodeBadParam, "字典类型不能为空")
	}
	items, err := s.repo.ListDictItems(ctx, mineID, dictType)
	if err != nil {
		return nil, asInternal(err)
	}
	if items == nil {
		items = []DictItemView{}
	}
	return items, nil
}

// ---------- 系统参数 ----------

func (s *opsService) Settings(ctx context.Context, mineID int64) (*SettingsResult, error) {
	list, err := s.repo.ListSettings(ctx, mineID)
	if err != nil {
		return nil, asInternal(err)
	}

	// db.schema_version 用库里真实的迁移版本覆盖。
	//
	// sys_setting 那一行是 0009 种下的死副本（值 "9"），之后每一版迁移都不会去改它，
	// 于是参数页会一直显示 9、而 /healthz 显示 28。参数页恰恰是运维判断"这套库配不配
	// 得上这个二进制"的入口，展示一个永远不动的数字比不展示更糟。
	//
	// 覆盖失败不报错：读不到 schema_migrations 时其它参数仍然是可用的，
	// 为了一个展示值把整页打回 500 不划算（真实版本 /healthz 一直有）。
	if v, verr := s.repo.SchemaVersion(ctx); verr == nil {
		for i := range list {
			if list[i].Key != "db.schema_version" {
				continue
			}
			list[i].Value = json.RawMessage(strconv.FormatUint(uint64(v), 10))
			list[i].Note = "实际迁移版本（实时读 schema_migrations；表内种子值仅为占位）"
		}
	}

	buckets := make(map[string][]SettingView, len(settingGroupOrder))
	for _, it := range list {
		g := groupOf(it.Key)
		buckets[g] = append(buckets[g], it)
	}
	groups := make([]SettingGroup, 0, len(buckets))
	seen := map[string]bool{}
	for _, g := range settingGroupOrder {
		if len(buckets[g]) == 0 {
			continue
		}
		seen[g] = true
		groups = append(groups, SettingGroup{Key: g, Label: groupLabel(g), Items: buckets[g]})
	}
	// 顺序表里没有的前缀（后来加的参数）排在后面，按字母序，不丢。
	rest := make([]string, 0, len(buckets))
	for g := range buckets {
		if !seen[g] {
			rest = append(rest, g)
		}
	}
	sort.Strings(rest)
	for _, g := range rest {
		groups = append(groups, SettingGroup{Key: g, Label: groupLabel(g), Items: buckets[g]})
	}

	var mid *int64
	if mineID > 0 {
		mid = &mineID
	}
	return &SettingsResult{Groups: groups, MineID: mid}, nil
}

func groupOf(key string) string {
	if i := strings.IndexByte(key, '.'); i > 0 {
		return key[:i]
	}
	return "其他"
}

func groupLabel(g string) string {
	if label, ok := settingGroupLabels[g]; ok {
		return label
	}
	if g == "其他" {
		return "其他"
	}
	return g
}

func (s *opsService) UpdateSetting(ctx context.Context, caller *AuthUser, in SettingUpdateInput) (*SettingView, error) {
	if caller == nil {
		return nil, errs.New(errs.CodeUnauthenticated, "未登录")
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		return nil, errs.New(errs.CodeBadParam, "参数键不能为空")
	}
	if msg, ro := readOnlySettings[key]; ro {
		return nil, errs.New(errs.CodeBadParam, "该参数不可修改："+msg)
	}

	cur, err := s.repo.SettingByKey(ctx, in.MineID, key)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errs.New(errs.CodeBadParam, "参数不存在："+key)
		}
		return nil, asInternal(err)
	}

	value, err := normalizeSettingValue(cur.ValueType, in.Value)
	if err != nil {
		return nil, err
	}

	// 两种写入路径，判据是"矿山级覆盖是否已存在"，不是"用户有没有传 mineId"：
	//   - 已存在 → UPDATE，带乐观锁；
	//   - 不存在 → INSERT 一条矿山级覆盖，**首次覆盖没有版本可锁**，
	//     此时 in.Version 无意义（前端拿到的是全局那条的版本号）。
	// 若反过来按 mineId 判，全局参数（mineId=0）的首次写入会走 INSERT 分支，
	// 撞 uq_sys_setting 变成 23505，用户看到的是 500。
	if in.MineID > 0 && cur.MineID == nil {
		if err := s.repo.InsertMineSetting(ctx, in.MineID, key, cur.ValueType, value, cur.Note, caller.UserID); err != nil {
			return nil, asInternal(err)
		}
	} else {
		if in.Version <= 0 {
			return nil, errs.New(errs.CodeBadParam,
				"修改参数必须带上当前版本号 version（乐观锁）：请刷新后重试")
		}
		n, err := s.repo.UpdateSetting(ctx, in.MineID, key, value, in.Version, caller.UserID)
		if err != nil {
			return nil, asInternal(err)
		}
		if n == 0 {
			// 版本号对不上 = 别人刚改过。用传上来的版本号比较，而不是服务端刚查到的那个：
			// 用后者永远命中，等于没有锁，两个管理员同时改会静默覆盖。
			return nil, errs.New(errs.CodeStateConflict,
				"参数已被他人修改，请刷新后重新修改")
		}
	}

	var mid any
	if in.MineID > 0 {
		mid = in.MineID
	}
	_ = s.repo.WriteAudit(ctx, in.MineID, caller.UserID, caller.Username,
		"setting.update", "sys_setting", key,
		map[string]any{
			"key": key, "mineId": mid,
			"before": rawToAny(cur.Value), "after": rawToAny(value),
		})

	// 回读一次：前端拿它就地更新版本号，省掉一次列表刷新（也就省掉一次
	// "刷新后选中项丢了"的经典事故）。
	updated, err := s.repo.SettingByKey(ctx, in.MineID, key)
	if err != nil {
		return nil, asInternal(err)
	}
	return updated, nil
}

// normalizeSettingValue 按 value_type 校验并规范化参数值。
//
// 为什么要校验而不是"存进去再说"：这些值下一步会被 reserve/survey 直接拿去算
// 阈值（如 survey.slopeMaxPercent 用于腰线坡度告警）。存成字符串 "15" 后
// `value #>> '{}'` 取出来仍是 "15"，转 float 失败就回落默认值——
// 于是运维以为把阈值调到了 30，实际系统一直在用 15，而且没有任何提示。
func normalizeSettingValue(valueType string, raw json.RawMessage) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, errs.New(errs.CodeBadParam, "参数值不能为空")
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, errs.New(errs.CodeBadParam, "参数值不是合法的 JSON").Wrap(err)
	}
	switch valueType {
	case "number":
		if _, ok := v.(float64); !ok {
			return nil, errs.New(errs.CodeBadParam, "该参数是数值类型，请填数字（不要加引号）")
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return nil, errs.New(errs.CodeBadParam, "该参数是布尔类型，只能填 true 或 false")
		}
	case "string":
		if _, ok := v.(string); !ok {
			return nil, errs.New(errs.CodeBadParam, "该参数是文本类型，请填字符串")
		}
	}
	return raw, nil
}

// rawToAny 把 jsonb 转成可直接塞进审计快照的值（审计是给人看的，不是给程序读的）。
func rawToAny(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	return v
}

// ---------- 小工具 ----------

// nonNilStrings 空集合一律返回 []：GORM 零行扫进 nil 切片，JSON 序列化成 null，
// 前端 `.map()` 直接炸（PG-42 的老坑）。
func nonNilStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func nonNilIDs(v []int64) []int64 {
	if v == nil {
		return []int64{}
	}
	return v
}
