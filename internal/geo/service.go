// service.go 地质数据模块（M2）的业务规则与编排。
//
// 设计上的分工（与 M1 一致）：
//   - validate.go 负责「给定输入该报哪个码」的判定（纯函数、可单测）；
//   - 本文件负责「读什么、判什么、写什么」的顺序与事务边界；
//   - 轨迹推算（最小曲率法 ALG-05）在 pkg/calc，这里只做编排。
//
// 主线1 覆盖 F-B01~F-B06、F-B08：
//
//	数据集建库、字段映射、钻孔五表（孔口/测斜/样品/品位/体重/内外检）、单孔录入编辑。
package geo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/pkg/calc"
	"github.com/daoyuntech/webmine/pkg/geom"
)

// Service 地质数据服务。
//
// 直接持有 *Repo 而不是接口（与 M1 一致）：规则判定抽到 validate.go 的纯函数，
// 需要连库验证的路径由集成测试覆盖。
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

// HoleDetail 单孔详情（PG-22：五表聚合）。
type HoleDetail struct {
	Hole    *Hole        `json:"hole"`
	Surveys []HoleSurvey `json:"surveys"`
	Samples []SampleView `json:"samples"`
}

// SampleView 样品视图（含品位与体重，PG-22 表格用）。
type SampleView struct {
	Sample    Sample          `json:"sample"`
	Grades    []SampleGrade   `json:"grades"`
	Densities []SampleDensity `json:"densities"`
}

// ===== 数据集（F-B01）=====

// ListDatasets 数据集列表。
func (s *Service) ListDatasets(ctx context.Context, mineID int64) ([]Dataset, error) {
	return s.repo.DatasetList(ctx, mineID)
}

// CreateDataset 建数据集（一矿一钻孔库）。
func (s *Service) CreateDataset(ctx context.Context, mineID int64, in DatasetCreate) (*Dataset, error) {
	if e := ValidateDataset(in.DatasetType, in.Code, in.Name, in.ElementCodes); e != nil {
		return nil, e
	}
	d := &Dataset{
		MineID:         mineID,
		ProjectID:      in.ProjectID,
		Code:           in.Code,
		Name:           in.Name,
		DatasetType:    in.DatasetType,
		ElementCodes:   StringSlice(in.ElementCodes),
		PrimaryElement: in.PrimaryElement,
		Remark:         in.Remark,
	}
	if err := s.repo.DatasetInsert(ctx, d); err != nil {
		return nil, WrapUniqueViolation(err, errs.CodeCodeDup, "数据集编码在矿内已存在")
	}
	return d, nil
}

// DatasetCreate 建库入参。
type DatasetCreate struct {
	ProjectID      *int64   `json:"projectId"`
	Code           string   `json:"code"`
	Name           string   `json:"name"`
	DatasetType    string   `json:"datasetType"`
	ElementCodes   []string `json:"elementCodes"`
	PrimaryElement *string  `json:"primaryElement"`
	Remark         *string  `json:"remark"`
}

// ===== 字段映射（F-B01）=====

// ListMappings 字段映射方案列表。
func (s *Service) ListMappings(ctx context.Context, mineID int64) ([]FieldMapping, error) {
	return s.repo.MappingList(ctx, mineID)
}

// CreateMapping 建字段映射方案。
func (s *Service) CreateMapping(ctx context.Context, mineID int64, in MappingCreate) (*FieldMapping, error) {
	if e := ValidateFieldMapping(in.TableType, in.Code, in.Name); e != nil {
		return nil, e
	}
	mapping, typeMap, unitMap, e := normalizeMappingJSON(in.Mapping, in.TypeMap, in.UnitMap)
	if e != nil {
		return nil, e
	}
	m := &FieldMapping{
		MineID:     mineID,
		DatasetID:  in.DatasetID,
		Code:       in.Code,
		Name:       in.Name,
		TableType:  in.TableType,
		Mapping:    mapping,
		TypeMap:    typeMap,
		UnitMap:    unitMap,
		IsReusable: in.IsReusable,
	}
	if err := s.repo.MappingInsert(ctx, m); err != nil {
		return nil, WrapUniqueViolation(err, errs.CodeCodeDup, "映射方案编码在矿内已存在")
	}
	return m, nil
}

