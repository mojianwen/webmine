package task

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/daoyuntech/webmine/internal/kernel/scope"
)

// Service 任务中心对外接口。业务模块只依赖它，不碰 Repo。
type Service struct {
	repo *Repo
}

// NewService 构造服务。
func NewService(repo *Repo) *Service { return &Service{repo: repo} }

// Repo 供 worker/自检使用。
func (s *Service) Repo() *Repo { return s.repo }

func (service *Service) RecordCompleted(ctx context.Context, tx *gorm.DB, sub Submit, result Result) (int64, error) {
	params, err := json.Marshal(sub.Params)
	if err != nil {
		return 0, err
	}
	ref, err := json.Marshal(result)
	if err != nil {
		return 0, err
	}
	now := time.Now()
	stage := "完成"
	userID := scope.MustUserID(ctx)
	entry := Task{
		MineID: scope.MustMineID(ctx), ProjectID: sub.ProjectID, UserID: userID,
		Type: sub.Type, Title: sub.Title, Params: params, ResultRef: ref,
		IdemKey: idemKey(sub.Type, []any{userID, sub.ProjectID, sub.Params, result}, "completed"),
		Status:  StatusSucceeded, Progress: 100, Stage: &stage, Attempt: 1, MaxAttempts: 1,
		StartedAt: &now, FinishedAt: &now,
	}
	err = service.repo.pick(tx).WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "mine_id"}, {Name: "idempotency_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"finished_at", "updated_at"}),
	}, clause.Returning{Columns: []clause.Column{{Name: "id"}}}).Create(&entry).Error
	return entry.ID, err
}

// Submit 在调用方事务内提交任务（与业务数据同事务，3.4.3）。
//
// 返回 (taskID, reused, error)；reused=true 表示幂等键命中，复用了已有任务。
func (s *Service) SubmitTx(ctx context.Context, tx *gorm.DB, sub Submit) (int64, bool, error) {
	mineID := scope.MustMineID(ctx)
	userID := scope.MustUserID(ctx)
	return s.submit(ctx, tx, mineID, userID, sub)
}

// Submit 自管事务提交（无业务数据联动时用）。
func (s *Service) Submit(ctx context.Context, sub Submit) (int64, bool, error) {
	var id int64
	var reused bool
	err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		id, reused, err = s.SubmitTx(ctx, tx, sub)
		return err
	})
	return id, reused, err
}

func (s *Service) submit(ctx context.Context, tx *gorm.DB, mineID, userID int64, sub Submit) (int64, bool, error) {
	if sub.MaxAttempts <= 0 {
		sub.MaxAttempts = 3
	}
	key := idemKey(sub.Type, sub.Params, sub.IdemExtra)

	// 幂等命中：24h 内同键且未终结，直接复用，不重复执行
	if exist, err := s.repo.FindIdem(ctx, tx, mineID, key); err != nil {
		return 0, false, err
	} else if exist != nil {
		return exist.ID, true, nil
	}
	// 上一轮已经失败了：同一把幂等键原地重新排队，而不是再插一行。
	// 再插一行必撞 uq_sys_task_idem（23505），接口只能回「服务器内部错误」。
	if prev, err := s.repo.FindRetryable(ctx, tx, mineID, key); err != nil {
		return 0, false, err
	} else if prev != nil {
		if err := s.repo.Rearm(ctx, tx, prev.ID); err != nil {
			return 0, false, err
		}
		return prev.ID, true, nil
	}

	// 同键但已超出 24h 复用窗口：唯一索引是全表的，再插必撞 23505。
	// 原地重排（不是复用旧结果）：用户隔一天再用同一组参数提交，预期是
	// "按现在的数据重算一遍"，而不是"看到两天前那张旧结果"。
	if old, err := s.repo.FindExpiredIdem(ctx, tx, mineID, key); err != nil {
		return 0, false, err
	} else if old != nil {
		if err := s.repo.Rearm(ctx, tx, old.ID); err != nil {
			return 0, false, err
		}
		return old.ID, true, nil
	}

	raw, err := json.Marshal(sub.Params)
	if err != nil {
		return 0, false, errors.New("task: 参数序列化失败")
	}
	_, meta, _ := Lookup(sub.Type)
	t := &Task{
		MineID:      mineID,
		ProjectID:   sub.ProjectID,
		UserID:      userID,
		Type:        sub.Type,
		Title:       sub.Title,
		Params:      raw,
		IdemKey:     key,
		Status:      StatusQueued,
		MaxAttempts: sub.MaxAttempts,
		CancelSafe:  meta.CancelSafe,
	}
	if err := s.repo.Insert(ctx, tx, t); err != nil {
		return 0, false, err
	}
	return t.ID, false, nil
}

