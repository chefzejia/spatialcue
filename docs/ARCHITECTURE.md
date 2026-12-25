# Architecture

本文档定义 SpatialCue 的分层依赖、核心原语权属、规模与信任边界、失败语义与淘汰决策。所有核心契约均独立于具体头显厂商、渲染引擎、币种、支付渠道与宿主机形态，并以 OpenXR 右手系米制坐标（`+Y` 向上、`-Z` 向前）、`[0, 360)` 角度域、`sha256:` 摘要与字节（`Bytes`）容量单位为唯一度量基准。

## 分层与单向依赖（DAG）

```text
[1. 外部内容生产与自动验卡脚手架（Verification Harness）]
  外部开发者 / AI Agent 产出不可变强交互卡带
  确定性验卡 CLI：契约与规范化哈希 · 资产唯一性与包体上限 · 模拟与单机压测
                          │（CAS 不可变包 + runtime 版本目标）
                          ▼
[2. 场馆调度内核与内容库（Edge Host）]
  单二进制离线权威服务 + 统一鉴权 API（同时服务 Agent CLI 与零安装 Web 控制台）
  SpaceZone · AccessGrant → ShowSession → DeviceDesiredState · ClosureRecord
  跨场次空间裁剪安全面 · CAS 限流预载与分发
                          │（带租约控制收敛 + 双向分流二进制安全帧）
                          ▼
[3. 头显常驻运行壳（Device Daemon / Ops Shell）]
  入网凭证绑定 · Kiosk 与看门狗自拉起 · CAS 缓存校验 · 定位体检与安全接管
  同进程热载可插拔运行时，永不因内容更新而重编
```

- **依赖方向**：`Verification Harness → Edge Host → Device Daemon`。硬件定位 SDK 与厂商私有能力收敛于 `Device Daemon` 适配层，严禁泄漏进内核原语；支付与核销系统只签发 `AccessGrant`，不侵入场次执行与头显端；Web 控制台不存业务真相，与 Agent CLI 共享同一套鉴权内核 API。
- **单合成器边界**：移动 XR 操作系统同一时刻只允许一个前台合成器持有立体显示。当前契约以“常驻运行壳同进程热载体验包”为唯一端侧运行模型，确保体验切换免重编且安全防护与定位状态不失联；独立外部引擎进程适配在具备经过真机验证的双向安全/定位协议前不纳入现行契约。

## 核心原语与状态所有权（Truth / Derived / Cache）

| 原语 | 分类 | 唯一所有者（契约锚点） | 约束与重建规则 |
| --- | --- | --- | --- |
| `ExperienceCartridge` | **Truth** | [experience-cartridge.schema.json](../contracts/experience-cartridge.schema.json) `#/$defs/ExperienceCartridge` | 不可变卡带清单；`contentHash` 哈希规范排序的 `(path, sha256, bytes)` 资产列表；验卡报告外置引用 `contentHash`，禁原地覆写已发布 `releaseId` |
| `SpaceZone` | **Truth** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/SpaceZone` | 物理区尺寸、容量与锚点能力（`local_stage` 禁带地图，`shared_venue_origin` 必填 `trackingMapId`） |
| `HeadsetRegistration` | **Truth** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/HeadsetRegistration` | 静态设备登记身份与入网凭证指纹（`credentialFingerprint`），在首次遥测前即可落库 |
| `DeviceTelemetry` | **Cache** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/DeviceTelemetry` | 带 `reportedAt` 时间戳的动态心跳（电量、字节余量、已装运行时、定位健康、网络健康与已缓存包），断线过期不可判就绪 |
| `AccessGrant` | **Truth** | [access-and-closure.schema.json](../contracts/access-and-closure.schema.json) `#/$defs/AccessGrant` | 设备无关准入权益，`(issuer, externalOrderRef)` 保证外部回调幂等；开演前预占 `reserved`，预开演中止释放回 `issued` |
| `ShowSession` | **Truth** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/ShowSession` | 场次唯一真相：关联多个 `grantIds`（支持散客拼团）、按稳定 `seatIndex` 绑定设备与 `scenePlacement`、追加 `swapHistory` 热换机审计 |
| `DeviceDesiredState` | **Derived**（端侧 Cache） | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/DeviceDesiredState` | 由内核按 `ShowSession` 与调度策略物化派发，带单调 `generation` 与租约 `leaseExpiresAt`；后台 `preloadReleaseIds` 与运行态解耦且 `running` 期间禁预载 |
| `DeviceObservedState` | **Cache** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/DeviceObservedState` | 端侧上报 `appliedGeneration` 与状态（含终态 `completed` 携带 `completedSessionId`/`completedGeneration` 防重放，以及 `fault` 必填 `errorCode`） |
| `DevicePoseFrame` | **Cache** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/DevicePoseFrame` | 头显→内核瞬态上行位姿帧；`shared_venue_origin` 必填 `trackingMapId`，按 `seq` 最新覆盖旧帧，严禁落盘 |
| `SafetyProximityFrame` | **Cache** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/SafetyProximityFrame` | 内核→头显瞬态下行防撞帧；仅在相同 `trackingMapId` 的 `shared_venue_origin` 空间内做邻近裁剪下发，严禁落盘 |
| `ClosureRecord` | **Truth** | [access-and-closure.schema.json](../contracts/access-and-closure.schema.json) `#/$defs/ClosureRecord` | 追加式不可篡改场次结算账本，记录 `grantIds`、全量参与设备、`seatSwaps` 与起止时间；不存储可派生 `elapsedSeconds` |
| 场馆与机群汇总视图 | **Derived** | 内核纯查询投影 | 按 `ClosureRecord`、`ShowSession`、`HeadsetRegistration`、`DeviceTelemetry` 与 `DeviceObservedState` 现算，禁落盘双写 |

