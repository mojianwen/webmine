// dtm_service.go DTM 构网（M4 / F-D01~D03、ALG-17）。
//
// 流程（与设计 FLOW-4 一致）：
//
//	POST /surface/dtms → 校验 → 建 srf_dtm(building) → 提交 surface.dtm.build 任务
//	任务：去重后的点 → ST_DelaunayTriangles → 过滤 → 边界/空洞 → 按 500m 分块
//	      → WMTIN1 编码 → 一个事务写 srf_mesh_chunk + 更新 srf_dtm(ready)
//
// 两个刻意的取舍：
//   - 构网异步：500 万点的 Delaunay 可能跑几十秒，同步接口会撞 HTTP 写超时；
//   - 失败可重试：任务失败时只把 status 置 failed，已写的块在下次重算前先删（幂等），
//     不会出现"半套块 + ready 状态"这种最难排查的组合。
package surface

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"strconv"

	"gorm.io/gorm"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
	"github.com/daoyuntech/webmine/internal/platform/task"
	"github.com/daoyuntech/webmine/pkg/calc"
	"github.com/daoyuntech/webmine/pkg/geom"
)

// TypeDtmBuild 构网任务类型（设计 3.4.3 任务清单：surface.dtm.build，并发 2）。
const TypeDtmBuild = "surface.dtm.build"

// chunkCellSize 分块网格边长（m），设计 4.4.3 写死 500 m。
const chunkCellSize = 500

// previewFaceCap 预览接口面数上限（超过则只回前几块，并置 truncated）。
const previewFaceCap = 100000

// maxRenderFaces 三维整网渲染的三角形硬上限。
//
// 50 万面在 JSON 里约 4 MB（顶点 15 万 × 3 个浮点 + 索引），前端一次解析还能接受；
// 再往上就该走分块按需加载（API-128 + payload），而不是把几十 MB 塞进一个响应体。
const maxRenderFaces = 500000

// ListDtms DTM 列表。
func (s *Service) ListDtms(ctx context.Context, mineID, projectID int64) ([]DtmView, error) {
	rows, err := s.repo.DtmList(ctx, mineID, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]DtmView, 0, len(rows))
	for i := range rows {
		out = append(out, viewOfDtm(&rows[i]))
	}
	return nonNil(out), nil
}

// GetDtm DTM 详情。
func (s *Service) GetDtm(ctx context.Context, mineID, id int64) (*DtmView, error) {
	d, err := s.repo.DtmGet(ctx, mineID, id)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("DTM")
		}
		return nil, err
	}
	v := viewOfDtm(d)
	return &v, nil
}

// DeleteDtm 删除 DTM（取消在飞任务 → 体积结果失格 → 软删元数据 + 硬删分块 + 释放文件引用）。
func (s *Service) DeleteDtm(ctx context.Context, mineID, id int64) error {
	// 先取一次：编号要用来写失效原因，也要在删除前确认它确实存在（避免白跑一趟任务取消）。
	d, err := s.repo.DtmGet(ctx, mineID, id)
	if err != nil {
		if err == ErrNotFound {
			return notFound("DTM")
		}
		return err
	}

	// 分块行会被硬删，引用必须先取出来；删完再查就是空集，文件永远孤悬。
	fileIDs, err := s.repo.ChunkFileIDs(ctx, mineID, id)
	if err != nil {
		return errs.New(errs.CodeInternal, "查询分块引用失败").Wrap(err)
	}

	// 先取消在飞任务：任务队列不看业务表，worker 醒来会对着已删的 DTM 干活，
	// 失败后重试到上限进死信，任务中心里多一条"DTM不存在"——看着像故障，其实是删除的副产品。
	s.cancelTasksForDtm(ctx, mineID, id)

	// 引用它的体积结果置为失效。放在删除之前：这一步要是失败，整个删除就中止，
	// 不会出现"DTM 没了、结果还标着有效"的不可收拾状态。
	if n, err := s.repo.InvalidateVolumesByDtmID(ctx, nil, mineID, id,
		fmt.Sprintf("DTM %s 已删除，本结果失去输入数据", d.Code)); err != nil {
		return errs.New(errs.CodeInternal, "标记体积结果失效失败").Wrap(err)
	} else if n > 0 {
		log.Printf("[webmine][surface] DTM %s 已删除，%d 条体积结果置为失效", d.Code, n)
	}

	// 土方平衡结果同理：它的挖填量就是这块地形上的量，地形没了就没有现行意义。
	// 放在删除之前，与体积结果同一位置——这一步失败就中止删除，
	// 不会出现"DTM 没了、平衡结果还标着有效"的状态。
	if n, err := s.repo.InvalidateBalancesByDtmID(ctx, nil, mineID, id,
		fmt.Sprintf("DTM %s 已删除，本结果失去输入数据", d.Code)); err != nil {
		return errs.New(errs.CodeInternal, "标记土方平衡结果失效失败").Wrap(err)
	} else if n > 0 {
		log.Printf("[webmine][surface] DTM %s 已删除，%d 条土方平衡结果置为失效", d.Code, n)
	}

	if err := s.repo.DtmSoftDelete(ctx, mineID, id); err != nil {
		if err == ErrNotFound {
			return notFound("DTM")
		}
		return err
	}
	s.releaseFiles(ctx, mineID, fileIDs)
	return nil
}

