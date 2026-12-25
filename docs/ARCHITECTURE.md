# Architecture

本文档定义 SpatialCue 的分层依赖、核心原语权属、四组件最小子系统骨架、时钟/规模/信任边界与淘汰决策。所有核心契约均独立于具体头显厂商、渲染引擎、币种、支付渠道与宿主机形态，并以 OpenXR 右手系米制坐标（`+Y` 向上、`-Z` 向前）、`[0, 360)` 角度域、`sha256:` 摘要与字节（`Bytes`）容量单位为唯一基准。

## 分层与单向依赖（DAG）

```text
[1. sc-verify 自动验卡脚手架]
  pack / check：规范化 manifestHash · 外部策略包体上限 · 路径唯一与实文件校验
                          │（CAS 不可变包 + Runtime ABI 版本目标）
                          ▼
[2. edge-host 单二进制离线内核]
  ledger（SQLite WAL 持久 Truth 与熔断） · orchestrator（场次与分轨租约）
  rt_plane（零落盘 HMAC-SHA256 认证 UDP 防撞与 Tier 1 交互房） · api（统一鉴权与并发限流 CAS）
                          │（HTTP 凭据指纹控制收敛 + 独立租约心跳 + HMAC-SHA256 单播 UDP）
                          ▼
[3. device-daemon 头显常驻单进程壳]
  agent（凭据接入 · 单调时钟租约 · LRU 防重放 · 持久 streamEpoch）
  xr_rig / safety_hud（OpenXR 与桌面模拟 · 高优先级安全与队友幽灵层）
  cartridge_runtime（同进程热载与跨卡带 exit 42 干净重启回收）
```

- **依赖方向**：`sc-verify → edge-host → device-daemon`。厂商定位 SDK 与 `T_brand_to_venue` 刚体变换收敛于端侧适配层，严禁泄漏进内核原语；Web 控制台与 CLI 共享同一套鉴权 API，不存业务真相。
- **单合成器与切换回收边界**：当前契约以“常驻运行壳同进程热载体验包”为唯一端侧运行模型；跨卡带切换时优先对运行壳执行 OS 级干净重启以彻底回收显存与全局状态，同卡带连场可直接复用。故障接管依赖看门狗秒级自拉起回 `idle`，不在未经验证前承诺百毫秒硬抢占。

## 核心原语与状态所有权（Truth / Derived / Cache）

| 原语 | 分类 | 唯一所有者（契约锚点） | 约束与重建规则 |
| --- | --- | --- | --- |
| `ExperienceCartridge` | **Truth** | [experience-cartridge.schema.json](../contracts/experience-cartridge.schema.json) `#/$defs/ExperienceCartridge` | 不可变卡带清单；`manifestHash` 为排除自身后的 RFC 8785 JCS 规范化哈希；可选 BCP 47 `supportedLocales`/`localizedTitles` 参与哈希；包体上限由外部策略校验；`runtimeVersion` 为稳定 ABI 版本号 |
| `SpaceZone` | **Truth** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/SpaceZone` | 物理区尺寸、容量与锚点能力（`local_stage` 禁带地图，`shared_venue_origin` 必填逻辑场馆坐标系 `trackingMapId`） |
| `HeadsetRegistration` | **Truth** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/HeadsetRegistration` | 静态登记身份、入网凭证指纹与 `status`（`active` / `revoked`，吊销态必填 `revokedAt` 并在内存即时踢下线） |
| `DeviceTelemetry` | **Cache** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/DeviceTelemetry` | 携带 `bootId` + 单调 `uptimeMs` 与 `cachedManifestHashes`；不含墙钟与 `online`（在线状态由主机单调收包时间戳现算） |
| `SafetyLatch` | **Control Truth** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/SafetyLatch` | 持久化的场馆/区域/单机急停闩锁（与 `hostEpoch`、每机 `desiredGeneration` 游标同库落盘），重启绝不丢失 |
| `AccessGrant` | **Truth** | [access-and-closure.schema.json](../contracts/access-and-closure.schema.json) `#/$defs/AccessGrant` | 设备无关权益，`(issuer, externalOrderRef)` 保证幂等；整券原子预占（`sum(seatCount) >= len(seats)`），预开演中止释放回 `issued` |
| `ShowSession` | **Truth** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/ShowSession` | 唯一场次真相（`grantIds`、`manifestHash`、稳定 `seatIndex` 席位、可选 BCP 47 场次/席位 `locale` 与 `swapHistory`）；`aborted` 仅限开演前（禁带 `startedAt`） |
| `DeviceDesiredState` | **Derived**（Control） | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/DeviceDesiredState` | 按持久 `(hostEpoch, generation)` 排序；活跃态必填 `manifestHash` 与相对 `leaseDurationMs`（可选 BCP 47 `locale` 席位覆盖场次）；`idle`/`emergency_stop` 禁带租约与 `locale`，`running`/`emergency_stop` 禁预载 |
| `LeaseRenewalFrame` | **Control Heartbeat** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/LeaseRenewalFrame` | 独立于 `generation` 递增的周期续期帧，仅匹配当前 `(hostEpoch, generation)` 时刷新端侧单调时钟截止期 |
| `DeviceObservedState` | **Cache** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/DeviceObservedState` | 含 `bootId`、`uptimeMs`、`appliedHostEpoch` 与 `appliedGeneration`；活跃态必填 `activeSessionId`/`activeManifestHash`；`completed` 仅记 `completedSessionId` 防重放 |
| `DevicePoseFrame` | **Cache** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/DevicePoseFrame` | 头显→主机瞬态上行位姿（不含 `zoneId`，含 `streamEpoch`、`uptimeMs`、`trackingState`）；`shared_venue_origin` 必填 `trackingMapId` |
| `SafetyProximityFrame` | **Cache** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/SafetyProximityFrame` | 主机→头显瞬态下行防撞帧（仅按 `trackingMapId` 裁剪 `nearbyPeers` 位置与 `peerTrackingState`，不传派生 `distanceM`） |
| `ClosureRecord` | **Truth** | [access-and-closure.schema.json](../contracts/access-and-closure.schema.json) `#/$defs/ClosureRecord` | 追加式不可篡改账本（含 `manifestHash`、`grantIds`、`seatSwaps`、`startedAt`/`endedAt`）；`faulted` 必填非空 `faultSummary`，不存派生 `elapsedSeconds` |
| 场馆与机群汇总视图 | **Derived** | 内核纯查询投影 | 按上述 Truth 与内存态实时汇总（含 `online` 状态），禁落盘双写 |

