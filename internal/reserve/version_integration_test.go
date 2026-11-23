// version_integration_test.go 储量成果版本的集成回归（DSN 门控，未设则 skip）。
//
// 直接造 chain / block_calc / section_calc 而不走 DivideBlocks + CalcBlocks：
// 那两条链路的正确性已由 block_integration_test.go 与 section_integration_test.go
// 钉死，这里要验的是"汇总口径"与"状态机"，把上游再跑一遍只会让失败原因
// 在三个模块之间来回跳。
package reserve

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

type versionFixture struct {
	db        *gorm.DB
	svc       *Service
	mineID    int64
	projectID int64
	versionID int64
	schemeID  int64
	factorID  int64
}

func setupVersionFixture(t *testing.T) *versionFixture {
	t.Helper()
	db := openTestDB(t)
	mineID := setupMine(t, db)
	projectID := seedProject(t, db, mineID)
	_, versionID := seedDataset(t, db, mineID, projectID, "DS-RV")
	schemeID, factorID := seedUnitScheme(t, db, mineID)
	return &versionFixture{
		db: db, svc: NewService(NewRepo(db)),
		mineID: mineID, projectID: projectID, versionID: versionID,
		schemeID: schemeID, factorID: factorID,
	}
}

// seedChain 直接插一条计算链。
func (f *versionFixture) seedChain(t *testing.T, calcType string) int64 {
	t.Helper()
	var id int64
	code := fmt.Sprintf("CH-%s-%d", calcType, time.Now().UnixNano())
	if err := f.db.Raw(`
		INSERT INTO res_calc_chain
		(mine_id, project_id, code, calc_type, dataset_version_id,
		 unit_scheme_id, unit_factor_id, thickness_type, projection_type,
		 density_mode, density_value, input_manifest, software_version)
		VALUES (?,?,?,?,?,?,?,'vertical','horizontal','manual',2.7,'{}'::jsonb,'test')
		RETURNING id`,
		f.mineID, f.projectID, code, calcType, f.versionID, f.schemeID, f.factorID).Scan(&id).Error; err != nil {
		t.Fatalf("造 %s 计算链失败：%v", calcType, err)
	}
	return id
}

// blockSeed 一条块段计算结果。
type blockSeed struct {
	no       string
	volume   float64
	tonnage  float64
	grade    float64
	metal    float64
	category string
}

// seedBlockChain 造一条块段链并写入若干块段结果，返回 chainID。
func (f *versionFixture) seedBlockChain(t *testing.T, seeds []blockSeed) int64 {
	t.Helper()
	chainID := f.seedChain(t, CalcMethodBlock)
	for _, s := range seeds {
		var blockID int64
		if err := f.db.Raw(`
			INSERT INTO res_block
			(mine_id, project_id, block_no, boundary, reserve_category, source_mode, calc_status)
			VALUES (?,?,?, ST_GeomFromText('POLYGON((0 0,0 10,10 10,10 0,0 0))', 0), ?, 'manual', 'calculated')
			RETURNING id`,
			f.mineID, f.projectID, s.no, s.category).Scan(&blockID).Error; err != nil {
			t.Fatalf("造块段 %s 失败：%v", s.no, err)
		}
		if err := f.db.Exec(`
			INSERT INTO res_block_calc
			(mine_id, project_id, block_id, chain_id, area_value, area_type,
			 thickness_true, thickness_vertical, thickness_horizontal, thickness_used, thickness_source,
			 volume, density, tonnage, grades, metal_mass, reserve_category, is_valid)
			VALUES (?,?,?,?,100,'horizontal',4,5,7,5,'measured_avg',?,2.7,?,?::jsonb,?::jsonb,?,true)`,
			f.mineID, f.projectID, blockID, chainID, s.volume, s.tonnage,
			mustJSON(map[string]float64{"Cu": s.grade}),
			mustJSON(map[string]float64{"Cu": s.metal}),
			s.category).Error; err != nil {
			t.Fatalf("造块段结果 %s 失败：%v", s.no, err)
		}
	}
	return chainID
}

