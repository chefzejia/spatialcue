# Architecture

本文档定义 SpatialCue 的分层依赖、核心原语权属、规模不变量、失败边界与淘汰决策。所有契约均独立于具体头显厂商、渲染引擎、币种、支付渠道与宿主机形态。

## 分层与单向依赖（DAG）

```text
[1. 外部内容生产与自动验卡脚手架（Verification Harness）]
  外部开发者 / AI Agent 产出不可变强交互卡带
  确定性验卡 CLI：契约/哈希 · 预算/坐标 · Headless 模拟 · 单机真机压测
                          │（CAS 不可变包 + runtime 兼容性声明）
                          ▼
[2. 场馆调度内核与内容库（Edge Host）]
  单二进制离线权威服务 + 统一 API（同时服务 Agent CLI 与零安装 Web 控制台）
  SpaceZone · AccessGrant → ShowSession → DeviceDesiredState · ClosureLedger
  跨场次空间裁剪安全面 O(1) · 场次隔离不透明交互总线 · CAS 限流分发
                          │（控制收敛 + 二进制安全帧 + 场次中继）
                          ▼
[3. 头显常驻运营壳（Device Daemon / Ops Shell）]
  零配置入网 · Kiosk 与看门狗自拉起 · CAS 缓存校验 · 定位体检与安全接管
  永不因内容更新而重编，对外暴露极薄 Guest 协议
                          │（OS 边界：GuestSessionContext + 本地控制/总线）
                          ▼
[4. 可插拔强交互运行时（Pluggable Experience Runtime / Guest）]
  受管运行交互或观赏卡带，通过标准 OpenXR 输入与抽象空间原点接入场次
```

- **依赖方向**：`Verification Harness → Edge Host → Device Daemon → Guest Runtime`。硬件定位 SDK 与厂商私有能力收敛于 `Device Daemon` 适配层，严禁泄漏进内核原语；支付与核销系统只签发 `AccessGrant`，不侵入场次执行与头显端；Web 控制台不存业务真相，与 Agent CLI 共享同一套内核 API。
- **OS 边界与单合成器切分**：头显操作系统同一时刻只允许一个前台 XR 合成器持有立体显示。因此引擎无关契约画在 `Device Daemon ↔ Guest` 边界而非资产格式层：同引擎热载轨可在常驻运营壳进程内秒级装卸体验包；外部独立引擎轨则以“后台常驻 Daemon 服务 + 前台受管 Guest Activity”协作，完结或异常时由 Daemon 自动接管复位。

## 核心原语与状态所有权（Truth / Derived / Cache）

| 原语 | 分类 | 唯一所有者（契约锚点） | 约束与重建规则 |
| --- | --- | --- | --- |
| `ExperienceCartridge` | **Truth** | [experience-cartridge.schema.json](../contracts/experience-cartridge.schema.json) `#/$defs/ExperienceCartridge` | 不可变卡带元数据、OpenXR 输入画像、预算、`runtime` 目标与资产哈希；禁原地覆写已发布 `releaseId` |
| `SpaceZone` | **Truth** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/SpaceZone` | 物理区尺寸、容量与锚点能力（`local_stage` 或 `shared_venue_origin`），统一大小空间调度 |
| `HeadsetNode` | **Truth** + **Cache** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/HeadsetNode` | `deviceId` 与 `hardwareProfile` 为 Truth；已装运行时、电量、热状态、剩余存储、定位健康、网络健康与已缓存包为 Cache |
| `AccessGrant` | **Truth** | [access-and-closure.schema.json](../contracts/access-and-closure.schema.json) `#/$defs/AccessGrant` | 设备无关的外部准入权益与座位数，使用 `MoneyAmount`（最小单位 + ISO 币种），不绑定具体设备 |
| `ShowSession` | **Truth** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/ShowSession` | 运行期场次编组、齐备起跑屏障与成员设备真相；支持运行中热换机而不篡改 `AccessGrant` |
| `DeviceDesiredState` | **Truth** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/DeviceDesiredState` | 每台头显唯一期望状态，依赖单调递增 `generation` 保证收敛幂等；由内核按 `ShowSession` 派发并端侧持久化最近合法副本 |
| `DeviceObservedState` | **Cache** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/DeviceObservedState` | 头显最新回报的 `appliedGeneration` 与运行态，断线重启后由端侧重新上报重建 |
| `SpatialSafetyFrame` | **Cache** | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/SpatialSafetyFrame` | 按 `seq` 最新覆盖旧帧、宁丢不重传的物理空间防撞帧，严禁落盘 |
| `GuestSessionContext` | **Derived**（边界契约） | [venue-orchestration.schema.json](../contracts/venue-orchestration.schema.json) `#/$defs/GuestSessionContext` | 由 `ShowSession` 与 `SpaceZone` 现算下发给 Guest 运行时的只读启动上下文，不独立持久化 |
| `ClosureRecord` | **Truth** | [access-and-closure.schema.json](../contracts/access-and-closure.schema.json) `#/$defs/ClosureRecord` | 追加式不可篡改场次结算、实际参与设备列表（含热换机记录）与故障账本，附可选外部产物引用 `ExternalArtifactRef` |
| 场馆与机群汇总视图 | **Derived** | 内核纯查询投影 | 按 `ClosureRecord`、`ShowSession`、`HeadsetNode` 与 `DeviceObservedState` 现算，禁落盘双写 |