// cancelTasksForDtm 取消该 DTM 名下所有未终结的任务。
//
// 不只构网任务：体积算量任务的参数里也钉着两期 DTM id，DTM 被删后同样会
// 跑失败再重试，是同一类问题，一并处理。失败只记日志——用户已经决定删了，
// 清理队列不该把删除挡住（残留任务最多报一次 10001）。
func (s *Service) cancelTasksForDtm(ctx context.Context, mineID, dtmID int64) {
	if s.tasks == nil {
		return // 单测/降级装配没有任务服务
	}
	value := strconv.FormatInt(dtmID, 10)
	targets := []struct{ taskType, paramKey string }{
		{TypeDtmBuild, "dtmId"},
		{TypeVolumeCalc, "upperDtmId"},
		{TypeVolumeCalc, "lowerDtmId"},
		// 土方平衡任务的参数里也钉着 dtmId（B-05）：漏了这一条，删完 DTM
		// 任务中心会留一条"DTM 不存在"的死信，看着像故障，其实是删除的副产品。
		{TypeBalanceCalc, "dtmId"},
	}
	seen := make(map[int64]bool, 4)
	for _, t := range targets {
		ids, err := s.tasks.PendingByParam(ctx, mineID, t.taskType, t.paramKey, value)
		if err != nil {
			log.Printf("[webmine][surface] 查询 %s 的在飞任务失败 dtm_id=%d: %v", t.taskType, dtmID, err)
			continue
		}
		for _, id := range ids {
			if seen[id] {
				continue // 体积任务同时命中上/下期两个键
			}
			seen[id] = true
			st, err := s.tasks.Cancel(ctx, mineID, id)
			if err != nil {
				log.Printf("[webmine][surface] 取消任务 %d 失败 dtm_id=%d: %v", id, dtmID, err)
				continue
			}
			log.Printf("[webmine][surface] DTM %d 删除前取消任务 %d（%s）→ %s", dtmID, id, t.taskType, st)
		}
	}
}

// ListChunks 分块清单（不含二进制）。
func (s *Service) ListChunks(ctx context.Context, mineID, dtmID int64) ([]ChunkView, error) {
	if _, err := s.repo.DtmGet(ctx, mineID, dtmID); err != nil {
		if err == ErrNotFound {
			return nil, notFound("DTM")
		}
		return nil, err
	}
	rows, err := s.repo.ChunkList(ctx, mineID, dtmID)
	if err != nil {
		return nil, err
	}
	return nonNil(rows), nil
}

// defaultChunkInlineLimit 分块载荷内联上限（设计 4.4.3：≤1 MB 进 bytea，>1 MB 落对象存储）。
//
// 1 MB 不是拍脑袋：PostgreSQL 单行上限 1 GB、TOAST 会把大 bytea 压缩后切片存储，
// 单块 5 万面（约 3.6 MB）走 bytea 会让每次按块读取都触发一次 TOAST 解压，
// 三维加载几十块就是几十次解压。超过 1 MB 交给对象存储直读更划算。
const defaultChunkInlineLimit = 1 << 20

