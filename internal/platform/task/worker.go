package task

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

// Pool 任务执行池。
type Pool struct {
	repo   *Repo
	size   int
	poll   time.Duration // 空闲轮询间隔（task.pollIntervalMS）
	cancel time.Duration // 取消标记轮询间隔
	limit  int           // 同矿同类并发上限

	wg     sync.WaitGroup
	stopFn context.CancelFunc
}

// PoolOption 可选项。
type PoolOption func(*Pool)

// WithPollInterval 空闲轮询间隔。
func WithPollInterval(d time.Duration) PoolOption {
	return func(p *Pool) {
		if d > 0 {
			p.poll = d
		}
	}
}

// WithSameTypeLimit 同矿同类并发上限。
func WithSameTypeLimit(n int) PoolOption {
	return func(p *Pool) {
		if n > 0 {
			p.limit = n
		}
	}
}

// NewPool 构造执行池。size ≤ 0 时按 1 处理。
func NewPool(repo *Repo, size int, opts ...PoolOption) *Pool {
	if size <= 0 {
		size = 1
	}
	p := &Pool{
		repo:   repo,
		size:   size,
		poll:   500 * time.Millisecond,
		cancel: time.Second,
		limit:  2,
	}
	for _, o := range opts {
		o(p)
	}
	return p
}

// Start 启动 worker，ctx 取消时优雅退出（运行中的任务回落 queued）。
func (p *Pool) Start(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	p.stopFn = cancel
	for i := 0; i < p.size; i++ {
		p.wg.Add(1)
		go func(id int) {
			defer p.wg.Done()
			p.loop(ctx, id)
		}(i)
	}
	log.Printf("[task] worker 池已启动：%d 个 worker，轮询 %s", p.size, p.poll)
}

// Stop 等待所有 worker 退出。调用前应先取消 Start 传入的 ctx。
func (p *Pool) Stop() {
	if p.stopFn != nil {
		p.stopFn()
	}
	p.wg.Wait()
	log.Printf("[task] worker 池已停止")
}

func (p *Pool) loop(ctx context.Context, id int) {
	ticker := time.NewTicker(p.poll)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		t, err := p.repo.ClaimNext(ctx, p.limit)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("[task] worker#%d 抢占失败：%v", id, err)
			if !sleepCtx(ctx, p.poll) {
				return
			}
			continue
		}
		if t == nil {
			if !sleepCtx(ctx, p.poll) {
				return
			}
			continue
		}
		p.run(ctx, t)
	}
}

// run 执行单个任务并落状态。
//
// 三种"没跑完"要分开处理：
//   - 收到取消请求（父 ctx 未取消）→ canceled
//   - 进程退出（父 ctx 已取消）→ 回落 queued，本次不计失败次数
//   - 业务报错 → 未超次数回 queued 退避重试，超次数进 dead
func (p *Pool) run(parent context.Context, t *Task) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	go p.watchCancel(ctx, t.ID, cancel)

	rep := reporter{ctx: ctx, repo: p.repo, taskID: t.ID}
	res, err := safeCall(ctx, t, rep)

	switch {
	case parent.Err() != nil:
		// 进程正在退出：不消耗重试次数，交还队列
		if e := p.repo.ReleaseBack(context.WithoutCancel(parent), t.ID); e != nil {
			log.Printf("[task] 任务 %d 回落队列失败：%v", t.ID, e)
		} else {
			log.Printf("[task] 任务 %d 因进程退出回落 queued", t.ID)
		}
	case errors.Is(err, context.Canceled):
		_ = p.repo.MarkCanceled(context.WithoutCancel(parent), t.ID, &res)
		log.Printf("[task] 任务 %d 已取消", t.ID)
	case err != nil:
		detail := err.Error()
		code := failCode(err)
		if t.Attempt < t.MaxAttempts {
			_ = p.repo.Reschedule(context.WithoutCancel(parent), t.ID, code, detail)
			log.Printf("[task] 任务 %d 第 %d 次失败，等待重试：%v", t.ID, t.Attempt, err)
		} else {
			_ = p.repo.MarkDead(context.WithoutCancel(parent), t.ID, code, detail)
			log.Printf("[task] 任务 %d 超过重试次数，进入死信：%v", t.ID, err)
			// 只在进死信时通知：重试中的失败不通知，否则一次网络抖动会响三遍铃。
			p.notify(parent, t, false, detail)
		}
	default:
		if e := p.repo.MarkSucceeded(context.WithoutCancel(parent), t.ID, &res); e != nil {
			log.Printf("[task] 任务 %d 置成功失败：%v", t.ID, e)
		} else {
			p.notify(parent, t, true, "")
		}
	}
}

// notify 写终结通知（尽力而为）。
//
// 通知写失败只记日志：任务状态已经落库，用户刷新任务中心照样能看到结果。
// 反过来，如果为了"通知失败"把 successful 回滚成 failed，用户会看到
// "任务失败"却怎么也重跑不出问题——那比少一条通知糟得多。
//
// 用 WithoutCancel：进程正在退出时也要把通知写下去，否则那次执行既没有结果也没有告知。
func (p *Pool) notify(parent context.Context, t *Task, ok bool, detail string) {
	if err := p.repo.NotifyTerminal(context.WithoutCancel(parent), t, ok, detail); err != nil {
		log.Printf("[task] 任务 %d 写通知失败：%v", t.ID, err)
	}
}

// failCode 把 handler 返回的错误折算成落库的 error_code。
//
// 优先级：业务错误自带的 5 位码（如 50003 块段未全覆盖）> 10999 内部错误。
// 不能统一写死一个码：前端要靠它决定提示文案与「是否可一键重试」。
//
// 为什么是 10999 而不是自造 900xx：附录 A.9 的 111 条是全系统唯一清单，
// 90xxx 段已用到 90006（文件校验失败），再塞一个新号会连带改掉三处计数表；
// handler 返回裸 error 本质就是「未归类的内部错误」，10999 语义对得上。
func failCode(err error) int {
	var e *errs.Error
	if errors.As(err, &e) && e.Code > 0 {
		return e.Code
	}
	return errs.CodeInternal
}

// safeCall 兜住 handler 里的 panic，转成 error，防止一个坏任务打挂整个 worker。
func safeCall(ctx context.Context, t *Task, rep Reporter) (res Result, err error) {
	h, _, ok := Lookup(t.Type)
	if !ok {
		return Result{}, fmt.Errorf("未注册的任务类型：%s", t.Type)
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("任务 panic: %v\n%s", r, debug.Stack())
		}
	}()
	return h(ctx, t, rep)
}

// watchCancel 轮询 cancel_requested，命中则取消 ctx（协作式取消）。
func (p *Pool) watchCancel(ctx context.Context, taskID int64, cancel context.CancelFunc) {
	tk := time.NewTicker(p.cancel)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			flag, err := p.repo.IsCancelRequested(ctx, taskID)
			if err != nil {
				continue
			}
			if flag {
				cancel()
				return
			}
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	tk := time.NewTimer(d)
	defer tk.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-tk.C:
		return true
	}
}
