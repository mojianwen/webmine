// service.go 项目与坐标系模块的业务规则与编排。
//
// 设计上的分工：
//   - validate.go 负责「给定输入该报哪个码」的判定（纯函数、可单测）；
//   - 本文件负责「读什么、判什么、写什么」的顺序与事务边界。
//
// 判据清单（11.2）与本文件的对应关系：
//
//	① 矿山三件套缺失拒绝建项目（30001）→ CreateProject + ResolveProjectBindings
//	② 被引用坐标系禁止原地改（30002）  → guardRefs
//	③ 已知点残差超限拒绝启用（30003）  → ValidateKnownPoints + RequirePassedForActivate
//	④ 单位组合缺系数行（30004）        → CreateUnitScheme
package project

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/kernel/units"
	"github.com/daoyuntech/webmine/pkg/calc"
)

// Service 项目与坐标系服务。
//
// 直接持有 *Repo 而不是接口：M1 的规则判定已经抽到 validate.go 的纯函数里，
// 再套一层 repo 接口只会让"哪些是规则、哪些是 SQL"更难分辨。
// 需要连库验证的路径由 integration_test.go（DSN 门控）覆盖。
type Service struct {
	repo *Repo
}

// NewService 构造服务。
func NewService(repo *Repo) *Service { return &Service{repo: repo} }

// ===== 对外 DTO =====

// Page 分页结果。
type Page[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
	Page  int   `json:"page"`
	Size  int   `json:"size"`
}

// ProjectDetail 项目详情（API-038：含 CRS/基准/单位方案摘要）。
type ProjectDetail struct {
	Project    *Project    `json:"project"`
	CRS        *CRS        `json:"crs"`
	Vdatum     *Vdatum     `json:"vdatum"`
	UnitScheme *UnitScheme `json:"unitScheme"`
}

// CreateProjectResult 新建项目结果。
type CreateProjectResult struct {
	Project *Project `json:"-"`
	// DemotedProjectID 被自动转为 historical 的旧项目 ID（响应 meta 用）。
	DemotedProjectID *int64 `json:"demotedProjectId,omitempty"`
}

// ===== 项目 =====

// ListProjects 项目列表（API-036）。
func (s *Service) ListProjects(ctx context.Context, mineID int64, q ProjectQuery) (Page[Project], error) {
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.Size <= 0 {
		q.Size = 20
	}
	items, total, err := s.repo.ProjectList(ctx, mineID, q)
	if err != nil {
		return Page[Project]{}, err
	}
	return Page[Project]{Items: items, Total: total, Page: q.Page, Size: q.Size}, nil
}