## 规模与物理拓扑不变量（2–200 台统一）

- **离线自治本地 Edge Host + 零安装 Web 控制台**：内核为单二进制常电本地服务，小场馆可直跑于普通笔记本或迷你主机，200 台大场馆部署于有线网口工控机，软件零分叉。现场工作人员使用任意手机、平板或前台电脑浏览器访问内置 Web 控制台即可完成巡检、编组、开演、热换机与急停，不另建原生控制端 App。
- **大小空间与内容形态统一**：`SpaceZone` 通过 `local_stage` 与 `shared_venue_origin`（可选物理标定地图 `trackingMapId`）统一单人微舱与多人大空间，零特判分支。`ExperienceCartridge` 通过 `interactionModel`（`passive` / `interactive`）与 `openxrInputProfiles` 统一观赏与强交互体验。
- **安全面与交互总线正交分流**：跨场次物理安全面（`SpatialSafetyFrame`）由内核按空间网格裁剪，每台头显仅接收邻近人员位姿，单机带宽恒定 $O(1)$；场次内强交互同步走内核分配的隔离房间中继（`sessionBusEndpoint`），负载对内核完全不透明，确保 200 台并发拆解为多个互不干扰的小房间。
- **CAS 增量分发与零配置入网**：资产按 `sha256` 去重缓存（`ContentBlob`），预载走并发限流调度（`preloadReleaseIds`），严禁多机全量拉包挤占在演场次无线带宽；新机首装运营壳后通过局域网二层发现与三层静态地址/配置二维码双通道入群。
- **薄外部边界**：支付/POS、团购核销、设备供电防盗、卫生运维及可选云端多店汇总均位于内核之外，内核仅保留 `AccessGrant` 签发入口、`ExternalArtifactRef` 引用与离线账本异步导出边界。

## 失败边界与关键淘汰决策（Why not X）

- **严格 Fail-Closed**：卡带资产哈希/资源预算/`runtime` 兼容性校验失败、`AccessGrant` 无效/过期/重复核销、头显 `trackingHealth != ready`、或 `ClosureRecord` 持久写入失败时，必须阻断开演或阻断核销放行。
- **显式隔离与降级**：瞬态位姿丢帧与无线抖动（`networkHealth`）独立于空间定位健康度（`trackingHealth`）上报，避免把网络丢包误诊为定位故障，且绝不篡改 `AccessGrant` 与 `ShowSession` 真相；可选 `ExternalArtifactRef` 失败仅记录告警，不影响完结与设备自动复位。常驻看门狗负责在运行壳或 Guest 崩溃后拉起并按本地已落盘的最新 `DeviceDesiredState` 收敛。
- **已淘汰方案（Why not X）**：
  - 淘汰“每换一部内容就重编整包应用”：阻断分钟级热更新与内容库复用，破坏长期可维护性。
  - 淘汰“在资产格式层宣称全引擎通用运行强交互逻辑”：强交互包含可执行脚本与物理状态机，跨引擎原生二进制与脚本无法靠单一资产加载器通跑，共享边界必须上移至 `Device Daemon ↔ Guest`。
  - 淘汰“多表命令状态机（prepare/start/pause/handover 各自维护 attempt）”：以单调 `generation` 的声明式 `DeviceDesiredState` 收敛替代，天然幂等覆盖断线重连、热换机与完结复位。
  - 淘汰“用 ARQ 可靠重传流传输高频空间位姿”：高频位姿服从最新帧覆盖旧帧语义，重传引发队头阻塞，必须与控制面隔离。
  - 淘汰“200 台头显纯 P2P 互发或全网广播”：连接与带宽复杂度为 $O(N^2)$ 且无常电权威存储，局域网无线必崩且账本与防重放无唯一真相。
  - 淘汰“在 `AccessGrant` 中写死绑定设备与币种”：热换机与多区域收款会迫使修改财务凭证，必须与 `ShowSession` 和 `MoneyAmount` 解耦。
  - 淘汰“另建原生平板/手机控制端 App”：带来端侧安装、审核与版本同步税，内置浏览器 Web 控制台直接复用统一 API 即可覆盖。
  - 淘汰“强依赖云端 SaaS / 厂商云的半离线方案”：断网与平台策略变更会直接导致场馆停摆，本地 Edge Host 必须支持 100% 断网自治。
  - 淘汰“把 SpatialCue 做成 AI 3D 生成器或重型编辑器”：创作模型与工具生态高速演进，本项目只守卡带规范、自动验卡脚手架与多机运行底座。
