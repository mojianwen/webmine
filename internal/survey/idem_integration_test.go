package survey

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/daoyuntech/webmine/internal/kernel/scope"
	"github.com/daoyuntech/webmine/internal/platform/task"
)

// TestIntegrationSubmitIdemExpired 同一件事隔一天再提交：必须原地重跑，
// 不能撞 uq_sys_task_idem 变成"服务器内部错误"。
//
// 锁的是 2026-12-05 实测到的一个真故障：两天前跑过一条同参的裁剪任务，
// 当天再提交同一组参数 → FindIdem 只在 24h 窗口内查 → 查不到 → INSERT 撞
// 全表唯一的 uq_sys_task_idem（23505）→ 接口回 10999「服务器内部错误」。
// 用户看到的是"参数一模一样、昨天能跑今天不能跑"，而这跟业务毫无关系。
func TestIntegrationSubmitIdemExpired(t *testing.T) {
	db := openTestDB(t)
	mineID := setupMine(t, db)
	ts := task.NewService(task.NewRepo(db))

	// sys_task.user_id 是外键到 sys_user：不造用户，Submit 会撞 23503，
	// 而错误信息只说"违反外键约束 sys_task_user_id_fkey"。
	var tenantID int64
	db.Raw(`SELECT tenant_id FROM sys_mine WHERE id = ?`, mineID).Scan(&tenantID)
	var uid int64
	if err := db.Raw(`INSERT INTO sys_user
		(tenant_id, username, display_name, password_hash, must_change_password)
		VALUES (?, ?, '幂等测试', 'x', false) RETURNING id`,
		tenantID, fmt.Sprintf("idem-%d", time.Now().UnixNano())).Scan(&uid).Error; err != nil {
		t.Fatalf("造用户失败：%v", err)
	}
	t.Cleanup(func() {
		db.Exec(`DELETE FROM sys_task WHERE mine_id = ?`, mineID)
		db.Exec(`DELETE FROM sys_user WHERE id = ?`, uid)
	})

	ctx := scope.WithUser(scope.WithMine(context.Background(), mineID), uid)
	sub := task.Submit{
		Type:   "survey.junction.clip",
		Title:  "幂等过期重投",
		Params: map[string]any{"targetSolidId": 1, "period": "2026-12"},
	}

	id1, reused1, err := ts.Submit(ctx, sub)
	if err != nil {
		t.Fatalf("首次提交失败：%v", err)
	}
	if reused1 {
		t.Error("首次提交不该复用已有任务")
	}

	// 模拟"两天前跑过一次且成功了"。
	if err := db.Exec(`UPDATE sys_task SET created_at = now() - interval '2 days',
		status = 'succeeded', attempt = 1 WHERE id = ?`, id1).Error; err != nil {
		t.Fatalf("改历史任务失败：%v", err)
	}

	id2, reused2, err := ts.Submit(ctx, sub)
	if err != nil {
		t.Fatalf("隔日重投不应报错（撞 23505 就是这条用例要挡的）：%v", err)
	}
	if id2 != id1 {
		t.Errorf("应原地重排同一行（id=%d），实得新 id=%d：唯一索引是全表的，多一行必撞", id1, id2)
	}
	if !reused2 {
		t.Error("过期重投应标记为复用（不新建行）")
	}

	// created_at 必须被推到当前时刻：它同时是"24h 复用窗口"的起点。
	// 不推的话，这条任务永远处于"过期"，之后每次提交都会再重排一次。
	var ageSec float64
	db.Raw(`SELECT EXTRACT(EPOCH FROM (now() - created_at)) FROM sys_task WHERE id = ?`,
		id1).Scan(&ageSec)
	if ageSec > 60 {
		t.Errorf("重排后 created_at 应刷新到现在，实得 %.0f 秒前", ageSec)
	}

	// 窗口内再提交：复用且不再重排（status 仍是从 succeeded 重置后的 queued）。
	var status string
	db.Raw(`SELECT status FROM sys_task WHERE id = ?`, id1).Scan(&status)
	id3, reused3, err := ts.Submit(ctx, sub)
	if err != nil {
		t.Fatalf("窗口内重投失败：%v", err)
	}
	if id3 != id1 || !reused3 {
		t.Errorf("24h 内应复用同一任务，实得 id=%d reused=%v", id3, reused3)
	}
	var statusAfter string
	db.Raw(`SELECT status FROM sys_task WHERE id = ?`, id1).Scan(&statusAfter)
	if status != statusAfter {
		t.Errorf("24h 内复用不该再把任务打回队列：%q → %q", status, statusAfter)
	}
}