// GetProject 项目详情（API-038）。
func (s *Service) GetProject(ctx context.Context, mineID, id int64) (*ProjectDetail, error) {
	p, err := s.repo.ProjectGet(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	out := &ProjectDetail{Project: p}
	// 三个摘要任取不到都不阻断详情——历史项目可能引用了已被软删的基准，
	// 详情页应照常展示并让前端把缺的项标灰，而不是整个详情 500。
	if c, err := s.repo.CRSGet(ctx, mineID, p.CrsID); err == nil {
		out.CRS = c
	}
	if v, err := s.repo.VdatumGet(ctx, mineID, p.VdatumID); err == nil {
		out.Vdatum = v
	}
	if p.UnitSchemeID != nil {
		if u, err := s.repo.UnitSchemeGet(ctx, mineID, *p.UnitSchemeID); err == nil {
			out.UnitScheme = u
		}
	}
	return out, nil
}

// CreateProject 新建项目（API-037）。
//
// 服务端行为严格按设计 7.3.5 的顺序：
//  1. 校验矿山三件套（30001）；
//  2. 解析三件套：请求优先，缺省继承矿山，并校验归属（不属于本矿 → 20011）；
//  3. 同矿同类型同年度已有 active → 旧项目转 historical 并回传 ID；
//  4. code 缺省时走 prj_code_rule 原子取号；
//  5. 写 prj_project。
func (s *Service) CreateProject(ctx context.Context, mineID, userID int64, in ProjectCreateInput) (*CreateProjectResult, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	mine, err := s.repo.MineBindings(ctx, mineID)
	if err != nil {
		return nil, err
	}
	// ① 三件套（判据①）
	crsID, vdatumID, unitID, err := ResolveProjectBindings(in, mine)
	if err != nil {
		return nil, err
	}
	// ② 归属校验：三件套必须都是本矿的
	if err := s.ensureOwned(ctx, mineID, crsID, vdatumID, unitID); err != nil {
		return nil, err
	}

	out := &CreateProjectResult{}
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// ③ 同矿同类型同年度唯一在办：旧的转 historical
		if old, err := s.repo.ProjectActive(ctx, mineID, in.ProjectType, in.CalcYear); err != nil {
			return err
		} else if old != nil {
			if err := s.repo.ProjectDemote(ctx, tx, mineID, old.ID, userID); err != nil {
				return err
			}
			id := old.ID
			out.DemotedProjectID = &id
		}

		p := &Project{
			MineID: mineID, Code: strings.TrimSpace(in.Code), Name: strings.TrimSpace(in.Name),
			ProjectType: in.ProjectType, CalcYear: in.CalcYear, Status: "active",
			OwnerID: in.OwnerID, CrsID: crsID, VdatumID: vdatumID, UnitSchemeID: unitID,
			StartDate: in.StartDate, CreatedBy: userID, UpdatedBy: userID, Remark: in.Remark,
		}

		// ④ 编号：缺省自动取号，撞唯一键最多重试 3 次（30607 兜底）
		if err := s.insertWithCode(ctx, tx, p, func() (string, error) {
			return s.nextCode(ctx, tx, mineID, "project_no", "", "PRJ", in.CalcYear)
		}); err != nil {
			return err
		}
		out.Project = p
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ensureOwned 校验坐标系/基准/单位方案都属于本矿（否则 20011，不暴露别矿资源是否存在）。
func (s *Service) ensureOwned(ctx context.Context, mineID, crsID, vdatumID int64, unitID *int64) error {
	if _, err := s.repo.CRSGet(ctx, mineID, crsID); err != nil {
		if errors.Is(err, ErrNotFound) {
			e := errs.New(errs.CodeMineDenied, "坐标系不属于该矿山")
			e.Details = map[string]any{"crsId": crsID}
			return e
		}
		return err
	}
	if _, err := s.repo.VdatumGet(ctx, mineID, vdatumID); err != nil {
		if errors.Is(err, ErrNotFound) {
			e := errs.New(errs.CodeMineDenied, "高程基准不属于该矿山")
			e.Details = map[string]any{"vdatumId": vdatumID}
			return e
		}
		return err
	}
	if unitID != nil {
		if _, err := s.repo.UnitSchemeGet(ctx, mineID, *unitID); err != nil {
			if errors.Is(err, ErrNotFound) {
				e := errs.New(errs.CodeMineDenied, "单位方案不属于该矿山")
				e.Details = map[string]any{"unitSchemeId": *unitID}
				return e
			}
			return err
		}
	}
	return nil
}

// insertWithCode 带编号重试的插入。
//
// 为什么重试是必要的而非"运气不好"：NextSeq 保证水位唯一，但同一水位的编号
// 可能早被人工录入占用（用户手工填过 PRJ-2026-001），此时唯一索引会拦下来，
// 继续取下一个水位才是正确做法；连试 3 次仍冲突说明规则本身坏了 → 30607。
func (s *Service) insertWithCode(ctx context.Context, tx *gorm.DB, p *Project, gen func() (string, error)) error {
	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if p.Code == "" {
			code, err := gen()
			if err != nil {
				return err
			}
			p.Code = code
		}
		err := s.repo.ProjectInsert(ctx, tx, p)
		if err == nil {
			return nil
		}
		lastErr = err
		if !isUniqueViolation(err) {
			return err
		}
		// 唯一键冲突：清空自动编号再取一次；人工指定编号则直接报冲突
		if attempt == maxAttempts-1 {
			break
		}
		p.Code = ""
		p.ID = 0
	}
	e := errs.New(errs.CodeCodeRuleBad, "编号生成连续 3 次冲突，请检查编号规则或改用更细的模板")
	e.Details = map[string]any{"lastError": fmt.Sprint(lastErr)}
	return e
}

// nextCode 取下一个业务编号。
func (s *Service) nextCode(ctx context.Context, tx *gorm.DB, mineID int64, ruleType, levelCode, typeCode string, year int) (string, error) {
	if err := CheckCodeRuleType(ruleType); err != nil {
		return "", err
	}
	seq, rule, err := s.repo.NextSeq(ctx, tx, mineID, ruleType)
	if err != nil {
		return "", err
	}
	mineCode, err := s.repo.MineCode(ctx, mineID)
	if err != nil {
		return "", err
	}
	code, warns, err := calc.RenderCode(rule.Template, seq, rule.SeqWidth, CodeVars(levelCode, typeCode, mineCode, year))
	if err != nil {
		if errors.Is(err, calc.ErrTemplateNoSeq) || errors.Is(err, calc.ErrUnknownVar) {
			return "", errCodeRule(map[string]any{
				"ruleId": rule.ID, "template": rule.Template,
			}, err.Error())
		}
		return "", err
	}
	// 溢出只告警不截断（ALG-26）：截断会静默产生重号，比报错危险得多。
	_ = warns
	return code, nil
}

// UpdateProject 改项目（API-039，乐观锁）。
func (s *Service) UpdateProject(ctx context.Context, mineID, userID, id int64, in ProjectUpdateInput) (*Project, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	p, err := s.repo.ProjectGet(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	if p.Status == "archived" {
		e := errs.New(errs.CodeBadParam, "项目已归档，归档后只读，不能再修改")
		e.Details = map[string]any{"projectId": id, "status": p.Status}
		return nil, e
	}
	if in.Name != nil {
		p.Name = strings.TrimSpace(*in.Name)
	}
	if in.OwnerID != nil {
		p.OwnerID = in.OwnerID
	}
	if in.CalcYear != nil {
		p.CalcYear = *in.CalcYear
	}
	if in.Remark != nil {
		p.Remark = in.Remark
	}
	ok, err := s.repo.ProjectUpdateFields(ctx, p, in.Version)
	if err != nil {
		return nil, err
	}
	if !ok {
		e := errs.New(errs.CodeBadParam, "项目已被他人修改，请刷新后重试")
		e.Details = map[string]any{"expectedVersion": in.Version}
		return nil, e
	}
	_ = userID
	return s.repo.ProjectGet(ctx, mineID, id)
}

// ArchiveProject 归档（API-040）：归档后全项目只读。
func (s *Service) ArchiveProject(ctx context.Context, mineID, userID, id int64) (*Project, error) {
	ok, err := s.repo.ProjectArchive(ctx, nil, mineID, id, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		// 要么不存在，要么已经是 archived；先查一次区分，避免把"重复归档"报成 404。
		if _, e := s.repo.ProjectGet(ctx, mineID, id); e != nil {
			return nil, e
		}
		e := errs.New(errs.CodeBadParam, "项目已是归档状态")
		e.Details = map[string]any{"projectId": id}
		return nil, e
	}
	return s.repo.ProjectGet(ctx, mineID, id)
}

// ===== 坐标系 =====

// ListCRS 坐标系列表（API-041）。
func (s *Service) ListCRS(ctx context.Context, mineID int64) ([]CRS, error) {
	return s.repo.CRSList(ctx, mineID)
}

// CRSInputWithPoints 新建坐标系入参 + 可选的已知点校验（API-042）。
type CRSInputWithPoints struct {
	CRSInput
	KnownPoints []KnownPointInput `json:"knownPoints"`
	Tolerance   *Tolerance        `json:"tolerance"`
	// Activate 建完即启用为矿山当前坐标系（启用前必须过已知点校验）。
	Activate bool `json:"activate"`
}

// CreateCRS 新建坐标系（API-042）。
//
// 与 API-043 的分工：本接口只能建**新编码**；想改已有坐标系必须走新建版本。
// 这样 BR-05（不改旧版）在接口层面就是硬约束，而不是靠调用方自觉。
func (s *Service) CreateCRS(ctx context.Context, mineID, userID int64, in CRSInputWithPoints) (*CRS, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	existing, err := s.repo.CRSByCode(ctx, mineID, strings.TrimSpace(in.Code))
	if err != nil {
		return nil, err
	}
	if existing != nil {
		if in.InPlace {
			refs, err := s.repo.CountProjectRefs(ctx, mineID, "crs_id", existing.ID)
			if err != nil {
				return nil, err
			}
			// 判据②
			if err := CheckCRSEditable("坐标系", refs, true); err != nil {
				return nil, err
			}
			return s.applyCRSUpdate(ctx, mineID, userID, existing, in)
		}
		return nil, errBadParam("坐标系编码 %q 已存在；修改请调用「新建版本」接口，不要另起编码", in.Code)
	}

	c, err := s.buildCRS(mineID, userID, in.CRSInput, 1)
	if err != nil {
		return nil, err
	}
	if err := s.repo.CRSInsert(ctx, nil, c); err != nil {
		if isUniqueViolation(err) {
			return nil, errBadParam("坐标系编码 %q 已存在", in.Code)
		}
		return nil, err
	}
	if in.Activate {
		if err := s.activateCRS(ctx, mineID, userID, c, in.KnownPoints, in.Tolerance); err != nil {
			return nil, err
		}
	}
	return s.repo.CRSGet(ctx, mineID, c.ID)
}

// NewCRSVersion 生成新版本（API-043，BR-05）。
func (s *Service) NewCRSVersion(ctx context.Context, mineID, userID, id int64, in CRSInputWithPoints) (*CRS, error) {
	old, err := s.repo.CRSGet(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	refs, err := s.repo.CountProjectRefs(ctx, mineID, "crs_id", old.ID)
	if err != nil {
		return nil, err
	}
	// inPlace=true 表示调用方其实想原地改——被引用就 30002（判据②）
	if err := CheckCRSEditable("坐标系", refs, in.InPlace); err != nil {
		return nil, err
	}
	// 空 body 表示"原样升版"：先从旧行铺底，再用请求里给了的字段覆盖。
	// 不做这一步会出真事故——只传一个新名字时，false_easting 会因为零值被判非法。
	merged := mergeCRSInput(crsInputOf(old), in.CRSInput)
	merged.InPlace = false
	if err := merged.Validate(); err != nil {
		return nil, err
	}
	next := old.Version + 1
	c, err := s.buildCRS(mineID, userID, merged, next)
	if err != nil {
		return nil, err
	}
	// 唯一索引 uq_prj_crs_code 只按 (mine_id, code) 建，同编码不能并存两版，
	// 所以新版本的编码加 -vN 后缀（设计 5.3 与 BR-05 在这里存在冲突，见 README「M1 设计缺口」）。
	c.Code = NextVersionCode(old.Code, next)
	if err := s.repo.CRSInsert(ctx, nil, c); err != nil {
		if isUniqueViolation(err) {
			return nil, errBadParam("新版本编码 %q 冲突，请稍后重试", c.Code)
		}
		return nil, err
	}
	if in.Activate {
		if err := s.activateCRS(ctx, mineID, userID, c, in.KnownPoints, in.Tolerance); err != nil {
			return nil, err
		}
	}
	return s.repo.CRSGet(ctx, mineID, c.ID)
}

// crsInputOf 把库里的行还原成入参形态（升版时的"铺底值"）。
func crsInputOf(c *CRS) CRSInput {
	return CRSInput{
		Code: c.Code, Name: c.Name, EPSG: c.EPSG, ProjString: c.ProjString,
		Ellipsoid: c.Ellipsoid, CentralMeridian: c.CentralMeridian,
		ZoneNo: c.ZoneNo, ZoneWidth: c.ZoneWidth, YContainsZone: c.YContainsZone,
		FalseEasting: c.FalseEasting, FalseNorthing: c.FalseNorthing,
		ScaleFactor: c.ScaleFactor, IsPartitionCRS: c.IsPartitionCRS, IsCurrent: c.IsCurrent,
	}
}

// mergeCRSInput 用 patch 里的非零值覆盖 base。
//
// 语义选择："零值 = 没给"（而不是"显式清空"）。理由：坐标系参数里
// false_easting/scale_factor/zone_no 的零值都没有业务含义，把它们当成
// "用户想把假东改成 0" 只会产生不可用的坐标系。
// 若 patch 只改了 towgs84 而没给 proj 串，则把新 towgs84 写进 base 的 proj 串——
// 否则会出现"校验用新参数、落库还是旧参数"的静默不一致。
func mergeCRSInput(base, patch CRSInput) CRSInput {
	out := base
	if strings.TrimSpace(patch.Code) != "" {
		out.Code = patch.Code
	}
	if strings.TrimSpace(patch.Name) != "" {
		out.Name = patch.Name
	}
	if patch.EPSG != 0 {
		out.EPSG = patch.EPSG
	}
	if strings.TrimSpace(patch.ProjString) != "" {
		out.ProjString = patch.ProjString
	}
	if patch.Ellipsoid != nil {
		out.Ellipsoid = patch.Ellipsoid
	}
	if patch.CentralMeridian != nil {
		out.CentralMeridian = patch.CentralMeridian
	}
	if patch.ZoneNo != nil {
		out.ZoneNo = patch.ZoneNo
	}
	if patch.ZoneWidth != nil {
		out.ZoneWidth = patch.ZoneWidth
	}
	if patch.YContainsZone {
		out.YContainsZone = true
	}
	if patch.FalseEasting != 0 {
		out.FalseEasting = patch.FalseEasting
	}
	if patch.FalseNorthing != 0 {
		out.FalseNorthing = patch.FalseNorthing
	}
	if patch.ScaleFactor != 0 {
		out.ScaleFactor = patch.ScaleFactor
	}
	if patch.IsPartitionCRS {
		out.IsPartitionCRS = true
	}
	if strings.TrimSpace(patch.Towgs84) != "" {
		out.Towgs84 = patch.Towgs84
		if strings.TrimSpace(patch.ProjString) == "" {
			out.ProjString = replaceTowgs84(out.ProjString, patch.Towgs84)
		}
	}
	return out
}

// replaceTowgs84 把 proj 串里的 +towgs84 换掉（没有就追加）。
func replaceTowgs84(proj, val string) string {
	fields := strings.Fields(proj)
	out := make([]string, 0, len(fields)+1)
	replaced := false
	for _, f := range fields {
		if strings.HasPrefix(f, "+towgs84=") {
			out = append(out, "+towgs84="+val)
			replaced = true
			continue
		}
		out = append(out, f)
	}
	if !replaced {
		out = append(out, "+towgs84="+val)
	}
	return strings.Join(out, " ")
}

// buildCRS 把入参转成行对象。
func (s *Service) buildCRS(mineID, userID int64, in CRSInput, version int) (*CRS, error) {
	t, err := calc.ParseTowgs84(in.Towgs84)
	if err != nil {
		if errors.Is(err, calc.ErrThirdDimUnsupported) {
			e := errs.New(errs.CodeOnlyFourPar, calc.ErrThirdDimUnsupported.Reason)
			e.Details = map[string]any{"towgs84": in.Towgs84}
			return nil, e
		}
		return nil, errBadParam("towgs84 解析失败：%v", err)
	}
	_ = t // 四参数在启用时按矿山原点参与已知点校验，这里只做合法性拦截

	scale := in.ScaleFactor
	if scale == 0 {
		scale = 1
	}
	falseE := in.FalseEasting
	if falseE == 0 {
		falseE = 500000
	}
	return &CRS{
		MineID: mineID, Code: strings.TrimSpace(in.Code), Name: strings.TrimSpace(in.Name),
		EPSG: in.EPSG, ProjString: in.ProjString, Ellipsoid: in.Ellipsoid,
		CentralMeridian: in.CentralMeridian, ZoneNo: in.ZoneNo, ZoneWidth: in.ZoneWidth,
		YContainsZone: in.YContainsZone, FalseEasting: falseE, FalseNorthing: in.FalseNorthing,
		ScaleFactor: scale, IsPartitionCRS: in.IsPartitionCRS,
		Version: version, CreatedBy: userID,
	}, nil
}

// applyCRSUpdate 原地改未被引用的坐标系（refs=0 时才可能走到这里）。
func (s *Service) applyCRSUpdate(ctx context.Context, mineID, userID int64, old *CRS, in CRSInputWithPoints) (*CRS, error) {
	upd, err := s.buildCRS(mineID, userID, in.CRSInput, old.Version)
	if err != nil {
		return nil, err
	}
	err = s.repo.DB().WithContext(ctx).Exec(`
		UPDATE prj_crs SET name = ?, epsg = ?, proj_string = ?, ellipsoid = ?, central_meridian = ?,
		       zone_no = ?, zone_width = ?, y_contains_zone = ?, false_easting = ?, false_northing = ?,
		       scale_factor = ?, is_partition_crs = ?, updated_at = now(), version = version + 1
		 WHERE id = ? AND mine_id = ? AND deleted_at IS NULL`,
		upd.Name, upd.EPSG, upd.ProjString, upd.Ellipsoid, upd.CentralMeridian,
		upd.ZoneNo, upd.ZoneWidth, upd.YContainsZone, upd.FalseEasting, upd.FalseNorthing,
		upd.ScaleFactor, upd.IsPartitionCRS, old.ID, mineID).Error
	if err != nil {
		return nil, err
	}
	return s.repo.CRSGet(ctx, mineID, old.ID)
}

// activateCRS 启用为矿山当前坐标系；有已知点时先校验，不通过直接 30003（判据③）。
func (s *Service) activateCRS(ctx context.Context, mineID, userID int64, c *CRS, points []KnownPointInput, tol *Tolerance) error {
	if len(points) > 0 {
		rep, err := s.evaluate(ctx, mineID, c, ValidateKnownPointsInput{
			CrsID: c.ID, KnownPoints: points, Tolerance: tol,
		})
		if err != nil {
			return err
		}
		// 判据③：0.87 m 必须拒绝启用
		if err := RequirePassedForActivate(rep); err != nil {
			return err
		}
	}
	return s.repo.CRSSetCurrent(ctx, nil, mineID, c.ID, userID)
}

// ValidateKnownPoints 已知点残差校验（API-044）。
//
// 不通过时返回 200 + passed=false，只有"点数不足 5"才报 30003（设计 7.3.6 明确选择）。
func (s *Service) ValidateKnownPoints(ctx context.Context, mineID int64, in ValidateKnownPointsInput) (*KnownPointResult, error) {
	c, err := s.repo.CRSGet(ctx, mineID, in.CrsID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			// 设计原文这里写的是 30002/403，但 30002 的语义是"被引用不可改"，
			// 用它表达"坐标系不属于本矿"会让前端误显示"新建版本"提示，故按 20011 处理。
			e := errs.New(errs.CodeMineDenied, "坐标系不属于该矿山")
			e.Details = map[string]any{"crsId": in.CrsID}
			return nil, e
		}
		return nil, err
	}
	return s.evaluate(ctx, mineID, c, in)
}

// evaluate 用坐标系参数跑一遍 ALG-02。
func (s *Service) evaluate(ctx context.Context, mineID int64, c *CRS, in ValidateKnownPointsInput) (*KnownPointResult, error) {
	mine, err := s.repo.MineBindings(ctx, mineID)
	if err != nil {
		return nil, err
	}
	params, err := FourParamsOf(c, mine)
	if err != nil {
		return nil, err
	}
	// 这里只算残差、不下结论：是否允许启用由 activateCRS 里的
	// RequirePassedForActivate 判定（判据③），API-044 则把 passed 交给前端。
	return EvaluateKnownPoints(params, in, mine.OriginX)
}

// FourParamsOf 从坐标系行与矿山主数据组装 ALG-01 四参数。
//
// 参数来源（设计 7.3.7 分支 B）：
//   - 旋转中心 = 矿山本地坐标原点（origin_x/origin_y），绝不能取大地原点；
//   - dx/dy/rz/s 取自 proj 串里的 +towgs84；
//   - dz/rx/ry 非零即 30600（一期不支持三维七参数）。
func FourParamsOf(c *CRS, mine MineBindings) (calc.FourParams, error) {
	if c == nil {
		return calc.FourParams{}, errBadParam("坐标系不存在")
	}
	raw, err := extractTowgs84(c.ProjString)
	if err != nil {
		return calc.FourParams{}, err
	}
	t, err := calc.ParseTowgs84(raw)
	if err != nil {
		if errors.Is(err, calc.ErrThirdDimUnsupported) {
			return calc.FourParams{}, errs.New(errs.CodeOnlyFourPar, calc.ErrThirdDimUnsupported.Reason)
		}
		return calc.FourParams{}, errBadParam("proj 串里的 towgs84 无法解析：%v", err)
	}
	origin := calc.Point2D{E: mine.OriginX, N: mine.OriginY}
	if !t.HasValue {
		return calc.IdentityFourParams(origin), nil
	}
	return calc.FourParams{
		Origin: origin, Dx: t.Dx, Dy: t.Dy,
		RotationArcSec: t.Rz, ScalePPM: t.S,
	}, nil
}

// extractTowgs84 从 proj 串里取出 +towgs84=... 的值（无则返回空串）。
func extractTowgs84(proj string) (string, error) {
	for _, field := range strings.Fields(proj) {
		if strings.HasPrefix(field, "+towgs84=") {
			return strings.TrimPrefix(field, "+towgs84="), nil
		}
	}
	return "", nil
}

// CompareCRSInput 两系对比入参（API-045）。
type CompareCRSInput struct {
	FromCrsID int64         `json:"fromCrsId"`
	ToCrsID   int64         `json:"toCrsId"`
	Points    []CRSPointReq `json:"points"`
}

// ComparePoint 单点对比结果。
type ComparePoint struct {
	Index  int     `json:"index"`
	FromE  float64 `json:"fromE"`
	FromN  float64 `json:"fromN"`
	ToE    float64 `json:"toE"`
	ToN    float64 `json:"toN"`
	DeltaE float64 `json:"deltaE"`
	DeltaN float64 `json:"deltaN"`
	Dist   float64 `json:"dist"`
}

// CompareCRSResult 对比结论。
type CompareCRSResult struct {
	FromCrsID int64          `json:"fromCrsId"`
	ToCrsID   int64          `json:"toCrsId"`
	Count     int            `json:"count"`
	MaxDist   float64        `json:"maxDist"`
	MeanDist  float64        `json:"meanDist"`
	Points    []ComparePoint `json:"points"`
}

// CompareCRS 两系抽样对比（API-045，BR-06：跨系检查建议抽样 ≥ 5 点）。
func (s *Service) CompareCRS(ctx context.Context, mineID int64, in CompareCRSInput) (*CompareCRSResult, error) {
	if len(in.Points) < 5 {
		return nil, errBadParam("抽样对比至少需要 5 个点，当前 %d 个", len(in.Points))
	}
	from, err := s.repo.CRSGet(ctx, mineID, in.FromCrsID)
	if err != nil {
		return nil, err
	}
	to, err := s.repo.CRSGet(ctx, mineID, in.ToCrsID)
	if err != nil {
		return nil, err
	}
	mine, err := s.repo.MineBindings(ctx, mineID)
	if err != nil {
		return nil, err
	}
	fp, err := FourParamsOf(from, mine)
	if err != nil {
		return nil, err
	}
	tp, err := FourParamsOf(to, mine)
	if err != nil {
		return nil, err
	}
	inv := fp.Inverse()

	out := &CompareCRSResult{FromCrsID: from.ID, ToCrsID: to.ID, Count: len(in.Points)}
	var sum float64
	for i, p := range in.Points {
		// 先把点从 from 系退回公共基准（原点系），再进 to 系
		mid := inv.TransformPoint(calc.Point2D{E: p.E, N: p.N})
		got := tp.TransformPoint(mid)
		dE, dN := got.E-p.E, got.N-p.N
		dist := sqrt(dE*dE + dN*dN)
		sum += dist
		if dist > out.MaxDist {
			out.MaxDist = dist
		}
		out.Points = append(out.Points, ComparePoint{
			Index: i + 1, FromE: p.E, FromN: p.N, ToE: got.E, ToN: got.N,
			DeltaE: round3(dE), DeltaN: round3(dN), Dist: round3(dist),
		})
	}
	out.MaxDist = round3(out.MaxDist)
	out.MeanDist = round3(sum / float64(len(in.Points)))
	return out, nil
}

// ===== 高程基准 =====

func (service *Service) SetCurrentVdatum(ctx context.Context, mineID, userID, id int64) (*Vdatum, error) {
	err := service.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return service.repo.VdatumSetCurrent(ctx, tx, mineID, id, userID)
	})
	if err != nil {
		return nil, err
	}
	return service.repo.VdatumGet(ctx, mineID, id)
}