// loadChunkPayload 取分块二进制：内联的直接用，落对象存储的读回来。
//
// 两者都为空说明数据被破坏（表上有 ck_chunk_payload 约束，正常写不进去），
// 这里必须报"载荷缺失"而不是回空切片——空切片会被上层当成"0 个三角形"，
// 表现为体积算出来 0、三维一片空白，排查起来毫无线索。
func (s *Service) loadChunkPayload(ctx context.Context, mineID int64, c *MeshChunk) ([]byte, error) {
	if len(c.Data) > 0 {
		return c.Data, nil
	}
	if c.FileID == nil {
		return nil, errs.New(errs.CodeStorageUnavail,
			fmt.Sprintf("分块 #%d 没有载荷（data 与 file_id 均为空）", c.ChunkNo))
	}
	if s.files == nil {
		return nil, errs.New(errs.CodeStorageUnavail,
			"分块载荷在对象存储中，但文件服务未装配（请检查服务启动装配）")
	}
	f, err := s.files.Get(ctx, mineID, *c.FileID)
	if err != nil {
		return nil, err
	}
	rc, err := s.files.Open(ctx, f)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()

	// 多读 1 字节：既能发现"存储里的对象比元数据记录的长"，也不至于无限读。
	buf, err := io.ReadAll(io.LimitReader(rc, int64(c.ByteSize)+1))
	if err != nil {
		return nil, errs.New(errs.CodeStorageUnavail,
			fmt.Sprintf("读取分块 #%d 载荷失败", c.ChunkNo)).Wrap(err)
	}
	if len(buf) != c.ByteSize {
		return nil, errs.New(errs.CodeStorageUnavail,
			fmt.Sprintf("分块 #%d 载荷长度不符：元数据 %d 字节，实际 %d 字节", c.ChunkNo, c.ByteSize, len(buf)))
	}
	return buf, nil
}

// ChunkPayload 取单个分块的 WMTIN1 字节流（前端/三维端按块加载）。
func (s *Service) ChunkPayload(ctx context.Context, mineID, chunkID int64) (*MeshChunk, []byte, error) {
	c, err := s.repo.ChunkGet(ctx, mineID, chunkID)
	if err != nil {
		if err == ErrNotFound {
			return nil, nil, notFound("三角网分块")
		}
		return nil, nil, err
	}
	payload, err := s.loadChunkPayload(ctx, mineID, c)
	if err != nil {
		return nil, nil, err
	}
	return c, payload, nil
}

// PreviewDtm 合并若干分块成一份网格，供二维/三维快速查看。
func (s *Service) PreviewDtm(ctx context.Context, mineID, dtmID int64) (*PreviewResult, error) {
	d, err := s.repo.DtmGet(ctx, mineID, dtmID)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("DTM")
		}
		return nil, err
	}
	if d.Status != "ready" {
		return nil, errs.New(errs.CodeStateConflict, fmt.Sprintf("DTM 当前状态为 %s，尚不能预览", d.Status))
	}
	chunks, truncated, err := s.repo.ChunksForPreview(ctx, mineID, dtmID, previewFaceCap)
	if err != nil {
		return nil, err
	}

	out := &PreviewResult{Vertices: [][3]float64{}, Faces: [][3]uint32{}, ChunkCount: len(chunks), Truncated: truncated}
	for i := range chunks {
		payload, err := s.loadChunkPayload(ctx, mineID, &chunks[i])
		if err != nil {
			return nil, err
		}
		mesh, _, err := geom.DecodeTin(payload)
		if err != nil {
			return nil, errs.New(errs.CodeStorageUnavail, fmt.Sprintf("分块 #%d 解码失败", chunks[i].ChunkNo)).Wrap(err)
		}
		offset := uint32(len(out.Vertices))
		out.Vertices = append(out.Vertices, mesh.Vertices...)
		for _, f := range mesh.Faces {
			out.Faces = append(out.Faces, [3]uint32{f[0] + offset, f[1] + offset, f[2] + offset})
		}
	}
	return out, nil
}