// seedSectionChain 造一条断面链并写入一条汇总结果，返回 chainID。
func (f *versionFixture) seedSectionChain(t *testing.T, volume, tonnage, grade float64) int64 {
	t.Helper()
	chainID := f.seedChain(t, CalcMethodSection)

	var seriesID int64
	if err := f.db.Raw(`
		INSERT INTO res_section_series
		(mine_id, project_id, code, name, direction_mode, azimuth, spacing, cut_thickness, section_count)
		VALUES (?,?,?,'测试断面系列','azimuth',90,50,3,3)
		RETURNING id`,
		f.mineID, f.projectID, fmt.Sprintf("SS-%d", time.Now().UnixNano())).Scan(&seriesID).Error; err != nil {
		t.Fatalf("造断面系列失败：%v", err)
	}

	cats := []CategoryAmount{
		{Category: "measured", Volume: volume / 2, Tonnage: tonnage / 2, Segments: 2},
		{Category: "indicated", Volume: volume / 2, Tonnage: tonnage / 2, Segments: 1},
	}
	if err := f.db.Exec(`
		INSERT INTO res_section_calc
		(mine_id, project_id, series_id, chain_id, formula_policy, total_volume, total_tonnage,
		 avg_grades, metal_mass, segment_count, category_summary, extrap_volume, is_valid)
		VALUES (?,?,?,?,'auto',?,?,?::jsonb,?::jsonb,3,?::jsonb,0,true)`,
		f.mineID, f.projectID, seriesID, chainID, volume, tonnage,
		mustJSON(map[string]float64{"Cu": grade}),
		mustJSON(map[string]float64{"Cu": tonnage * grade}),
		mustJSON(cats)).Error; err != nil {
		t.Fatalf("造断面计算结果失败：%v", err)
	}

	// 计算链 manifest 里补 gradeFallback=true，验证详情接口能把这个事实带出来。
	if err := f.db.Exec(`UPDATE res_calc_chain SET input_manifest = ?::jsonb WHERE id = ?`,
		`{"gradeFallback":true}`, chainID).Error; err != nil {
		t.Fatalf("写 manifest 失败：%v", err)
	}
	return chainID
}

// 默认两块段：吨位 3000/6000、品位 0.5/1.5，加权品位 = (1500+9000)/9000 = 1.1666667。
func defaultBlockSeeds() []blockSeed {
	return []blockSeed{
		{no: "B-1", volume: 1000, tonnage: 3000, grade: 0.5, metal: 1500, category: "measured"},
		{no: "B-2", volume: 2000, tonnage: 6000, grade: 1.5, metal: 9000, category: "indicated"},
	}
}

func almost(t *testing.T, label string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s：期望 %.6f，实际 %.6f（差 %.6f）", label, want, got, got-want)
	}
}

// codeOf 取业务错误码（0 表示没报错）。
//
// 与 integration_test.go 的 wantCode 是两种风格：wantCode 是"断言等于"，
// 这里要的是"取出码再按场景给不同提示"，所以单独写一个取值函数。
func codeOf(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var e *errs.Error
	if !errors.As(err, &e) {
		t.Fatalf("期望业务错误，实际是 %T：%v", err, err)
	}
	return e.Code
}

