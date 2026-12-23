package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// errQuotaFull 同矿同类并发已满：内部哨兵，只用于让 ClaimNext 回滚事务并返回「暂时没活儿」。
var errQuotaFull = errors.New("task: 同矿同类并发已达上限")

// Repo 任务存储层。所有方法都显式带 mine_id 条件，禁止裸查业务表（2.8）。
type Repo struct {
	db *gorm.DB
}

// NewRepo 构造仓储。
func NewRepo(db *gorm.DB) *Repo { return &Repo{db: db} }

// DB 暴露底层连接，供业务模块开事务后调用 SubmitTx。
func (r *Repo) DB() *gorm.DB { return r.db }

// FindIdem 查 24h 内同幂等键且未终结的任务。
func (r *Repo) FindIdem(ctx context.Context, tx *gorm.DB, mineID int64, key string) (*Task, error) {
	db := r.pick(tx)
	var t Task
	err := db.WithContext(ctx).
		Where("mine_id = ? AND idempotency_key = ?", mineID, key).
		Where("created_at > ?", time.Now().Add(-24*time.Hour)).
		Where("status IN ?", []string{StatusQueued, StatusRunning, StatusSucceeded}).
		Order("id DESC").First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// FindRetryable 查 24h 内同幂等键、且已终结于失败态的任务。
//
// 为什么需要它：FindIdem 只认 queued/running/succeeded，dead/failed/canceled 不算
// 幂等命中——于是 submit 会拿同一把 key 再插一行，而 uq_sys_task_idem 是全表唯一
// （不分状态），INSERT 直接 23505，接口回 10999「服务器内部错误」。用户点一次
// 「重试」就看到 500，且此后同参数的活永远提交不进去。
func (r *Repo) FindRetryable(ctx context.Context, tx *gorm.DB, mineID int64, key string) (*Task, error) {
	db := r.pick(tx)
	var t Task
	err := db.WithContext(ctx).
		Where("mine_id = ? AND idempotency_key = ?", mineID, key).
		Where("created_at > ?", time.Now().Add(-24*time.Hour)).
		Where("status IN ?", []string{StatusFailed, StatusDead, StatusCanceled}).
		Order("id DESC").First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// FindExpiredIdem 查同幂等键、但已超出 24h 复用窗口的任务。
//
// 为什么必须有这一步：uq_sys_task_idem 是**全表**唯一索引，而 FindIdem 只在
// 24 小时窗口内查——过了窗口再提交同一件事，FindIdem 查不到、插入撞唯一索引
// （23505），接口回「服务器内部错误」。现场表现是"同一件事隔一天再做一次就报错"，
// 而同一件事的参数完全一样、看起来毫无理由失败（2026-12-05 实测：两天前的一条
// 裁剪任务把当天的同参提交顶成了 500）。
func (r *Repo) FindExpiredIdem(ctx context.Context, tx *gorm.DB, mineID int64, key string) (*Task, error) {
	db := r.pick(tx)
	var t Task
	err := db.WithContext(ctx).
		Where("mine_id = ? AND idempotency_key = ?", mineID, key).
		Where("created_at <= ?", time.Now().Add(-24*time.Hour)).
		Order("id DESC").First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// Rearm 把一条已终结的任务重新放回队列（重置进度/尝试次数/错误码），
// 让它原地再跑一遍。不新建行：幂等键必须保持不变，否则「同一件事只能有一个
// 存活任务」这条约束就断了，重试期间用户再点一次又会插出一条重复任务。
//
// created_at 一并推到当前时刻：它同时是"24h 复用窗口"的起点。不推的话，
// 一条两天前的任务重排后仍是"过期"状态，之后每次提交都会再重排一次，
// 幂等复用退化成"每次都重跑"——看起来能用，实际上把 Repeat 当成了 Reuse。
func (r *Repo) Rearm(ctx context.Context, tx *gorm.DB, id int64) error {
	now := time.Now()
	return r.pick(tx).WithContext(ctx).Model(&Task{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"status":           StatusQueued,
			"progress":         0,
			"stage":            nil,
			"attempt":          0,
			"error_code":       nil,
			"error_detail":     nil,
			"started_at":       nil,
			"finished_at":      nil,
			"cancel_requested": false,
			"created_at":       now,
			"updated_at":       now,
		}).Error
}

// Insert 写入任务（可在外部事务内执行，与业务数据同事务）。
func (r *Repo) Insert(ctx context.Context, tx *gorm.DB, t *Task) error {
	return r.pick(tx).WithContext(ctx).Create(t).Error
}

// ClaimNext 抢占一条可执行任务（FOR UPDATE SKIP LOCKED + 同类并发上限）。
//
// 退避用 updated_at 表达：attempt=0 立即，1 次失败后 1s，2 次后 5s，3 次后 30s。
//
// 为什么要分四步而不是一条 UPDATE ... WHERE (SELECT count(*)) < n：
// 那条写法有 TOCTOU 窗口——两个 worker 并发抢占时，各自语句快照都只看到 running=1，
// 都判定「< 2 成立」，双双置 running，上限就被突破了（实测出现过 3）。
// 现在改成「锁行 → 抢同矿同类事务级 advisory lock → 重新数 running → 置 running」，
// 数 running 的语句在拿到锁之后才发起，必然能看到对方已提交的结果。
func (r *Repo) ClaimNext(ctx context.Context, sameTypeLimit int) (*Task, error) {
	if sameTypeLimit <= 0 {
		sameTypeLimit = 2
	}
	var out Task
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 1. 选候选并锁住它；已经有 worker 占着的行直接跳过，不排队等。
		const pick = `
SELECT t.id, t.mine_id, t.task_type
  FROM sys_task t
 WHERE t.status = 'queued'
   AND t.updated_at <= now() - (CASE t.attempt
         WHEN 0 THEN interval '0 second'
         WHEN 1 THEN interval '1 second'
         WHEN 2 THEN interval '5 seconds'
         ELSE interval '30 seconds' END)
 ORDER BY t.created_at, t.id
   FOR UPDATE SKIP LOCKED
 LIMIT 1`
		var cand struct {
			ID       int64
			MineID   int64
			TaskType string
		}
		if err := tx.Raw(pick).Scan(&cand).Error; err != nil {
			return err
		}
		if cand.ID == 0 {
			return nil // 没活儿
		}

		// 2. 同矿同类串行化：抢到锁的 worker 独占这一组，直到本事务结束。
		key := fmt.Sprintf("task:%d:%s", cand.MineID, cand.TaskType)
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext(?))`, key).Error; err != nil {
			return err
		}

		// 3. 拿到锁之后再数 running，此时对已提交的前一笔抢占是可见的。
		var running int64
		if err := tx.Raw(`SELECT count(*) FROM sys_task
		                   WHERE mine_id = ? AND task_type = ? AND status = 'running'`,
			cand.MineID, cand.TaskType).Scan(&running).Error; err != nil {
			return err
		}
		if running >= int64(sameTypeLimit) {
			// 满员：本事务回滚，候选任务保持 queued，等下一轮轮询。
			return errQuotaFull
		}

		// 4. 置 running。
		const claim = `
UPDATE sys_task
   SET status = 'running', started_at = now(), attempt = attempt + 1,
       progress = 0, error_code = NULL, error_detail = NULL, updated_at = now()
 WHERE id = ?
RETURNING *`
		return tx.Raw(claim, cand.ID).Scan(&out).Error
	})
	if errors.Is(err, errQuotaFull) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if out.ID == 0 {
		return nil, nil
	}
	return &out, nil
}

// Report 更新进度并追加一条事件。seq 由任务内自增（同一 task 串行写）。
func (r *Repo) Report(ctx context.Context, taskID int64, percent int16, stage string, detail map[string]any) error {
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	raw, _ := json.Marshal(detail)
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`UPDATE sys_task SET progress = ?, stage = ?, updated_at = now() WHERE id = ?`,
			percent, stage, taskID).Error; err != nil {
			return err
		}
		return tx.Exec(`INSERT INTO sys_task_event (task_id, seq, level, stage, percent, detail)
SELECT ?, COALESCE(MAX(seq), 0) + 1, 'info', ?, ?, ? FROM sys_task_event WHERE task_id = ?`,
			taskID, stage, percent, raw, taskID).Error
	})
}

// Log 追加一条非进度事件（警告/错误），不动 progress。
func (r *Repo) Log(ctx context.Context, taskID int64, level, stage string, detail map[string]any) error {
	raw, _ := json.Marshal(detail)
	return r.db.WithContext(ctx).Exec(`INSERT INTO sys_task_event (task_id, seq, level, stage, detail)
SELECT ?, COALESCE(MAX(seq), 0) + 1, ?, ?, ? FROM sys_task_event WHERE task_id = ?`,
		taskID, level, stage, raw, taskID).Error
}

// MarkSucceeded 置成功并写产物引用。
func (r *Repo) MarkSucceeded(ctx context.Context, taskID int64, res *Result) error {
	raw := jsonOrNull(res)
	return r.db.WithContext(ctx).Exec(`UPDATE sys_task
SET status = 'succeeded', progress = 100, finished_at = now(), updated_at = now(),
    result_ref = ?, stage = COALESCE(stage, '完成'), cancel_requested = false
WHERE id = ?`, raw, taskID).Error
}

// Reschedule 重试：保持 queued，attempt 已在抢占时 +1，退避由 updated_at 决定。
func (r *Repo) Reschedule(ctx context.Context, taskID int64, code int, detail string) error {
	return r.db.WithContext(ctx).Exec(`UPDATE sys_task
SET status = 'queued', progress = 0, started_at = NULL, updated_at = now(),
    error_code = ?, error_detail = ?
WHERE id = ? AND status = 'running'`, code, detail, taskID).Error
}

// MarkDead 超过重试次数，进入死信。
func (r *Repo) MarkDead(ctx context.Context, taskID int64, code int, detail string) error {
	return r.db.WithContext(ctx).Exec(`UPDATE sys_task
SET status = 'dead', finished_at = now(), updated_at = now(),
    error_code = ?, error_detail = ?
WHERE id = ?`, code, detail, taskID).Error
}

// MarkCanceled 置取消。res 可为 nil。
func (r *Repo) MarkCanceled(ctx context.Context, taskID int64, res *Result) error {
	return r.db.WithContext(ctx).Exec(`UPDATE sys_task
SET status = 'canceled', finished_at = now(), updated_at = now(), result_ref = COALESCE(?, result_ref)
WHERE id = ?`, jsonOrNull(res), taskID).Error
}

// RequestCancel 协作式取消：只打标记，worker 在阶段边界退出。
func (r *Repo) RequestCancel(ctx context.Context, mineID, taskID int64) (bool, error) {
	res := r.db.WithContext(ctx).Exec(`UPDATE sys_task
SET cancel_requested = true, updated_at = now()
WHERE id = ? AND mine_id = ? AND status IN ('queued','running')`, taskID, mineID)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// CancelQueued 已是 queued 的直接终结，不必等 worker。
func (r *Repo) CancelQueued(ctx context.Context, mineID, taskID int64) (bool, error) {
	res := r.db.WithContext(ctx).Exec(`UPDATE sys_task
SET status = 'canceled', finished_at = now(), updated_at = now()
WHERE id = ? AND mine_id = ? AND status = 'queued'`, taskID, mineID)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// IsCancelRequested worker 轮询取消标记。
func (r *Repo) IsCancelRequested(ctx context.Context, taskID int64) (bool, error) {
	var flag bool
	err := r.db.WithContext(ctx).Raw(`SELECT cancel_requested FROM sys_task WHERE id = ?`, taskID).Scan(&flag).Error
	return flag, err
}

// ReleaseBack 进程退出时把运行中的任务交还队列，本次不计失败次数。
func (r *Repo) ReleaseBack(ctx context.Context, taskID int64) error {
	return r.db.WithContext(ctx).Exec(`UPDATE sys_task
SET status = 'queued', progress = 0, started_at = NULL, updated_at = now(),
    attempt = GREATEST(attempt - 1, 0)
WHERE id = ? AND status = 'running'`, taskID).Error
}

// RecoverStale 进程重启时把残留的 running 回落 queued。
//
// 单实例语义：库里所有 running 都必然是上次进程遗留。多实例部署需改成租约心跳
// （加 worker_id / heartbeat_at，只回收心跳超时的任务）。
func (r *Repo) RecoverStale(ctx context.Context) (int64, error) {
	res := r.db.WithContext(ctx).Exec(`UPDATE sys_task
SET status = 'queued', progress = 0, started_at = NULL, updated_at = now(),
    attempt = GREATEST(attempt - 1, 0)
WHERE status = 'running'`)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// Get 按 id 取任务（带 mine 隔离，跨矿返回 ErrNotFound）。
func (r *Repo) Get(ctx context.Context, mineID, taskID int64) (*Task, error) {
	var t Task
	err := r.db.WithContext(ctx).Where("id = ? AND mine_id = ?", taskID, mineID).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ListByIDs 批量取（前端轮询多个任务时用，避免 N 次请求）。
func (r *Repo) ListByIDs(ctx context.Context, mineID int64, ids []int64) ([]Task, error) {
	var out []Task
	if len(ids) == 0 {
		return out, nil
	}
	err := r.db.WithContext(ctx).Where("mine_id = ? AND id IN ?", mineID, ids).Order("id").Find(&out).Error
	return out, err
}

// ListQuery 列表筛选条件。
type ListQuery struct {
	Status string
	Type   string
	Page   int
	Size   int
	OnlyMe bool
	UserID int64
}

// PendingByParam 找出某类任务里"参数 jsonb 的某个键等于给定值"且尚未终结的任务。
//
// 用途：业务对象被删除前，先把它名下的在飞任务取消掉。不取消的话 worker 醒来会
// 对着已删记录干活，失败 → 重试 → 进死信，任务中心里留下一条"记录不存在"的
// 失败记录——看着像故障，其实是删除的副产品。
//
// 只按"未终结"筛选：已 succeeded/failed/dead 的历史任务不归这里管。
func (r *Repo) PendingByParam(ctx context.Context, mineID int64, taskType, paramKey, paramValue string) ([]int64, error) {
	var ids []int64
	err := r.db.WithContext(ctx).Model(&Task{}).
		Where("mine_id = ? AND task_type = ? AND status IN ?", mineID, taskType, []string{StatusQueued, StatusRunning}).
		Where("params ->> ?::text = ?::text", paramKey, paramValue).
		Order("id DESC").
		Pluck("id", &ids).Error
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// List 分页列表（任务中心页面）。
func (r *Repo) List(ctx context.Context, mineID int64, q ListQuery) ([]Task, int64, error) {
	db := r.db.WithContext(ctx).Model(&Task{}).Where("mine_id = ?", mineID)
	if q.Status != "" {
		db = db.Where("status = ?", q.Status)
	}
	if q.Type != "" {
		db = db.Where("task_type = ?", q.Type)
	}
	if q.OnlyMe {
		db = db.Where("user_id = ?", q.UserID)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if q.Size <= 0 || q.Size > 200 {
		q.Size = 20
	}
	if q.Page <= 0 {
		q.Page = 1
	}
	var out []Task
	err := db.Order("id DESC").Offset((q.Page - 1) * q.Size).Limit(q.Size).Find(&out).Error
	return out, total, err
}

// Events 取任务事件流（afterSeq 支持增量拉取）。
func (r *Repo) Events(ctx context.Context, taskID int64, afterSeq int) ([]Event, error) {
	var out []Event
	err := r.db.WithContext(ctx).
		Where("task_id = ? AND seq > ?", taskID, afterSeq).
		Order("seq").Find(&out).Error
	return out, err
}

func (r *Repo) pick(tx *gorm.DB) *gorm.DB {
	if tx != nil {
		return tx
	}
	return r.db
}

// NotifyTerminal 任务终结时给提交人写一条站内通知（PG-05 通知中心的唯一数据来源）。
//
// 三条约束来自 sys_notification 的 DDL，写错就是 22001 / 23514：
//   - title ≤ 128、body ≤ 500（**按字符不按字节**，中文一个字 3 字节，按字节截会把字砍半个）；
//   - category 走白名单（task/approval/alert/system）；
//   - mine_id NOT NULL —— 任务一定有矿，这里不会为空。
//
// 为什么由任务层写而不是各业务模块写：导出、算量、出图、圈矿都会提交任务，
// 每个模块自己写通知，就会出现"报表导出有通知、出图没有"这种半成品观感。
func (r *Repo) NotifyTerminal(ctx context.Context, t *Task, ok bool, detail string) error {
	if t == nil || t.UserID <= 0 || t.MineID <= 0 {
		return nil
	}
	// 先截**主体**再拼后缀，不能拼完再截：
	// 一次 200 字的任务标题截到 128 后，" 执行失败"会被整个吃掉，
	// 通知变成一串"长长长长…"，用户看不出这条是成功还是失败。
	// 118 + " 执行失败"(5) = 123 ≤ 128，留 5 个字给后缀永远够。
	const titleBudget = 118
	suffix, body := " 已完成", "可在任务中心查看结果"
	if !ok {
		suffix = " 执行失败"
		body = "任务重试后仍未成功：" + clipRunes(detail, 400)
	}
	title := clipRunes(t.Title, titleBudget) + suffix
	return r.db.WithContext(ctx).Exec(`
		INSERT INTO sys_notification
		(mine_id, user_id, category, title, body, link_route, biz_type, biz_id)
		VALUES (?, ?, 'task', ?, ?, ?, 'task', ?)`,
		t.MineID, t.UserID, title, clipRunes(body, 500), "/tasks", t.ID).Error
}

// clipRunes 按字符截断（不按字节）。
//
// 按字节截中文会切出半个 UTF-8 序列，PG 直接报 22021 invalid byte sequence，
// 而这条 INSERT 在任务终结路径上——一次截断失败会让"任务明明成功了却没通知"。
func clipRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n])
}

func jsonOrNull(v any) any {
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return string(raw)
}