## 规模目标、物理拓扑与信任边界

- **设计包络（2–200 台目标，架构禁阻塞扩展）**：内核采用单二进制离线常电本地服务，不引入 $O(N^2)$ 点对点网状通信或全网广播，也不绑定云端；小规模场馆直跑于普通笔记本或迷你主机，大规模场馆部署于有线网口工控机。具体并发与无线吞吐上限以真机射频实测为准，当前契约仅保留已有真实消费方的最小字段集。
- **大小空间与内容形态统一**：`SpaceZone` 统一 `local_stage` 与 `shared_venue_origin`，`ExperienceCartridge` 统一 `passive` 与 `interactive`。跨机物理防撞只对持有相同 `trackingMapId` 的设备生效，严禁跨地图坐标混算。
- **CAS 去重与限流预载**：资产按 `sha256:` 内容寻址去重（`ContentBlob`），强制 `assets[].path` 唯一、`entrypoint` 命中清单、`sum(bytes) <= maxPackageBytes` 与 `minPlayers <= maxPlayers`，并通过 `DeviceDesiredState.preloadReleaseIds` 在非 `running` 态限流预载，避免挤占在演场次无线带宽。
- **本地信任与认证边界**：局域网二层发现仅用于定位候选地址，绝不直接授予信任；设备入群须通过带外凭证绑定登记 `HeadsetRegistration.credentialFingerprint`。Web 控制台与 Agent CLI 共用同一套需操作员鉴权的内核 API，防止同网段未授权端末签发权益或触发急停。
- **薄外部边界**：支付/POS、团购核销、设备供电防盗、卫生运维及可选云端多店汇总均位于内核之外。

## 失败边界与关键淘汰决策（Why not X）

- **开演前 Fail-Closed（阻断本次）**：卡带资产哈希/路径/包体/`runtime` 版本（与新鲜 `DeviceTelemetry.installedRuntimes` 一一匹配）校验失败、开演前 `AccessGrant` 预占/核销与 `ShowSession` 写入原子事务失败、或 `DeviceTelemetry` 过期/`trackingHealth != ready` 时，必须阻断本次开演（预开演中止时释放 `reserved` 权益回 `issued`）。
- **完结后 Fail-Closed（场馆写入熔断）**：`ClosureRecord` 持久化失败时，场次停留在 `ending`（严禁置为 `closed`），同时触发场馆级写入熔断，阻断一切后续新场次开演与权益核销，直至账本恢复可写。
- **断线、丢包与防重放隔离**：无线抖动（`networkHealth`）独立于空间定位健康度（`trackingHealth`）上报，避免误诊；瞬态位姿丢帧不篡改 `AccessGrant` 与 `ShowSession` 真相。端侧检查 `DeviceDesiredState.leaseExpiresAt` 并持久化已完结的 `(completedSessionId, completedGeneration)`，防止看门狗重启或换下线旧机次日通电时死循环重跑旧场次。
- **已淘汰方案（Why not X）**：
  - 淘汰“每换一部内容就重编整包应用”：阻断分钟级热更新与内容库复用。
  - 淘汰“在未证伪单合成器权限前承诺后台 Daemon 在独立前景 XR Activity 后叠加 3D 安全 HUD”：缺乏 OS 实证支撑，首期收敛于同进程热载壳。
  - 淘汰“`ShowSession` 与 `DeviceDesiredState` 同为 Truth 的双写结构”：字段冗余引发状态分叉，确立 `ShowSession` 为唯一场次真相、`DeviceDesiredState` 为物化派发视图。
  - 淘汰“多表命令状态机（prepare/start/pause/handover 各自维护 attempt）”：以带租约与单调 `generation` 的声明式收敛替代。
  - 淘汰“ARQ 可靠重传流传输高频空间位姿”：引发队头阻塞，必须与控制面隔离。
  - 淘汰“无认证局域网 L2 自动入群信任”：同网段伪造主机可劫持设备或越权急停。
  - 淘汰“200 台头显纯 P2P 互发或全网广播”：$O(N^2)$ 复杂度导致无线崩盘且无常电权威真相。
  - 淘汰“在 `AccessGrant` 中写死设备/币种、在 `ClosureRecord` 中双写 `elapsedSeconds`”：前者阻塞热换机与多区域收款，后者制造冗余派生副本。
  - 淘汰“另建原生平板控制端、强依赖云端 SaaS 或自建 AI 3D 生成器/编辑器”：只守卡带规范、自动验卡脚手架与离线场馆运行底座。