// ListVdatums 基准列表（API-046）。
func (s *Service) ListVdatums(ctx context.Context, mineID int64) ([]Vdatum, error) {
	return s.repo.VdatumList(ctx, mineID)
}

// VdatumInput 新建基准入参（API-047）。
type VdatumInput struct {
	Code             string  `json:"code"`
	Name             string  `json:"name"`
	VdatumType       string  `json:"vdatumType"`
	OffsetToNational float64 `json:"offsetToNational"`
	SetCurrent       bool    `json:"setCurrent"`
}

// CreateVdatum 新建基准（API-047）。
func (s *Service) CreateVdatum(ctx context.Context, mineID, userID int64, in VdatumInput) (*Vdatum, error) {
	if err := CheckVdatum(in.Code, in.Name, in.VdatumType, in.OffsetToNational); err != nil {
		return nil, err
	}
	v := &Vdatum{
		MineID: mineID, Code: strings.TrimSpace(in.Code), Name: strings.TrimSpace(in.Name),
		VdatumType: in.VdatumType, OffsetToNational: in.OffsetToNational, CreatedBy: userID,
	}
	err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.repo.VdatumInsert(ctx, tx, v); err != nil {
			return err
		}
		if in.SetCurrent {
			return s.repo.VdatumSetCurrent(ctx, tx, mineID, v.ID, userID)
		}
		return nil
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, errBadParam("基准编码 %q 已存在", in.Code)
		}
		return nil, err
	}
	return s.repo.VdatumGet(ctx, mineID, v.ID)
}