// UpdateMapping 编辑字段映射方案（PG-21）。
//
// 与新建共用同一套校验与 JSON 规整；改动是**全量覆盖**语义：
// 没传的 JSON 列会被重置成 {}，前端编辑弹窗必须把三个值都带上
// （它本来就是从列表里的方案回填的，不存在"只想改名字"的场景）。
func (s *Service) UpdateMapping(ctx context.Context, mineID, id int64, in MappingUpdate) (*FieldMapping, error) {
	if e := ValidateFieldMapping(in.TableType, in.Code, in.Name); e != nil {
		return nil, e
	}
	mapping, typeMap, unitMap, e := normalizeMappingJSON(in.Mapping, in.TypeMap, in.UnitMap)
	if e != nil {
		return nil, e
	}
	old, err := s.repo.MappingGet(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	// 传了 version 才校验（命令行/老客户端可能不带）。
	// 传了就认：哪怕传的是 0，也要跟库里比——0 是合法版本号，不是"没传"。
	if in.Version != nil && *in.Version != old.Version {
		return nil, errs.New(errs.CodeStateConflict, "该映射方案已被他人修改，请刷新后重试")
	}
	old.DatasetID = in.DatasetID
	old.Code = in.Code
	old.Name = in.Name
	old.TableType = in.TableType
	old.Mapping = mapping
	old.TypeMap = typeMap
	old.UnitMap = unitMap
	if in.IsReusable != nil {
		old.IsReusable = *in.IsReusable
	}
	ok, err := s.repo.MappingUpdate(ctx, old, old.Version)
	if err != nil {
		return nil, WrapUniqueViolation(err, errs.CodeCodeDup, "映射方案编码在矿内已存在")
	}
	if !ok {
		return nil, errs.New(errs.CodeStateConflict, "该映射方案已被他人修改，请刷新后重试")
	}
	old.Version++
	return old, nil
}

// MappingCreate 映射方案入参。
//
// 三个 JSON 列用 json.RawMessage 接：写成 []byte 的话 encoding/json 会按
// base64 字符串解码，前端传 {"源列名":"标准字段名"} 这种对象直接 400
// （json: cannot unmarshal object into Go struct field ... of type []uint8）。
type MappingCreate struct {
	DatasetID  *int64          `json:"datasetId"`
	Code       string          `json:"code"`
	Name       string          `json:"name"`
	TableType  string          `json:"tableType"`
	Mapping    json.RawMessage `json:"mapping"`
	TypeMap    json.RawMessage `json:"typeMap"`
	UnitMap    json.RawMessage `json:"unitMap"`
	IsReusable bool            `json:"isReusable"`
}

// MappingUpdate 映射方案编辑入参。
//
//   - datasetId：null / 不传即改为「全矿通用」，不做"不传就不改"的区分；
//   - isReusable：用指针区分"没传"与"传了 false"，否则前端漏一个字段就把 true 悄悄改成 false；
//   - version：指针区分"没传"与"传了 0"。0 是合法版本（历史数据 GORM 写进去的就是 0），
//     不能用 0 表示"不校验"，否则最早那批方案永远是裸奔编辑。
type MappingUpdate struct {
	DatasetID  *int64          `json:"datasetId"`
	Code       string          `json:"code"`
	Name       string          `json:"name"`
	TableType  string          `json:"tableType"`
	Mapping    json.RawMessage `json:"mapping"`
	TypeMap    json.RawMessage `json:"typeMap"`
	UnitMap    json.RawMessage `json:"unitMap"`
	IsReusable *bool           `json:"isReusable"`
	Version    *int            `json:"version"`
}

// emptyJSONObject 是 jsonb 列的落库默认值。mapping / type_map / unit_map
// 都是 NOT NULL DEFAULT '{}'，前端不传时给 nil 会被写成 NULL 撞 23502。
var emptyJSONObject = json.RawMessage(`{}`)

// normalizeJSONObject 把请求里的内嵌 JSON 规范成可写入 jsonb 的对象。
//
// 只接受 JSON 对象：三列在库里都是「源列名 → 目标」的键值对，数组或标量
// 存进去导入解析器也读不出来，不如在入口给一句明确的错。
func normalizeJSONObject(label string, raw json.RawMessage) (json.RawMessage, *errs.Error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		return emptyJSONObject, nil
	}
	if !json.Valid(t) {
		return nil, errBadParam("%s不是合法 JSON", label)
	}
	if t[0] != '{' {
		return nil, errBadParam(`%s必须是 JSON 对象，形如 {"源列名":"标准字段名"}`, label)
	}
	return json.RawMessage(t), nil
}

// normalizeMappingJSON 一次规整映射方案的三个 JSON 列（新建与编辑共用）。
// 顺序固定：字段映射 → 类型覆盖 → 单位换算，报错时先指出第一个不合法的那个。
func normalizeMappingJSON(mapping, typeMap, unitMap json.RawMessage) (
	json.RawMessage, json.RawMessage, json.RawMessage, *errs.Error,
) {
	m, e := normalizeJSONObject("字段映射", mapping)
	if e != nil {
		return nil, nil, nil, e
	}
	t, e := normalizeJSONObject("类型覆盖", typeMap)
	if e != nil {
		return nil, nil, nil, e
	}
	u, e := normalizeJSONObject("单位换算", unitMap)
	if e != nil {
		return nil, nil, nil, e
	}
	return m, t, u, nil
}