## 四组件最小子系统骨架

1. **`spatialcue-core`**：共享契约校验、RFC 8785 JCS `manifestHash` 计算与实时紧凑二进制帧编解码。
2. **`sc-verify`**：确定性验卡 CLI（`pack`/`check`：静态校验、路径唯一性、`entrypoint` 存在性、外部策略包体上限、`minPlayers <= maxPlayers` 与 CAS 实文件哈希校验）。
3. **`edge-host`（单二进制 + SQLite WAL + 本地 CAS 目录）**：
   - `ledger`：持久化全部 Truth、每机 `desiredGeneration` 游标、启动原子递增的 `hostEpoch`、`SafetyLatch` 与账本写入熔断器。
   - `orchestrator`：内存态遥测（主机单调接收时间戳判新鲜度）、场次状态机、场次内热换机门禁、意图物化与独立 `LeaseRenewalFrame` 心跳。
   - `rt_plane`（零落盘）：HMAC-SHA256 认证单播 UDP 空间网格防撞引擎（按 `trackingMapId` 划界，严禁 Wi-Fi 组播，超时驱逐离场设备）与场次内 **Tier 1 纯数据交互房**（权威 `sessionElapsedMs`、原子 `CAS` 实体所有权、有界版本化 KV 黑板与热换机全量快照）。
   - `api`：凭据指纹认证设备控制面、并发上限保护的 HTTP Range CAS 分发、场次隔离房间读写与统一鉴权操作员 API（供给 CLI 与内嵌静态 Web 控制台）。
4. **`device-daemon`（单前景开放 XR 进程）**：`agent`（凭据接入、非阻塞流式 CAS 校验下载、单调时钟租约看门狗、有界 LRU `completedSessionIds`、持久递增 `streamEpoch`）、`xr_rig`/`safety_hud`、`cartridge_runtime`（跨卡带 `exit 42` 干净重启回 `idle`）。

## 时钟域、物理拓扑与失败边界

- **时钟与防重放分离**：RFC 3339 墙钟仅由 `edge-host` 单方签发用于账本审计；租约、续期与新鲜度全部走相对时长与接收方单调时钟。意图变更递增 `(hostEpoch, generation)`；租约续期走 `LeaseRenewalFrame`；`emergency_stop` 无租约过期，须人工显式解除。
- **跨品牌大空间现实**：`trackingMapId` 表示逻辑标定后的场馆坐标系，不同厂商端侧适配层通过标定刚体变换 `T_brand_to_venue` 映射至此坐标系；防撞余量计入跨品牌漂移，超出安全阈值时按 `hardwareProfile` 同构编厅。
- **无线与规模包络（2–200 台设计目标）**：无 $O(N^2)$ P2P 与无云依赖，小店直跑普通主机、大场馆部署有线工控机与多台非重叠信道企业 AP；实时防撞帧采用紧凑二进制单播 UDP 传输。
- **分层 Fail-Closed 与专网认证**：开演/热换前卡带/ABI 兼容、原子预占、区域并发上限与主机侧新鲜 `trackingHealth == ready` 失败阻断本次操作（预开演中止释放 `reserved`）；开演后中止或故障一律经 `ending → closed` 写 `ClosureRecord`，写盘失败则停留在 `ending` 并触发场馆写入熔断。当前一期面向隔离专网，采用 HTTP 凭据指纹与每机独立 32B 密钥认证 HMAC-SHA256 UDP（无传输层加密）；吊销 `HeadsetRegistration.status = revoked` 时即时拒绝控制面请求并销毁 UDP 会话密钥与网格位姿。

## 关键淘汰决策（Why not X）

- 淘汰“墙钟 `leaseExpiresAt` 与端侧 `reportedAt`”：断网 RTC 漂移或归零会击穿租约与新鲜度判定。
- 淘汰“续期递增 `generation` + `(sessionId, generation)` 防重放”：与长场次续期及终态防重放互相死锁。
- 淘汰“无持久化 `hostEpoch` / `desiredGeneration` / `SafetyLatch`”：主机重启会导致活机拒收急停或急停状态蒸发。
- 淘汰“端侧 0 号头显当房主”与“主机内嵌特定 3D 引擎无头房”：前者热换/掉电毁全队，后者把引擎耦死进内核。
- 淘汰“在 `DevicePoseFrame` 中必填 `zoneId`、`DistanceM` 或 `DeviceTelemetry.online`”：前者使离场设备隐身造成碰撞，后两者属冗余派生副本。
- 淘汰“换内容重编整包、无认证 L2 自动信任、ARQ 可靠流传输高频位姿、外部中间件/微服务、原生平板端与自建 AI 3D 编辑器”。
