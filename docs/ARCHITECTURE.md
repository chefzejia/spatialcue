# Architecture

本文档定义 SpatialCue 的确定性骨架、核心原语权属、安全失败边界与待实证技术项。渲染承载方案、传输协议、支付渠道与宿主语言均在 PICO / HTC 真机实证后再锁定，原语契约保持引擎与厂商无关。

## 分层与单向依赖（DAG）

```text
[AI 外部生产流 & Agent 入口]
  Blender / 3D 生成 / 多模态 Agent 产出开放 Experience 包
  Agent CLI / 协议（校验 · 上架 · 巡检 · 读账本）
                      │
                      ▼
[闭环调度与变现内核]（宿主仅是可替换 Shell 壳）
  Experience 托管校验 · AccessGrant（支付/核销/人工/测试解锁）
  DesiredState 声明式设备收敛 · ClosureLedger 不可篡改账本与留念钩子
                      │
                      ▼
[PICO / HTC 极薄运行壳]
  大空间定位体检 · 物理空间安全防撞 · 按 DesiredState 装卸开放体验包
```

- **依赖方向**：`AI 外部生产流 & Agent 入口 → 闭环调度与变现内核 → PICO / HTC 极薄运行壳`。渲染与厂商 SDK 细节严禁泄漏进内核与原语；支付与渠道逻辑只负责签发 `AccessGrant`，不侵入头显运行壳。

## 核心原语与状态所有权（Truth / Derived / Cache）

| 原语 | 分类 | 唯一所有者（契约锚点） | 约束与重建规则 |
| --- | --- | --- | --- |
| `Experience` | **Truth** | [experience-package.schema.json](../contracts/experience-package.schema.json) `#/$defs/ExperiencePackage` | 不可变开放内容包元数据与资产哈希，禁止原地覆写已发布 `releaseId` |
| `HeadsetNode` | **Truth** + **Cache** | [device-reconciliation.schema.json](../contracts/device-reconciliation.schema.json) `#/$defs/HeadsetNode` | 物理贴纸 `deviceId` 与硬件族为 Truth；电量、剩余存储、定位健康度与已缓存包列表为 Cache |
| `AccessGrant` | **Truth** | [access-and-closure.schema.json](../contracts/access-and-closure.schema.json) `#/$defs/AccessGrant` | 统一表达自助支付、团购核销、人工开场与 Agent 测试的短期解锁授权 |
| `DesiredState` | **Truth** | [device-reconciliation.schema.json](../contracts/device-reconciliation.schema.json) `#/$defs/DeviceDesiredState` | 每台头显唯一期望状态，依赖单调递增 `generation` 保证收敛幂等 |
| `ObservedState` | **Cache** | [device-reconciliation.schema.json](../contracts/device-reconciliation.schema.json) `#/$defs/DeviceObservedState` | 头显最新回报的收敛状态，断线重启后由端侧重新上报重建 |
| `SpatialSafetyFrame` | **Cache** | [device-reconciliation.schema.json](../contracts/device-reconciliation.schema.json) `#/$defs/SpatialSafetyFrame` | 最新帧覆盖旧帧、宁丢不重传的物理空间位姿与防撞状态，绝不落盘 |
| `ClosureRecord` | **Truth** | [access-and-closure.schema.json](../contracts/access-and-closure.schema.json) `#/$defs/ClosureRecord` | 追加式运行结果、时长、营收与故障账本（含可选打卡留念钩子） |
| 经营与场地汇总视图 | **Derived** | 纯查询投影（待实现） | 按 `ClosureRecord` 与实时 `HeadsetNode` / `ObservedState` 现算，禁落盘双写 |

## 失败边界与关键决策

- **分层失败语义**：
  - 严格 **Fail-Closed**：`Experience` 哈希或物理空间需求校验失败、`AccessGrant` 无效/过期/重复核销、头显大空间定位异常（`trackingHealth != ready`）、或 `ClosureRecord` 持久化失败 → 阻断开演或阻断核销放行。
  - 实时降级与隔离：实时位姿丢帧或短暂抖动时，头显端按本地安全边界提示防护，不篡改 `AccessGrant` 与 `DesiredState` 真相；可选打卡留念（`SouvenirArtifact`）生成或回传失败仅记录告警，不影响体验完结与设备自动复位。
- **关键决定与淘汰方案（Why not X）**：
  - 淘汰“AI 眼镜与 VR 头显共用一套渲染运行时”：物理能力差异悬殊，首期聚焦团队真机最多的 PICO / HTC 头显阵地。
  - 淘汰“多表命令状态机（prepare/start/pause/handover 各自维护 attempt）”：以单调 `generation` 的声明式 `DesiredState` 收敛替代，天然覆盖断线重连、热换机与完结复位。
  - 淘汰“用可靠有序重传协议（如 KCP）传高频最新位姿”：高频位姿服从最新覆盖旧帧语义，重传反而带来队头阻塞；控制面与实时面严格分清传输语义。
  - 淘汰“换内容重编 APK / 重型可视化编辑器”：AI 生成内容必须通过不可变开放包分钟级热上架。
  - 淘汰“绑定单一宿主形态”：边缘盒、Mac mini 或云边组合仅是运行 Shell，核心契约对 Agent 开箱即用。

## 进入项目后的待实证技术项（Open Decisions）

| 待决项 | 候选方向 | 实证验证方式 |
| --- | --- | --- |
| PICO / HTC 开放内容承载 | WebXR（WebGPU/Three.js）/ Godot 开放包 / 极薄原生或 Unity 开放资产壳 | 真机对比画质、90Hz 帧率、大空间企业 API 兼容与 AI 直接生成内容友好度 |
| 控制面 + 实时面传输 | QUIC / WebTransport 双语义单连接 vs WebSocket + 裸 UDP `seq` 帧 | 弱网与多台同场并发下实测控制延迟、位姿 P99 抖动与头显兼容性 |
| 商业收钱与首轮场景 | 单/双人自助扫码体验舱 vs 快闪微空间 vs 轻人工核销 | 拿真实 3 分钟体验测付费解锁完成率与场间自动复位耗时 |
| 边缘宿主与同步策略 | 实现语言、持久存储及离线营业后的账本云端汇总方式 | 验证断网独立营业与重启恢复一致性 |
| 打卡留念与裂变钩子 | 机内定时截屏/录屏 vs 外置相机拍摄回传 | 评估真实传播率与对主体验性能的开销 |