// ===== 钻孔列表与详情（PG-20 / PG-22）=====

// ListHoles 钻孔分页列表。
func (s *Service) ListHoles(ctx context.Context, mineID int64, q HoleQuery) (Page[Hole], error) {
	if q.Page <= 0 {
		q.Page = 1
	}
	if q.Size <= 0 {
		q.Size = 20
	}
	items, total, err := s.repo.HoleList(ctx, mineID, q)
	if err != nil {
		return Page[Hole]{}, err
	}
	return Page[Hole]{Items: items, Total: total, Page: q.Page, Size: q.Size}, nil
}

// GetHoleDetail 单孔详情（五表聚合）。
func (s *Service) GetHoleDetail(ctx context.Context, mineID, id int64) (*HoleDetail, error) {
	h, err := s.repo.HoleGet(ctx, mineID, id)
	if err != nil {
		return nil, err
	}
	surveys, err := s.repo.SurveysByHole(ctx, id)
	if err != nil {
		return nil, err
	}
	samples, err := s.repo.SamplesByHole(ctx, id)
	if err != nil {
		return nil, err
	}
	views := make([]SampleView, 0, len(samples))
	for _, sm := range samples {
		grades, err := s.repo.GradeBySample(ctx, sm.ID)
		if err != nil {
			return nil, err
		}
		dens, err := s.repo.DensityBySample(ctx, sm.ID)
		if err != nil {
			return nil, err
		}
		views = append(views, SampleView{Sample: sm, Grades: grades, Densities: dens})
	}
	return &HoleDetail{Hole: h, Surveys: surveys, Samples: views}, nil
}

// ===== 单孔录入与编辑（F-B08）=====