// dtmMesh 三维渲染用的整网网格（不截断）。
//
// 与 PreviewDtm 的三处刻意差异：
//  1. **不截断**：面数超上限直接报 60001，并说明怎么办（裁剪范围/走分块）。
//     预览给一张缺角的图用户能看出接缝，三维里只会被当成"这块地形本来就没有"。
//  2. **保留原始工程坐标**：坐标归一在前端（frame.ts）。服务端做会引入第二套原点约定，
//     而任何回写都必须是原值。
//  3. **先按 face_count 预算再解码**：分块元数据里已有面数，不必先解一遍 20 MB 二进制
//     再发现超限——那是把一个必然会失败的请求做成"慢失败"。
//
// 顶点**不做跨块合并**：每块自带完整顶点，接缝处两份顶点在同一点上。
// 合并需要全局哈希，而渲染并不需要（法线按面算，索引也只在本块内）。
func (s *Service) dtmMesh(ctx context.Context, mineID, dtmID int64, maxFaces int) (*DtmMeshResult, error) {
	d, err := s.repo.DtmGet(ctx, mineID, dtmID)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("DTM")
		}
		return nil, err
	}
	if d.Status != "ready" {
		return nil, errs.New(errs.CodeStateConflict, fmt.Sprintf(
			"DTM 当前状态为 %s，三维查看需要 ready", d.Status))
	}
	limit := maxFaces
	if limit <= 0 || limit > maxRenderFaces {
		limit = maxRenderFaces
	}
	if d.FaceCount > int64(limit) {
		return nil, dtmTooManyFaces(int64(limit), d.FaceCount)
	}

	chunks, err := s.repo.ChunksByDtm(ctx, mineID, dtmID)
	if err != nil {
		return nil, errs.New(errs.CodeInternal, "查询三角网分块失败").Wrap(err)
	}
	if len(chunks) == 0 {
		// ready 但没有分块：数据本身坏了，比"空地形"更该报出来。
		return nil, errs.New(errs.CodeStateConflict, "该 DTM 没有三角网分块，无法三维渲染")
	}

	out := &DtmMeshResult{
		DtmID: d.ID, Code: d.Code, Name: d.Name, VersionNo: d.VersionNo,
		HasHole: d.HasHole, ZMin: d.ZMin, ZMax: d.ZMax,
		PointCount: d.PointCount, FaceCount: d.FaceCount, ChunkCount: len(chunks),
		Vertices: [][3]float64{}, Faces: [][3]uint32{},
	}
	for i := range chunks {
		payload, err := s.loadChunkPayload(ctx, mineID, &chunks[i])
		if err != nil {
			return nil, err
		}
		mesh, _, err := geom.DecodeTin(payload)
		if err != nil {
			return nil, errs.New(errs.CodeStorageUnavail, fmt.Sprintf("分块 #%d 解码失败", chunks[i].ChunkNo)).Wrap(err)
		}
		// 边解边验：元数据可能落后于实际载荷（例如换过构网实现），
		// 只信元数据的结果就是"响应体 4 MB 起步、最后才超限"。
		if int64(len(out.Faces)+len(mesh.Faces)) > int64(limit) {
			return nil, dtmTooManyFaces(int64(limit), int64(len(out.Faces)+len(mesh.Faces)))
		}
		offset := uint32(len(out.Vertices))
		out.Vertices = append(out.Vertices, mesh.Vertices...)
		for _, f := range mesh.Faces {
			out.Faces = append(out.Faces, [3]uint32{f[0] + offset, f[1] + offset, f[2] + offset})
		}
	}
	return out, nil
}

// dtmTooManyFaces 面数超限的统一话术：只说"太多了"用户不知道下一步做什么。
func dtmTooManyFaces(limit, got int64) error {
	return errs.New(errs.CodeDtmTooMany, fmt.Sprintf(
		"三角面数 %d 超过三维整网渲染上限 %d，请先按范围裁剪出更小的 DTM，或改用分块清单按需加载",
		got, limit))
}

