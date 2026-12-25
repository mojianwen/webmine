---
name: webmine-threejs
description: Use when changing WebMine Three.js scenes, coordinate transforms, boreholes, terrain, picking, WebGL rendering or GPU resource lifetimes.
---

# 三维开发

以 `web/src/three/` 为入口。先区分几何计算和渲染错误：用已知坐标检查 `frame.ts`、`trajectory.ts` 及对应测试，再检查场景构建和相机。

- 明确世界坐标、局部原点、轴向、高程、单位与垂向缩放。几何、标注和拾取使用同一变换；用大坐标、重合点、空数据和已知距离验证。不要在组件中重复平移。
- 查看 `webgl.ts` 和 `viewer.ts` 的 `createViewer`。按需加载，复用渲染循环与尺寸监听；能力不足时呈现可理解的降级状态。批量对象先量测 draw calls 再决定是否实例化。
- 区分共享与独占资源。替换场景时释放已脱离场景的独占几何、材质和纹理；卸载调用 viewer 的 `dispose()`，清理额外事件与帧回调，不提前释放其他场景仍在使用的资源。
- 在 `web/` 运行 `npm test -- src/three`。真实浏览器用固定样本验证旋转、缩放、拾取、切页重入和重复卸载，记录画面、控制台及资源趋势。只检查 canvas 存在不能证明渲染正确，登录测试也不覆盖 WebGL。