// ===== 单位方案 =====

// ListUnitSchemes 方案列表（API-048）。
func (s *Service) ListUnitSchemes(ctx context.Context, mineID int64) ([]UnitScheme, error) {
	return s.repo.UnitSchemeList(ctx, mineID)
}

// UnitSchemeInput 新建方案入参（API-049）。
type UnitSchemeInput struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	GradeUnit   string `json:"gradeUnit"`
	OreUnit     string `json:"oreUnit"`
	MetalUnit   string `json:"metalUnit"`
	DensityUnit string `json:"densityUnit"`
	SetCurrent  bool   `json:"setCurrent"`
}

// CreateUnitScheme 新建方案（API-049）。
//
// 判据④：三单位组合在 prj_unit_factor 里没有对应系数行 → 30004（409）。
// 这里刻意"先查系数再落库"——方案存下去但算不了，比报错更难排查。
func (s *Service) CreateUnitScheme(ctx context.Context, mineID, userID int64, in UnitSchemeInput) (*UnitScheme, error) {
	if in.DensityUnit == "" {
		in.DensityUnit = "t/m3"
	}
	if in.OreUnit == "" {
		in.OreUnit = "t"
	}
	// ① 语义 + 枚举（30606 / 10001）
	if err := CheckUnitCombo(in.GradeUnit, in.OreUnit, in.MetalUnit, in.DensityUnit); err != nil {
		return nil, err
	}
	// ② 缺系数行（30004）
	factor, err := s.lookupFactor(ctx, mineID, in.GradeUnit, in.OreUnit, in.MetalUnit)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Code) == "" {
		in.Code = fmt.Sprintf("U-%s-%s-%s", in.GradeUnit, in.OreUnit, in.MetalUnit)
		in.Code = sanitizeCode(in.Code)
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = fmt.Sprintf("品位 %s / 矿石量 %s / 金属量 %s", in.GradeUnit, in.OreUnit, in.MetalUnit)
	}
	u := &UnitScheme{
		MineID: mineID, Code: strings.TrimSpace(in.Code), Name: strings.TrimSpace(in.Name),
		GradeUnit: in.GradeUnit, OreUnit: in.OreUnit, MetalUnit: in.MetalUnit,
		DensityUnit: in.DensityUnit,
		FooterText:  units.FooterText(in.GradeUnit, in.OreUnit, in.MetalUnit, factor, factor.TableVersion),
		CreatedBy:   userID,
	}
	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.repo.UnitSchemeInsert(ctx, tx, u); err != nil {
			return err
		}
		if in.SetCurrent {
			return s.repo.UnitSchemeSetCurrent(ctx, tx, mineID, u.ID, userID)
		}
		return nil
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, errBadParam("方案编码 %q 已存在", in.Code)
		}
		return nil, err
	}
	return s.repo.UnitSchemeGet(ctx, mineID, u.ID)
}