// BuildDtm 受理构网请求：校验 → 建 DTM 记录 → 提交异步任务。
func (s *Service) BuildDtm(ctx context.Context, mineID, userID int64, in BuildRequest) (*BuildResult, error) {
	if e := ValidateBuild(&in); e != nil {
		return nil, e
	}
	mode := in.Mode
	if mode == "" {
		mode = "scatter"
	}

	ps, err := s.repo.PointSetGet(ctx, mineID, in.PointSetID)
	if err != nil {
		if err == ErrNotFound {
			return nil, notFound("点集")
		}
		return nil, err
	}
	n, err := s.repo.PointCountBySet(ctx, mineID, ps.ID, true)
	if err != nil {
		return nil, err
	}
	if n < 3 {
		return nil, errs.New(errs.CodeBadParam, fmt.Sprintf(
			"点集 %q 只有 %d 个有效点，至少需要 3 个不共线的点才能构网", ps.Code, n))
	}
	if int64(n) > s.cfg.MaxDtmPoints {
		return nil, errs.New(errs.CodeDtmTooMany, fmt.Sprintf(
			"点集 %q 有 %d 个点，超过构网上限 %d；请先抽稀或分批构网",
			ps.Code, n, s.cfg.MaxDtmPoints))
	}
	if mode == "inside" {
		ok, err := s.repo.BoundaryValid(ctx, in.BoundaryWKT)
		if err != nil {
			return nil, errs.New(errs.CodeBadParam, "边界 WKT 无法解析").Wrap(err)
		}
		if !ok {
			return nil, errs.New(errs.CodeBadParam, "边界 WKT 不是合法的闭合多边形（POLYGON）")
		}
	}

	versionNo, err := s.repo.NextDtmVersion(ctx, mineID, in.Code)
	if err != nil {
		return nil, err
	}

	params := map[string]any{
		"mode": mode, "maxEdge": in.MaxEdge, "minAngle": in.MinAngle,
		"pointSetCode": ps.Code, "pointSetValid": n,
	}
	if mode == "inside" {
		// 输入边界留在 build_params 里供重试与审计；返回视图时会剔除（可能几十 KB）。
		params["boundaryWkt"] = in.BoundaryWKT
	}
	raw, _ := json.Marshal(params)

	d := &Dtm{
		MineID: mineID, ProjectID: in.ProjectID,
		Code: in.Code, Name: buildName(&in),
		PointSetID: &ps.ID, VersionNo: versionNo,
		BuildMethod: "tin", BuildParams: raw, Status: "building",
		CreatedBy: userID, Version: 1,
	}
	if err := s.repo.DtmCreate(ctx, d); err != nil {
		if isUniqueViolation(err) {
			return nil, errs.New(errs.CodeCodeDup, fmt.Sprintf("DTM 编码 %q 的版本号冲突，请重试", in.Code))
		}
		return nil, err
	}

	res := &BuildResult{DtmID: d.ID, Status: "building"}
	if s.tasks != nil {
		taskID, _, err := s.tasks.Submit(ctx, task.Submit{
			Type: TypeDtmBuild, Title: "DTM 构网：" + d.Code,
			Params:    map[string]any{"dtmId": d.ID},
			ProjectID: in.ProjectID,
			IdemExtra: fmt.Sprintf("%d|%d", d.ID, n),
		})
		if err != nil {
			_ = s.repo.DtmMarkFailed(ctx, mineID, d.ID, "任务提交失败："+err.Error())
			return nil, errs.New(errs.CodeInternal, "构网任务提交失败").Wrap(err)
		}
		res.TaskID = taskID
	}
	return res, nil
}