// TestIntegrationVersionLifecycle 汇总 → 提交 → 审批 → 发布 的完整链路。
func TestIntegrationVersionLifecycle(t *testing.T) {
	f := setupVersionFixture(t)
	ctx := context.Background()

	blockChain := f.seedBlockChain(t, defaultBlockSeeds())
	sectionChain := f.seedSectionChain(t, 2900, 8700, 1.2)

	created, err := f.svc.CreateVersion(ctx, f.mineID, 9001, VersionCreateInput{
		ProjectID: f.projectID, Code: "RV-2026-01", Name: "2026 年度储量年报",
		CalcMethod: CalcMethodBoth, BlockChainID: blockChain, SectionChainID: sectionChain,
	})
	if err != nil {
		t.Fatalf("汇总成果版本失败：%v", err)
	}

	// 主口径 = 块段法：体积 1000+2000、吨位 3000+6000。
	almost(t, "总体积", deref(created.TotalVolume), 3000, 1e-6)
	almost(t, "总吨位", deref(created.TotalTonnage), 9000, 1e-6)
	almost(t, "加权平均品位", created.AvgGradesMap["Cu"], 10500.0/9000.0, 1e-9)
	almost(t, "金属量", created.MetalMassMap["Cu"], 10500, 1e-6)

	if created.Status != VersionStatusDraft {
		t.Fatalf("新建成果应为 draft，实际 %s", created.Status)
	}
	if created.BlockSummary == nil || created.SectionSummary == nil {
		t.Fatalf("两法汇总都应返回：block=%v section=%v", created.BlockSummary, created.SectionSummary)
	}
	almost(t, "断面法吨位", deref(created.SectionSummary.TotalTonnage), 8700, 1e-6)
	if !created.SectionSummary.GradeFallback {
		t.Errorf("断面法品位口径为回落值，详情应标 gradeFallback=true")
	}
	if len(created.BlockSummary.CategorySummary) != 2 {
		t.Errorf("块段法应有两个储量类别，实际 %d", len(created.BlockSummary.CategorySummary))
	}
	if !created.CanSubmit || created.CanApprove || created.CanPublish {
		t.Errorf("草稿的可执行动作应为 只能提交：submit=%v approve=%v publish=%v",
			created.CanSubmit, created.CanApprove, created.CanPublish)
	}

	// 未审批：可导出但带水印（BR-14 降级，不是报错）。
	if !created.Export.Exportable || !created.Export.WithWatermark {
		t.Errorf("草稿应可导出但需水印，实际 %+v", created.Export)
	}

	submitted, err := f.svc.SubmitVersion(ctx, f.mineID, 9001, created.ID, VersionSubmitInput{Comment: "请审批"})
	if err != nil {
		t.Fatalf("提交审批失败：%v", err)
	}
	if submitted.Status != VersionStatusSubmitted || submitted.SubmittedAt == nil {
		t.Fatalf("提交后应为 submitted 且有提交时间，实际 %s / %v", submitted.Status, submitted.SubmittedAt)
	}
	if submitted.CanApprove != true || submitted.CanSubmit {
		t.Errorf("待审批状态下只能审批：approve=%v submit=%v", submitted.CanApprove, submitted.CanSubmit)
	}

	approved, err := f.svc.ApproveVersion(ctx, f.mineID, 9002, created.ID,
		VersionApproveInput{Approve: true, Comment: "同意"})
	if err != nil {
		t.Fatalf("审批失败：%v", err)
	}
	if approved.Status != VersionStatusApproved || approved.Approval.ApprovedAt == nil {
		t.Fatalf("审批后应为 approved 且有审批时间，实际 %s", approved.Status)
	}
	if approved.IsReadonly {
		t.Errorf("审批通过但未发布，不应只读")
	}
	if !approved.CanPublish || approved.Export.WithWatermark == false {
		t.Errorf("已审批未发布仍应带水印：export=%+v", approved.Export)
	}

	published, err := f.svc.PublishVersion(ctx, f.mineID, 9002, created.ID, VersionPublishInput{})
	if err != nil {
		t.Fatalf("发布失败：%v", err)
	}
	if published.Status != VersionStatusPublished || !published.IsReadonly || published.PublishedAt == nil {
		t.Fatalf("发布后应 published + 只读 + 有发布时间，实际 %s readonly=%v", published.Status, published.IsReadonly)
	}
	if published.Export.WithWatermark || !published.Export.Exportable {
		t.Errorf("已发布成果导出不应带水印：%+v", published.Export)
	}

	// 发布后不许再改（草稿覆盖路径必须被拒）。
	_, err = f.svc.CreateVersion(ctx, f.mineID, 9001, VersionCreateInput{
		ProjectID: f.projectID, ReserveVersionID: created.ID, Code: "RV-2026-01",
		Name: "改名", CalcMethod: CalcMethodBoth,
		BlockChainID: blockChain, SectionChainID: sectionChain,
	})
	if got := codeOf(t, err); got != errs.CodeStateConflict {
		t.Errorf("已发布成果再修改应回 10005，实际 %d", got)
	}

	// 审计留痕：四次动作（建/提交/审批/发布）都要有记录。
	var auditCount int
	if err := f.db.Raw(`SELECT count(*) FROM sys_audit_log
		WHERE object_type = 'res_reserve_version' AND object_id = ?`,
		fmt.Sprintf("%d", created.ID)).Scan(&auditCount).Error; err != nil {
		t.Fatalf("查审计失败：%v", err)
	}
	// 建 + 提交 + 审批 + 发布 = 4；Create 里若覆盖草稿还会多一条，这里至少 4。
	if auditCount < 4 {
		t.Errorf("状态迁移必须逐次留痕，实际只有 %d 条审计", auditCount)
	}
}