// View 前端契约视图（3.4.3：status / progress / stage / etaSeconds / resultUrl / errorCode / errorMessage）。
type View struct {
	ID           int64           `json:"id"`
	Type         string          `json:"type"`
	Title        string          `json:"title"`
	Status       string          `json:"status"`
	Progress     int16           `json:"progress"`
	Stage        string          `json:"stage"`
	EtaSeconds   *int            `json:"etaSeconds"`
	ResultURL    string          `json:"resultUrl"`
	ResultRef    json.RawMessage `json:"resultRef"`
	ErrorCode    *int            `json:"errorCode"`
	ErrorMessage string          `json:"errorMessage"`
	Attempt      int16           `json:"attempt"`
	MaxAttempts  int16           `json:"maxAttempts"`
	CancelSafe   bool            `json:"cancelSafe"`
	CreatedAt    time.Time       `json:"createdAt"`
	StartedAt    *time.Time      `json:"startedAt"`
	FinishedAt   *time.Time      `json:"finishedAt"`
}

func toView(t *Task) View {
	v := View{
		ID: t.ID, Type: t.Type, Title: t.Title, Status: t.Status,
		Progress: t.Progress, ResultRef: t.ResultRef,
		ErrorCode: t.ErrorCode, Attempt: t.Attempt, MaxAttempts: t.MaxAttempts,
		CancelSafe: t.CancelSafe, CreatedAt: t.CreatedAt,
		StartedAt: t.StartedAt, FinishedAt: t.FinishedAt,
	}
	if t.Stage != nil {
		v.Stage = *t.Stage
	}
	if t.ErrorDetail != nil {
		v.ErrorMessage = *t.ErrorDetail
	}
	if t.Status == StatusRunning && t.StartedAt != nil && t.Progress > 0 && t.Progress < 100 {
		used := time.Since(*t.StartedAt).Seconds()
		remain := used / float64(t.Progress) * float64(100-t.Progress)
		eta := int(remain)
		v.EtaSeconds = &eta
	}
	var res Result
	if len(t.ResultRef) > 0 && json.Unmarshal(t.ResultRef, &res) == nil {
		v.ResultURL = res.URL
	}
	return v
}

// Get 取任务视图。
func (s *Service) Get(ctx context.Context, mineID, taskID int64) (*View, error) {
	t, err := s.repo.Get(ctx, mineID, taskID)
	if err != nil {
		return nil, err
	}
	v := toView(t)
	return &v, nil
}

// ListByIDs 批量取（?ids=1,2,3）。
func (s *Service) ListByIDs(ctx context.Context, mineID int64, ids []int64) ([]View, error) {
	ts, err := s.repo.ListByIDs(ctx, mineID, ids)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(ts))
	for i := range ts {
		out = append(out, toView(&ts[i]))
	}
	return out, nil
}

// List 分页列表。
func (s *Service) List(ctx context.Context, mineID int64, q ListQuery) ([]View, int64, error) {
	ts, total, err := s.repo.List(ctx, mineID, q)
	if err != nil {
		return nil, 0, err
	}
	out := make([]View, 0, len(ts))
	for i := range ts {
		out = append(out, toView(&ts[i]))
	}
	return out, total, nil
}

// PendingByParam 某类任务中参数 jsonb 指定键等于给定值的未终结任务 id（见 Repo.PendingByParam）。
func (s *Service) PendingByParam(ctx context.Context, mineID int64, taskType, paramKey, paramValue string) ([]int64, error) {
	return s.repo.PendingByParam(ctx, mineID, taskType, paramKey, paramValue)
}

// Cancel 申请取消：queued 直接终结，running 打标记等 worker 在阶段边界退出。
func (s *Service) Cancel(ctx context.Context, mineID, taskID int64) (string, error) {
	if ok, err := s.repo.CancelQueued(ctx, mineID, taskID); err != nil {
		return "", err
	} else if ok {
		return StatusCanceled, nil
	}
	t, err := s.repo.Get(ctx, mineID, taskID)
	if err != nil {
		return "", err
	}
	if t.Status != StatusRunning {
		return t.Status, nil
	}
	if !t.CancelSafe {
		return "finishing", nil // 正在收尾，不可中断（3.4.3）
	}
	if _, err := s.repo.RequestCancel(ctx, mineID, taskID); err != nil {
		return "", err
	}
	return "cancel_requested", nil
}

// Retry 对 failed/dead 任务一键重试：生成新任务，幂等键带 retry_seq（3.4.3）。
func (s *Service) Retry(ctx context.Context, mineID, taskID int64) (int64, error) {
	t, err := s.repo.Get(ctx, mineID, taskID)
	if err != nil {
		return 0, err
	}
	if t.Status != StatusFailed && t.Status != StatusDead {
		return 0, errors.New("task: 只有 failed/dead 状态的任务可以重试")
	}
	var params any
	_ = json.Unmarshal(t.Params, &params)
	sub := Submit{
		Type:        t.Type,
		Title:       t.Title,
		Params:      params,
		ProjectID:   t.ProjectID,
		MaxAttempts: t.MaxAttempts,
		IdemExtra:   "retry:" + t.IdemKey,
	}
	id, _, err := s.Submit(ctx, sub)
	return id, err
}

// Events 事件流。
func (s *Service) Events(ctx context.Context, taskID int64, afterSeq int) ([]Event, error) {
	return s.repo.Events(ctx, taskID, afterSeq)
}

// Recover 启动时回收残留 running 任务。
func (s *Service) Recover(ctx context.Context) (int64, error) {
	return s.repo.RecoverStale(ctx)
}