// ExecuteBuild 同步执行构网（任务处理器与集成测试共用同一入口）。
//
// 失败时不在本函数里改状态：任务层可能还会重试，状态由任务处理器在"最后一次失败"时置 failed。
func (s *Service) ExecuteBuild(ctx context.Context, mineID, dtmID int64, progress func(percent int, stage string)) error {
	report := func(p int, stage string) {
		if progress != nil {
			progress(p, stage)
		}
	}
	report(5, "读取 DTM 与点集")

	d, err := s.repo.DtmGet(ctx, mineID, dtmID)
	if err != nil {
		if err == ErrNotFound {
			return notFound("DTM")
		}
		return err
	}
	if d.PointSetID == nil {
		return errs.New(errs.CodeBadParam, "该 DTM 没有关联点集（裁剪生成的 DTM 不能重新构网）")
	}
	ps, err := s.repo.PointSetGet(ctx, mineID, *d.PointSetID)
	if err != nil {
		if err == ErrNotFound {
			return notFound("点集")
		}
		return err
	}

	params := map[string]any{}
	if len(d.BuildParams) > 0 {
		_ = json.Unmarshal(d.BuildParams, &params)
	}
	boundary := strOf(params["boundaryWkt"])
	maxEdge, _ := params["maxEdge"].(float64)

	report(20, "三角化（PostGIS Delaunay）")
	tris, err := s.repo.DelaunayTriangles(ctx, mineID, ps.ID, boundary)
	if err != nil {
		return errs.New(errs.CodeInternal, "三角化失败").Wrap(err)
	}
	if len(tris) == 0 {
		return errs.New(errs.CodeBadParam, "三角化没有产生任何三角形：点可能不足 3 个，或全部共线")
	}

	verts, faces := buildIndexedMesh(tris)
	report(45, fmt.Sprintf("过滤三角面（%d 个）", len(faces)))
	kept, fst := calc.FilterTinFaces(verts, faces, maxEdge)
	if len(kept) == 0 {
		return errs.New(errs.CodeBadParam, fmt.Sprintf(
			"全部 %d 个三角面都被过滤（最大边长 %.1f m）：点太稀或 maxEdge 设得太小", len(faces), maxEdge))
	}

	report(60, "提取边界与空洞")
	rings, err := calc.BoundaryRings(verts, kept)
	if err != nil {
		return errs.New(errs.CodeDtmHole, "三角网边界不完整（可能存在分叉或自交），请检查散点是否有重复/异常值").Wrap(err)
	}
	outer := rings[0]
	boundaryWKT := geom.PolygonZWKT(verts, outer)
	if boundaryWKT == "" {
		return errs.New(errs.CodeDtmHole, "外边界顶点不足 3 个，无法生成有效边界")
	}

	stats := calc.MeshStats(verts, kept)
	holeArea := 0.0
	for _, r := range rings[1:] {
		holeArea += absFloat(calc.RingArea2D(verts, r))
	}

	report(75, "按 500 m 网格分块")
	chunks := calc.SplitTinChunks(verts, kept, chunkCellSize, s.cfg.DtmChunkSize)
	if len(chunks) == 0 {
		return errs.New(errs.CodeInternal, "分块结果为空（构网内部错误）")
	}

	rows := make([]chunkRow, 0, len(chunks))
	// stored 记录本次新落对象存储的文件引用：事务失败必须把它们释放掉，
	// 否则对象存储里会堆一批没人引用、Purge 也扫不到的孤儿文件。
	stored := make([]int64, 0, 4)
	for _, c := range chunks {
		payload, err := geom.EncodeTin(c.Mesh, uint32(c.No))
		if err != nil {
			s.releaseFiles(ctx, mineID, stored)
			return errs.New(errs.CodeInternal, fmt.Sprintf("分块 #%d 编码失败", c.No)).Wrap(err)
		}
		row := chunkRow{
			MineID: mineID, DtmID: d.ID, ChunkNo: c.No, ChunkX: c.CellX, ChunkY: c.CellY,
			LodLevel: 0, VertexCount: c.Verts, FaceCount: c.Faces,
			ZMin: c.ZMin, ZMax: c.ZMax,
			BBox:     polygonWKT(geom.Polygon2DWKT(c.MinE, c.MinN, c.MaxE, c.MaxN)),
			ByteSize: len(payload),
		}
		// s.files 为 nil 只会发生在没有装配文件服务的单测/降级环境：
		// 此时宁可把大块塞回 bytea，也不能让构网因为"没地方放二进制"而失败。
		if len(payload) > s.cfg.ChunkInlineLimit && s.files != nil {
			f, err := s.files.SaveGenerated(ctx, mineID, d.CreatedBy,
				fmt.Sprintf("%s-chunk-%04d.wmtin", d.Code, c.No), ".wmtin",
				"application/octet-stream", payload, "srf_mesh_chunk", &d.ID)
			if err != nil {
				s.releaseFiles(ctx, mineID, stored)
				return err
			}
			row.FileID = &f.ID
			stored = append(stored, f.ID)
		} else {
			row.Data = payload
		}
		rows = append(rows, row)
	}

	// 旧块的引用要在覆盖前记下来，事务提交后再释放：
	// 反过来的顺序（先释放、再重算）一旦中途失败，旧 DTM 的分块就指向已删对象，
	// 库里看着是 ready、读出来是 500。
	oldFiles, err := s.repo.ChunkFileIDs(ctx, mineID, d.ID)
	if err != nil {
		s.releaseFiles(ctx, mineID, stored)
		return errs.New(errs.CodeInternal, "查询旧分块引用失败").Wrap(err)
	}

	report(90, "写入分块与 DTM 元数据")
	finishParams := map[string]any{
		"mode": strOf(params["mode"]), "maxEdge": maxEdge,
		"minAngle": params["minAngle"], "pointSetCode": ps.Code,
		"pointSetValid": len(verts),
		"area":          stats.Area,
		"filter":        fst,
		"ringCount":     len(rings),
		"holeArea":      round3(holeArea),
	}
	if boundary != "" {
		finishParams["boundaryWkt"] = boundary
	}
	finishRaw, _ := json.Marshal(finishParams)

	holeNote := ""
	if len(rings) > 1 {
		holeNote = fmt.Sprintf("存在 %d 处无三角面区域（合计平面面积 %.2f m²），多为点稀疏或 maxEdge 过滤所致",
			len(rings)-1, holeArea)
	}

	err = s.repo.DB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := s.repo.ChunksDelete(ctx, tx, mineID, d.ID); err != nil {
			return err
		}
		if err := s.repo.ChunksInsert(ctx, tx, rows); err != nil {
			return err
		}
		if err := s.repo.DtmFinish(ctx, tx, mineID, d.ID, dtmFinish{
			PointCount: len(verts), FaceCount: int64(len(kept)), ChunkCount: len(rows),
			ZMin: stats.ZMin, ZMax: stats.ZMax,
			BoundaryWKT: boundaryWKT, BuildParams: finishRaw,
			HasHole: len(rings) > 1, HoleNote: holeNote,
		}); err != nil {
			return err
		}
		// 图形变了，基于这份数据的算量结果同步失格，与 ready 在同一个事务里落定：
		// 分开写会出现"DTM 已 ready、体积结果仍标有效"的窗口，而这个窗口里的
		// 数字恰恰最容易被拿去做报表。按编号失效（覆盖同编号的其它版本）。
		n, err := s.repo.InvalidateVolumesByDtmCode(ctx, tx, mineID, d.Code,
			fmt.Sprintf("DTM %s 已重新构网（版本 %d），本结果基于旧图形", d.Code, d.VersionNo))
		if err != nil {
			return err
		}
		if n > 0 {
			log.Printf("[webmine][surface] DTM %s 重算完成，%d 条体积结果置为失效", d.Code, n)
		}
		// 土方平衡与构网同事务失效：平衡标高是"这块地形的平均值"，
		// 地形重算后那个标高就不再是平衡点，留着有效只会误导。
		bn, err := s.repo.InvalidateBalancesByDtmCode(ctx, tx, mineID, d.Code,
			fmt.Sprintf("DTM %s 已重新构网（版本 %d），本结果基于旧图形", d.Code, d.VersionNo))
		if err != nil {
			return err
		}
		if bn > 0 {
			log.Printf("[webmine][surface] DTM %s 重算完成，%d 条土方平衡结果置为失效", d.Code, bn)
		}
		return nil
	})
	if err != nil {
		s.releaseFiles(ctx, mineID, stored)
		return err
	}
	// 事务已提交、旧块确实被新块替换掉了，这时才可以释放旧引用。
	s.releaseFiles(ctx, mineID, oldFiles)
	report(100, "构网完成")
	return nil
}