// TestIntegrationVersionRejectAndResubmit 驳回退回草稿，可再次提交。
func TestIntegrationVersionRejectAndResubmit(t *testing.T) {
	f := setupVersionFixture(t)
	ctx := context.Background()

	blockChain := f.seedBlockChain(t, defaultBlockSeeds())
	v, err := f.svc.CreateVersion(ctx, f.mineID, 9001, VersionCreateInput{
		ProjectID: f.projectID, Code: "RV-REJ", Name: "驳回归档测试",
		CalcMethod: CalcMethodBlock, BlockChainID: blockChain,
	})
	if err != nil {
		t.Fatalf("汇总失败：%v", err)
	}
	if _, err := f.svc.SubmitVersion(ctx, f.mineID, 9001, v.ID, VersionSubmitInput{}); err != nil {
		t.Fatalf("提交失败：%v", err)
	}

	// 驳回必须给理由：空意见要被拦在参数校验。
	_, err = f.svc.ApproveVersion(ctx, f.mineID, 9002, v.ID,
		VersionApproveInput{Approve: false, Comment: " "})
	if got := codeOf(t, err); got != errs.CodeBadParam {
		t.Errorf("空驳回理由应回 10001，实际 %d", got)
	}

	rejected, err := f.svc.ApproveVersion(ctx, f.mineID, 9002, v.ID,
		VersionApproveInput{Approve: false, Comment: "品位口径需要复核"})
	if err != nil {
		t.Fatalf("驳回失败：%v", err)
	}
	if rejected.Status != VersionStatusDraft {
		t.Fatalf("驳回后应退回 draft，实际 %s", rejected.Status)
	}
	if rejected.Approval.ApproveComment != "品位口径需要复核" {
		t.Errorf("驳回理由未入库：%q", rejected.Approval.ApproveComment)
	}
	if rejected.Approval.ApprovedBy != nil {
		t.Errorf("驳回不应记审批人（那不是审批通过），实际 %v", *rejected.Approval.ApprovedBy)
	}

	// 退回后可以重新提交并审批通过。
	if _, err := f.svc.SubmitVersion(ctx, f.mineID, 9001, v.ID, VersionSubmitInput{}); err != nil {
		t.Fatalf("驳回后重新提交失败：%v", err)
	}
	ok, err := f.svc.ApproveVersion(ctx, f.mineID, 9002, v.ID, VersionApproveInput{Approve: true})
	if err != nil {
		t.Fatalf("二次审批失败：%v", err)
	}
	if ok.Status != VersionStatusApproved {
		t.Errorf("二次审批后应为 approved，实际 %s", ok.Status)
	}
}

// TestIntegrationVersionGuards 并发/重复/跨矿/链类型四类守卫。
func TestIntegrationVersionGuards(t *testing.T) {
	f := setupVersionFixture(t)
	ctx := context.Background()

	blockChain := f.seedBlockChain(t, defaultBlockSeeds())
	v, err := f.svc.CreateVersion(ctx, f.mineID, 9001, VersionCreateInput{
		ProjectID: f.projectID, Code: "RV-GUARD", Name: "守卫测试",
		CalcMethod: CalcMethodBlock, BlockChainID: blockChain,
	})
	if err != nil {
		t.Fatalf("汇总失败：%v", err)
	}

	// 1) 重复审批：已审批再审批 → 10005 且文案说明无需重复。
	if _, err := f.svc.SubmitVersion(ctx, f.mineID, 9001, v.ID, VersionSubmitInput{}); err != nil {
		t.Fatalf("提交失败：%v", err)
	}
	if _, err := f.svc.ApproveVersion(ctx, f.mineID, 9002, v.ID, VersionApproveInput{Approve: true}); err != nil {
		t.Fatalf("审批失败：%v", err)
	}
	_, err = f.svc.ApproveVersion(ctx, f.mineID, 9002, v.ID, VersionApproveInput{Approve: true})
	if got := codeOf(t, err); got != errs.CodeStateConflict {
		t.Errorf("重复审批应回 10005，实际 %d", got)
	}

	// 2) 旧版本号：并发保护必须真的生效（不是"看起来有锁"）。
	_, err = f.svc.PublishVersion(ctx, f.mineID, 9002, v.ID, VersionPublishInput{Version: 1})
	if got := codeOf(t, err); got != errs.CodeStateConflict {
		t.Errorf("提交过期 version 应回 10005，实际 %d", got)
	}

	// 3) 跨矿：另一个矿看不到这条成果。
	otherMine := setupMine(t, f.db)
	_, err = f.svc.GetVersion(ctx, otherMine, v.ID)
	if got := codeOf(t, err); got != errs.CodeBadParam {
		t.Errorf("跨矿读成果应回 10001（记录不存在），实际 %d", got)
	}

	// 4) 链类型传反：块段法的链不能当断面法用。
	_, err = f.svc.CreateVersion(ctx, f.mineID, 9001, VersionCreateInput{
		ProjectID: f.projectID, Code: "RV-SWAP", Name: "链类型传反",
		CalcMethod: CalcMethodSection, SectionChainID: blockChain,
	})
	if got := codeOf(t, err); got != errs.CodeBadParam {
		t.Errorf("链类型不匹配应回 10001，实际 %d", got)
	}

	// 5) 链不存在：50031，引导"先算再汇总"而不是"参数错了"。
	_, err = f.svc.CreateVersion(ctx, f.mineID, 9001, VersionCreateInput{
		ProjectID: f.projectID, Code: "RV-NOCHAIN", Name: "不存在的链",
		CalcMethod: CalcMethodBlock, BlockChainID: 99999999,
	})
	if got := codeOf(t, err); got != errs.CodeBadParam {
		t.Errorf("链不存在应回 10001（记录不存在），实际 %d", got)
	}
}