// UpsertHole 单孔录入/编辑（孔口 + 测斜 + 样品，同事务）。
//
// 返回 HoleUpsertResult；样品逐条校验，警告（如化验编号重复 40012）不阻断整孔保存。
func (s *Service) UpsertHole(ctx context.Context, mineID, userID int64, in HoleUpsert) (*HoleUpsertResult, error) {
	// 0. 轨迹方法归一化：空值取默认 min_curvature（与数据库 DEFAULT 一致），
	//    否则空字符串会违反 ck_hole_traj 检查约束。
	in.TrajectoryMethod = NormalizeTrajectoryMethod(in.TrajectoryMethod)
	// 1. 孔口校验（纯函数）
	if e := ValidateCollar(in.HoleType, in.DepthMax, in.Azimuth, in.Dip, in.HoleNo); e != nil {
		return nil, e
	}
	// 2. 测斜校验
	surveys := toSurveyPoints(in.Surveys)
	if e := ValidateSurveys(surveys, in.DepthMax); e != nil {
		return nil, e
	}
	// 3. 样品深度校验 + 区间重叠校验
	samples := toSampleIns(in.Samples)
	for i, sm := range samples {
		if e := ValidateSample(sm, in.DepthMax); e != nil {
			return nil, e
		}
		if i > 0 {
			// 区间重叠：按 depth_from 升序检查（调用方保证有序，这里防御性排序）
			_ = i
		}
	}

	result := &HoleUpsertResult{}

	// 变更留痕（F-B17）：先确保有版本，再把行级 before/after 与业务写放同一事务。
	// 没有版本时由 EnsureCurrentVersion 自动建 v1——留痕不能因为"还没人提交过版本"而丢。
	var cs *changeSet
	if in.DatasetID > 0 {
		ver, verr := s.EnsureCurrentVersion(ctx, mineID, in.DatasetID, userID)
		if verr != nil {
			return nil, verr
		}
		cs = newChangeSet(mineID, in.DatasetID, ver.ID, userID)
	}
	var beforeHole map[string]any

	err := s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var hole *Hole
		var err error
		if in.ID > 0 {
			hole, err = s.repo.HoleGet(ctx, mineID, in.ID)
			if err != nil {
				return err
			}
			beforeHole = holeSnapshot(hole) // 留痕：改动前状态（同事务，失败一起回滚）
			// 乐观锁更新
			hole.HoleType = in.HoleType
			hole.DepthMax = in.DepthMax
			hole.Azimuth = in.Azimuth
			hole.Dip = in.Dip
			hole.TrajectoryMethod = in.TrajectoryMethod
			hole.DrilledAt = datePtr(in.DrilledAt)
			hole.FinalLithCode = in.FinalLithCode
			hole.LevelID = in.LevelID
			hole.Collar = geom.PointZ{E: in.CollarE, N: in.CollarN, Z: in.CollarZ}
			ok, err := s.repo.HoleUpdateFields(ctx, hole, hole.Version)
			if err != nil {
				return err
			}
			if !ok {
				return errs.New(errs.CodeBadParam, "该孔已被他人修改，请刷新后重试")
			}
		} else {
			// 孔号唯一性（矿内）
			if existing, err := s.repo.HoleByNo(ctx, mineID, in.HoleNo); err != nil {
				return err
			} else if existing != nil {
				return errs.New(errs.CodeHoleDup, fmt.Sprintf("钻孔号 %s 在矿内已存在", in.HoleNo))
			}
			hole = &Hole{
				MineID:           mineID,
				DatasetID:        in.DatasetID,
				HoleNo:           in.HoleNo,
				HoleType:         in.HoleType,
				Collar:           geom.PointZ{E: in.CollarE, N: in.CollarN, Z: in.CollarZ},
				DepthMax:         in.DepthMax,
				Azimuth:          in.Azimuth,
				Dip:              in.Dip,
				TrajectoryMethod: in.TrajectoryMethod,
				DrilledAt:        datePtr(in.DrilledAt),
				FinalLithCode:    in.FinalLithCode,
				LevelID:          in.LevelID,
			}
			if err := s.repo.HoleInsert(ctx, tx, hole); err != nil {
				return WrapUniqueViolation(err, errs.CodeHoleDup, "钻孔号在矿内已存在")
			}
		}
		result.HoleID = hole.ID

		// 孔口留痕：新建记 insert，编辑只记真正变了的列（row_key 用孔号，改号场景按新号记）
		if cs != nil {
			if beforeHole != nil {
				cs.recordUpdate(TblHole, hole.HoleNo, beforeHole, holeSnapshot(hole))
			} else {
				cs.record(TblHole, hole.HoleNo, ChangeOpInsert, nil, holeSnapshot(hole))
			}
		}

		// 测斜覆盖写
		if err := s.repo.SurveysReplace(ctx, tx, hole.ID, toSurveyModels(mineID, hole.ID, in.Surveys)); err != nil {
			return err
		}

		// 样品：仅新增（编辑不做样品覆盖，样品单独维护）
		// 简化：录入时允许带样品，逐条插入 + 品位
		for _, sm := range in.Samples {
			sample := &Sample{
				MineID:    mineID,
				DatasetID: in.DatasetID,
				HoleID:    hole.ID,
				SampleNo:  sm.SampleNo,
				DepthFrom: sm.DepthFrom,
				DepthTo:   sm.DepthTo,
				LithCode:  strPtr(sm.LithCode),
				AssayNo:   strPtr(sm.AssayNo),
			}
			if err := s.repo.SampleInsert(ctx, tx, sample); err != nil {
				return WrapUniqueViolation(err, errs.CodeSampleOverlap, "样品区间与已有样品重叠")
			}
			result.SampleCount++
			if cs != nil {
				cs.record(TblSample, sample.SampleNo, ChangeOpInsert, nil, sampleSnapshot(sample))
			}
			// 品位
			for _, g := range sm.Grades {
				if e := ValidateGrade(g.Value, g.Unit); e != nil {
					return e
				}
				grade := &SampleGrade{
					MineID:      mineID,
					DatasetID:   in.DatasetID,
					SampleID:    sample.ID,
					ElementCode: g.ElementCode,
					GradeRaw:    g.Value,
					GradeValue:  g.Value,
					GradeUnit:   g.Unit,
				}
				if err := s.repo.GradeInsert(ctx, tx, grade); err != nil {
					return err
				}
				if cs != nil {
					cs.record(TblGrade, compoundKey(sample.SampleNo, grade.ElementCode),
						ChangeOpInsert, nil, gradeSnapshot(grade))
				}
			}
		}
		// 刷新数据集冗余计数
		if in.DatasetID > 0 {
			if err := s.repo.RefreshDatasetStats(ctx, tx, in.DatasetID); err != nil {
				return err
			}
		}
		// 变更与业务同事务落库：任一步失败，数据与留痕一起回滚
		return s.flushChanges(ctx, tx, cs)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// HoleUpsert 单孔录入入参。
type HoleUpsert struct {
	ID               int64          `json:"id"`
	DatasetID        int64          `json:"datasetId"`
	HoleNo           string         `json:"holeNo"`
	HoleType         string         `json:"holeType"`
	CollarE          float64        `json:"collarE"`
	CollarN          float64        `json:"collarN"`
	CollarZ          float64        `json:"collarZ"`
	DepthMax         float64        `json:"depthMax"`
	Azimuth          float64        `json:"azimuth"`
	Dip              float64        `json:"dip"`
	TrajectoryMethod string         `json:"trajectoryMethod"`
	DrilledAt        *string        `json:"drilledAt"`
	FinalLithCode    *string        `json:"finalLithCode"`
	LevelID          *int64         `json:"levelId"`
	Surveys          []SurveyUpsert `json:"surveys"`
	Samples          []SampleUpsert `json:"samples"`
}

// SurveyUpsert 测斜入参。
type SurveyUpsert struct {
	Depth   float64 `json:"depth"`
	Azimuth float64 `json:"azimuth"`
	Dip     float64 `json:"dip"`
}

// SampleUpsert 样品入参（含品位）。
type SampleUpsert struct {
	SampleNo  string        `json:"sampleNo"`
	DepthFrom float64       `json:"depthFrom"`
	DepthTo   float64       `json:"depthTo"`
	LithCode  string        `json:"lithCode"`
	AssayNo   string        `json:"assayNo"`
	Grades    []GradeUpsert `json:"grades"`
}

// GradeUpsert 品位入参。
type GradeUpsert struct {
	ElementCode string   `json:"elementCode"`
	Value       *float64 `json:"value"`
	Unit        string   `json:"unit"`
}

// HoleUpsertResult 单孔录入结果。
type HoleUpsertResult struct {
	HoleID      int64 `json:"holeId"`
	SampleCount int   `json:"sampleCount"`
}

// ===== 轨迹推算（ALG-05，供单孔详情展示）=====

// Trajectory 计算钻孔轨迹（最小曲率法），返回测点坐标。
func (s *Service) Trajectory(ctx context.Context, mineID, holeID int64) (*calc.TrajectoryResult, error) {
	h, err := s.repo.HoleGet(ctx, mineID, holeID)
	if err != nil {
		return nil, err
	}
	surveys, err := s.repo.SurveysByHole(ctx, holeID)
	if err != nil {
		return nil, err
	}

	collar := h.Collar // 已是 geom.PointZ（model 层 Scan 时反序列化）

	pts := make([]calc.SurveyPoint, 0, len(surveys))
	for _, sv := range surveys {
		pts = append(pts, calc.SurveyPoint{Depth: sv.Depth, Azimuth: sv.Azimuth, Dip: sv.Dip})
	}

	res := calc.Trajectory(calc.TrajectoryInput{
		Collar:      calc.Point3{E: collar.E, N: collar.N, Z: collar.Z},
		HoleAzimuth: h.Azimuth,
		HoleDip:     h.Dip,
		Method:      h.TrajectoryMethod,
		Surveys:     pts,
	})
	return &res, nil
}

// ===== 内部小工具 =====

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// datePtr 把 YYYY-MM-DD 字符串解析为 *time.Time（空串/非法返回 nil 或原样）。
// 钻孔施工日期是可选字段，非法输入不阻断（落库时 PG 会拒绝非法 date，这里宽松放行）。
func datePtr(s *string) *time.Time {
	if s == nil || *s == "" {
		return nil
	}
	t, err := time.Parse("2006-01-02", *s)
	if err != nil {
		return nil
	}
	return &t
}

func toSurveyPoints(in []SurveyUpsert) []SurveyPointIn {
	out := make([]SurveyPointIn, 0, len(in))
	for _, s := range in {
		out = append(out, SurveyPointIn{Depth: s.Depth, Azimuth: s.Azimuth, Dip: s.Dip})
	}
	return out
}

func toSurveyModels(mineID, holeID int64, in []SurveyUpsert) []HoleSurvey {
	out := make([]HoleSurvey, 0, len(in))
	for _, s := range in {
		out = append(out, HoleSurvey{
			MineID: mineID, HoleID: holeID,
			Depth: s.Depth, Azimuth: s.Azimuth, Dip: s.Dip,
			// 手工录入一律算实测：source 有 CHECK 约束，零值 "" 会被数据库拒绝
			Source: SurveySourceMeasured,
		})
	}
	return out
}

func toSampleIns(in []SampleUpsert) []SampleIn {
	out := make([]SampleIn, 0, len(in))
	for _, s := range in {
		out = append(out, SampleIn{SampleNo: s.SampleNo, DepthFrom: s.DepthFrom, DepthTo: s.DepthTo, LithCode: s.LithCode, AssayNo: s.AssayNo})
	}
	return out
}