// releaseFiles 批量释放分块文件引用（幂等；失败只记日志，不影响业务结果）。
//
// 用 WithoutCancel：任务超时或请求中断时 ctx 已取消，但"刚写完的对象要删掉"
// 这件事仍然必须做——否则每失败一次就多留一批孤儿文件。
func (s *Service) releaseFiles(ctx context.Context, mineID int64, ids []int64) {
	if s.files == nil || len(ids) == 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	for _, id := range ids {
		if err := s.files.Release(ctx, mineID, id); err != nil {
			// 泄漏的文件可以由运维清理，构网失败才是事故，所以这里不向上抛。
			log.Printf("[webmine][surface] 释放分块文件引用失败 file_id=%d mine_id=%d: %v", id, mineID, err)
		}
	}
}

// buildIndexedMesh 把"逐面三个坐标"折成索引网格。
//
// 用坐标三元组做键是精确的：ST_DelaunayTriangles 返回的就是输入顶点的原始值，
// 不做插值，所以同一个顶点在多个面里出现时，float64 位模式完全一致。
func buildIndexedMesh(tris [][3][3]float64) ([][3]float64, [][3]uint32) {
	verts := make([][3]float64, 0, len(tris)*3)
	faces := make([][3]uint32, 0, len(tris))
	index := make(map[[3]float64]uint32, len(tris)*3)
	lookup := func(p [3]float64) uint32 {
		if i, ok := index[p]; ok {
			return i
		}
		i := uint32(len(verts))
		index[p] = i
		verts = append(verts, p)
		return i
	}
	for _, t := range tris {
		a, b, c := lookup(t[0]), lookup(t[1]), lookup(t[2])
		if a == b || b == c || a == c {
			continue // 坐标完全重合的退化面，直接丢
		}
		faces = append(faces, [3]uint32{a, b, c})
	}
	return verts, faces
}

func strOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func round3(v float64) float64 {
	return float64(int64(v*1000+0.5)) / 1000
}