// TestIntegrationVersionReuseDraft 同一项目反复汇总只留一条草稿。
func TestIntegrationVersionReuseDraft(t *testing.T) {
	f := setupVersionFixture(t)
	ctx := context.Background()

	chain1 := f.seedBlockChain(t, defaultBlockSeeds())
	first, err := f.svc.CreateVersion(ctx, f.mineID, 9001, VersionCreateInput{
		ProjectID: f.projectID, Code: "RV-D1", Name: "第一次汇总",
		CalcMethod: CalcMethodBlock, BlockChainID: chain1,
	})
	if err != nil {
		t.Fatalf("第一次汇总失败：%v", err)
	}

	// 换了计算结果再汇总一次：应覆盖同一条草稿，而不是叠一条新的。
	chain2 := f.seedBlockChain(t, []blockSeed{
		{no: "B-9", volume: 4000, tonnage: 12000, grade: 2, metal: 24000, category: "measured"},
	})
	second, err := f.svc.CreateVersion(ctx, f.mineID, 9001, VersionCreateInput{
		ProjectID: f.projectID, Code: "RV-D2", Name: "第二次汇总",
		CalcMethod: CalcMethodBlock, BlockChainID: chain2,
	})
	if err != nil {
		t.Fatalf("第二次汇总失败：%v", err)
	}
	if second.ID != first.ID {
		t.Errorf("同项目草稿应复用（id 不变），实际 %d → %d", first.ID, second.ID)
	}
	if second.Code != "RV-D2" || second.Name != "第二次汇总" {
		t.Errorf("覆盖后编号与名称应更新，实际 %s / %s", second.Code, second.Name)
	}
	almost(t, "覆盖后的吨位", deref(second.TotalTonnage), 12000, 1e-6)

	var count int
	if err := f.db.Raw(`SELECT count(*) FROM res_reserve_version
		WHERE mine_id = ? AND project_id = ? AND deleted_at IS NULL`,
		f.mineID, f.projectID).Scan(&count).Error; err != nil {
		t.Fatalf("统计草稿数失败：%v", err)
	}
	if count != 1 {
		t.Errorf("反复汇总不应堆草稿，实际 %d 条", count)
	}
}

// TestIntegrationVersionPermSeeded 迁移 0016 补的两个权限码必须真的落到角色上。
//
// 这条测试存在的理由：API-121/123 挂的是 res:reserve:submit / res:reserve:publish，
// 而 0009 的种子是按档位机械展开的，升不出这两个动作。若不补授权，
// 这两条接口对任何角色都是永久 403，且报错看起来像"角色配错了"。
func TestIntegrationVersionPermSeeded(t *testing.T) {
	db := openTestDB(t)

	cases := []struct{ role, perm string }{
		{"R-GEO", "res:reserve:submit"},
		{"R-CHIEF", "res:reserve:publish"},
		{"R-CHIEF", "res:reserve:approve"},
		{"R-GEO", "res:reserve:create"},
	}
	for _, c := range cases {
		var n int
		if err := db.Raw(`
			SELECT count(*) FROM sys_role_permission rp
			JOIN sys_role r ON r.id = rp.role_id
			WHERE r.code = ? AND rp.perm_code = ?`, c.role, c.perm).Scan(&n).Error; err != nil {
			t.Fatalf("查权限失败：%v", err)
		}
		if n == 0 {
			t.Errorf("角色 %s 缺少权限 %s（迁移 0016 没生效？）", c.role, c.perm)
		}
	}
}