// lookupFactor 在系数矩阵里查一行；缺行 → 30004。
func (s *Service) lookupFactor(ctx context.Context, mineID int64, grade, ore, metal string) (units.Factor, error) {
	rows, err := s.repo.UnitFactors(ctx, mineID)
	if err != nil {
		return units.Factor{}, err
	}
	return LookupFactor(MatrixFrom(rows), grade, ore, metal)
}

// NewUnitSchemeVersion 生成新版本（API-050）：已被引用的方案只能新建版本，不能原地改。
func (s *Service) NewUnitSchemeVersion(ctx context.Context, mineID, userID, id int64, in UnitSchemeInput) (*UnitScheme, error) {
	old, err := s.repo.UnitSchemeGet(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	refs, err := s.repo.CountProjectRefs(ctx, mineID, "unit_scheme_id", old.ID)
	if err != nil {
		return nil, err
	}
	// 沿用同一编码 = 想原地改；被项目引用时按 30002 拒绝（判据②的同类语义）。
	if in.Code != "" && strings.EqualFold(strings.TrimSpace(in.Code), old.Code) {
		if err := CheckCRSEditable("单位方案", refs, true); err != nil {
			return nil, err
		}
		in.Code = ""
	}
	if in.GradeUnit == "" {
		in.GradeUnit = old.GradeUnit
	}
	if in.OreUnit == "" {
		in.OreUnit = old.OreUnit
	}
	if in.MetalUnit == "" {
		in.MetalUnit = old.MetalUnit
	}
	if in.DensityUnit == "" {
		in.DensityUnit = old.DensityUnit
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = old.Name
	}
	if in.Code == "" {
		in.Code = NextVersionCode(old.Code, old.Version+1)
	}
	return s.CreateUnitScheme(ctx, mineID, userID, in)
}

// UnitFactorsResult 系数矩阵返回体（API-051）。
type UnitFactorsResult struct {
	Items        []UnitFactor `json:"items"`
	TableVersion int          `json:"tableVersion"`
	FooterText   string       `json:"footerText"`
	FactorText   string       `json:"factorText"`
}

// UnitFactors 换算系数矩阵（API-051）。
func (s *Service) UnitFactors(ctx context.Context, mineID, id int64) (*UnitFactorsResult, error) {
	u, err := s.repo.UnitSchemeGet(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	rows, err := s.repo.UnitFactors(ctx, mineID)
	if err != nil {
		return nil, err
	}
	m := MatrixFrom(rows)
	out := &UnitFactorsResult{Items: rows, TableVersion: m.Version()}
	if f, err := m.Lookup(u.GradeUnit, u.OreUnit, u.MetalUnit); err == nil {
		out.FooterText = units.FooterText(u.GradeUnit, u.OreUnit, u.MetalUnit, f, m.Version())
		out.FactorText = units.FormatFactor(f.Factor)
	}
	return out, nil
}

// ===== 图层 =====

// ListLayers 图层字典（API-052）。
func (s *Service) ListLayers(ctx context.Context, mineID int64, discipline string) ([]Layer, error) {
	return s.repo.LayerList(ctx, mineID, discipline)
}

// CreateLayer 新建图层（API-053）。
func (s *Service) CreateLayer(ctx context.Context, mineID, userID int64, in LayerInput) (*Layer, error) {
	if err := in.Validate(true); err != nil {
		return nil, err
	}
	l := &Layer{
		MineID: mineID, LayerCode: strings.TrimSpace(in.LayerCode),
		LayerName: strings.TrimSpace(in.LayerName), Discipline: defaultStr(in.Discipline, "general"),
		ColorRGB: 16777215, LineType: "CONTINUOUS", CreatedBy: userID,
	}
	if in.ColorRGB != nil {
		l.ColorRGB = *in.ColorRGB
	}
	if in.LineType != nil {
		l.LineType = *in.LineType
	}
	if in.LineWeight != nil {
		l.LineWeight = *in.LineWeight
	}
	if in.SortNo != nil {
		l.SortNo = *in.SortNo
	}
	l.InLegend = true
	if in.InLegend != nil {
		l.InLegend = *in.InLegend
	}
	l.IsActive = true
	if in.IsActive != nil {
		l.IsActive = *in.IsActive
	}
	if err := s.repo.LayerInsert(ctx, l); err != nil {
		if isUniqueViolation(err) {
			return nil, errBadParam("图层代号 %q 已存在", in.LayerCode)
		}
		return nil, err
	}
	return l, nil
}

// UpdateLayer 改图层（API-054）。
func (s *Service) UpdateLayer(ctx context.Context, mineID, userID, id int64, in LayerInput) (*Layer, error) {
	if err := in.Validate(false); err != nil {
		return nil, err
	}
	l, err := s.repo.LayerGet(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	if in.LayerName != "" {
		if len(in.LayerName) > 128 {
			return nil, errBadParam("图层中文名长度 ≤ 128")
		}
		l.LayerName = strings.TrimSpace(in.LayerName)
	}
	if in.Discipline != "" {
		l.Discipline = in.Discipline
	}
	if in.ColorRGB != nil {
		l.ColorRGB = *in.ColorRGB
	}
	if in.LineType != nil {
		l.LineType = *in.LineType
	}
	if in.LineWeight != nil {
		l.LineWeight = *in.LineWeight
	}
	if in.SortNo != nil {
		l.SortNo = *in.SortNo
	}
	if in.InLegend != nil {
		l.InLegend = *in.InLegend
	}
	if in.IsActive != nil {
		l.IsActive = *in.IsActive
	}
	_ = userID
	if err := s.repo.LayerUpdate(ctx, l); err != nil {
		return nil, err
	}
	return s.repo.LayerGet(ctx, mineID, id)
}

// ListLayerMaps 映射方案列表（API-055）。
func (s *Service) ListLayerMaps(ctx context.Context, mineID int64, code string) ([]LayerMap, error) {
	return s.repo.LayerMapList(ctx, mineID, code)
}

// SaveLayerMap 保存映射（API-056）。
func (s *Service) SaveLayerMap(ctx context.Context, mineID, userID int64, in LayerMapInput) (*LayerMap, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	// 目标图层必须属于本矿，否则会在导入时把要素挂到别矿的图层上。
	if _, err := s.repo.LayerGet(ctx, mineID, in.LayerID); err != nil {
		if errors.Is(err, ErrNotFound) {
			e := errs.New(errs.CodeMineDenied, "目标图层不属于该矿山")
			e.Details = map[string]any{"layerId": in.LayerID}
			return nil, e
		}
		return nil, err
	}
	m := &LayerMap{
		MineID: mineID, Code: strings.TrimSpace(in.Code), Name: strings.TrimSpace(in.Name),
		Direction: defaultStr(in.Direction, "in"), SrcLayer: strings.TrimSpace(in.SrcLayer),
		LayerID: in.LayerID, EntityTypes: in.EntityTypes, UnitScale: in.UnitScale,
		CreatedBy: userID,
	}
	m.Version = 1
	if err := s.repo.LayerMapInsert(ctx, m); err != nil {
		if isUniqueViolation(err) {
			return nil, errBadParam("该方案下源图层 %q 的映射已存在", in.SrcLayer)
		}
		return nil, err
	}
	return m, nil
}

// ===== 中段 =====

func (service *Service) UpdateLayerMap(ctx context.Context, mineID, id int64, version int, input LayerMapInput) (*LayerMap, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	if _, err := service.repo.LayerGet(ctx, mineID, input.LayerID); err != nil {
		return nil, err
	}
	var mapping LayerMap
	err := service.updateConfig(ctx, &mapping, mineID, id, version, map[string]any{
		"code": strings.TrimSpace(input.Code), "name": strings.TrimSpace(input.Name), "direction": input.Direction,
		"src_layer": strings.TrimSpace(input.SrcLayer), "layer_id": input.LayerID, "entity_types": input.EntityTypes, "unit_scale": input.UnitScale,
	})
	if err != nil {
		return nil, err
	}
	return &mapping, nil
}

func (service *Service) UpdateLevel(ctx context.Context, mineID, id int64, version int, input LevelInput) (*Level, error) {
	if err := input.Validate(); err != nil {
		return nil, err
	}
	fields := map[string]any{"code": strings.TrimSpace(input.Code), "name": strings.TrimSpace(input.Name), "elevation": input.Elevation}
	if input.LevelType != "" {
		fields["level_type"] = input.LevelType
	}
	if input.SortNo != nil {
		fields["sort_no"] = *input.SortNo
	}
	if input.IsActive != nil {
		fields["is_active"] = *input.IsActive
	}
	var level Level
	if err := service.updateConfig(ctx, &level, mineID, id, version, fields); err != nil {
		return nil, err
	}
	return &level, nil
}

func (service *Service) updateConfig(ctx context.Context, target any, mineID, id int64, version int, fields map[string]any) error {
	if version < 0 {
		return errBadParam("请提供当前记录版本号")
	}
	updated, err := service.repo.updateConfig(ctx, target, mineID, id, version, fields)
	if isUniqueViolation(err) {
		return errBadParam("中段编号或方案下的源图层已存在")
	}
	if err != nil {
		return err
	}
	if !updated {
		return errs.New(errs.CodeStateConflict, "记录已变更或不可用，请刷新后重试")
	}
	return nil
}

// ListLevels 中段列表（API-057）：按标高数值排序。
func (s *Service) ListLevels(ctx context.Context, mineID int64) ([]Level, error) {
	return s.repo.LevelList(ctx, mineID)
}

// CreateLevel 新建中段（API-058）。
func (s *Service) CreateLevel(ctx context.Context, mineID, userID int64, in LevelInput) (*Level, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	lt := in.LevelType
	if lt == "" {
		lt = "level"
	}
	l := &Level{
		MineID: mineID, Code: strings.TrimSpace(in.Code), Name: strings.TrimSpace(in.Name),
		Elevation: in.Elevation, LevelType: lt, CreatedBy: userID, IsActive: true,
	}
	if in.SortNo != nil {
		l.SortNo = *in.SortNo
	}
	if in.IsActive != nil {
		l.IsActive = *in.IsActive
	}
	l.Version = 1
	if err := s.repo.LevelInsert(ctx, l); err != nil {
		if isUniqueViolation(err) {
			return nil, errBadParam("中段代号 %q 已存在", in.Code)
		}
		return nil, err
	}
	return l, nil
}

// ===== 编号规则 =====

// ListCodeRules 编号规则列表（API-059）。
func (s *Service) ListCodeRules(ctx context.Context, mineID int64) ([]CodeRule, error) {
	return s.repo.CodeRuleList(ctx, mineID)
}

// UpdateCodeRule 改模板与流水水位（API-060）：水位只增不减。
func (s *Service) UpdateCodeRule(ctx context.Context, mineID, userID, id int64, in CodeRuleInput) (*CodeRule, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	cur, err := s.repo.CodeRuleGet(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{}
	if in.Template != nil {
		fields["template"] = strings.TrimSpace(*in.Template)
	}
	if in.SeqWidth != nil {
		fields["seq_width"] = *in.SeqWidth
	}
	if in.ResetScope != nil {
		fields["reset_scope"] = *in.ResetScope
	}
	if in.CurrentSeq != nil {
		if *in.CurrentSeq < cur.CurrentSeq && !in.ConfirmReset {
			e := errs.New(errs.CodeCodeRuleBad,
				fmt.Sprintf("流水水位只增不减：当前 %d，不允许改成 %d（确需重置请显式确认）",
					cur.CurrentSeq, *in.CurrentSeq))
			e.Details = map[string]any{"currentSeq": cur.CurrentSeq, "requested": *in.CurrentSeq}
			return nil, e
		}
		fields["current_seq"] = *in.CurrentSeq
	}
	if err := s.repo.CodeRuleUpdate(ctx, nil, id, mineID, fields); err != nil {
		return nil, err
	}
	// 模板变了就刷新样例（PG-14 用它实时预览）
	after, err := s.repo.CodeRuleGet(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	mineCode, _ := s.repo.MineCode(ctx, mineID)
	sample, _, err := calc.RenderCode(after.Template, after.CurrentSeq+1, after.SeqWidth,
		CodeVars("1400", "KC", mineCode, time.Now().Year()))
	if err == nil {
		_ = s.repo.CodeRuleUpdate(ctx, nil, id, mineID, map[string]any{"sample": sample})
		after.Sample = &sample
	}
	_ = userID
	return after, nil
}

// ===== 纯工具（可单测）=====

// NextVersionCode 生成新版本的编码。
//
// 为什么需要它：uq_prj_crs_code 与 uq_prj_unit_scheme_code 都只按 (mine_id, code) 建唯一索引，
// 同一编码不允许并存两版；而 BR-05 要求"改坐标系必须新建版本"。
// 折中办法是新版本编码加 -vN 后缀，语义仍是"同一坐标系的不同版本"。
func NextVersionCode(code string, version int) string {
	base := strings.TrimSpace(code)
	// 先剥掉已有的 -vN，避免连续升版变成 CODE-v2-v3
	if i := strings.LastIndex(base, "-v"); i > 0 {
		if _, err := strconv.Atoi(base[i+2:]); err == nil {
			base = base[:i]
		}
	}
	return fmt.Sprintf("%s-v%d", base, version)
}

// sanitizeCode 把编码里的非法字符换成 -（编码会出现在报表与导出文件名里）。
func sanitizeCode(s string) string {
	repl := func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '-' || r == '_' || r == '/':
			return r
		case r == '.':
			return '-'
		default:
			return '-'
		}
	}
	return strings.Map(repl, s)
}

func defaultStr(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func sqrt(v float64) float64 { return math.Sqrt(math.Max(v, 0)) }
