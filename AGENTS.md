# SpatialCue

面向 AI 时代强交互 XR 的体验卡带规范、自动验卡脚手架（Verification Harness）与极简场馆运行底座（2–200 台设计包络）；**不做** AI 3D 生成模型或重型编辑器，**不做**原生平板控制端，**不绑死**特定头显厂商、游戏引擎或云服务，**不越界**承担物理供电、防盗或重型门店 ERP。

## 项目专属约束

1. **四组件骨架与单合成器边界**：系统收敛为 `spatialcue-core`、`sc-verify`、`edge-host`（单二进制 + SQLite WAL + CAS + Tier 1 纯数据交互房）与 `device-daemon`（单前景常驻壳同进程热载，永不因内容更新重编）。跨卡带切换优先 OS 级干净重启回收，不承诺未经验证的百毫秒硬抢占。
2. **唯一真相与离线时钟域**：`SpaceZone` 统一 `local_stage` 与 `shared_venue_origin`；`ShowSession` 为唯一场次 Truth（多 `grantIds`、按 `seatIndex` 与换机史）；控制序由持久 `(hostEpoch, generation)` 与 `SafetyLatch` 决定；租约用相对 `leaseDurationMs` 与独立 `LeaseRenewalFrame` 心跳（冷重启归 `idle`，防重放仅记 `completedSessionId`）；遥测新鲜度由主机单调收包时间判定，禁双写 `online`、`distanceM` 与 `elapsedSeconds`。
3. **分层 Fail-Closed、认证与物理防撞**：开演前 `manifestHash`/外部包体策略/ABI 兼容、原子预占与主机新鲜 `trackingHealth == ready` 失败阻断本次开演（预开演中止释放 `reserved`）；开演后中止/故障必经 `ending → closed` 写 `ClosureRecord`（写失败触发场馆写入熔断）。设备凭登记凭据指纹与每机独立密钥接入，`HeadsetRegistration.status = revoked` 即时撤销控制面与 UDP 权限；`DevicePoseFrame` 不含 `zoneId` 且仅同逻辑 `trackingMapId` 参与防撞。
4. **核心契约反硬编码红线**：`contracts/*.schema.json`、`AGENTS.md`、`README.md` 与 `docs/ARCHITECTURE.md` 仅用现在时陈述生效边界，禁硬编码特定硬件厂商、游戏引擎、币种、支付渠道或旧单空间字面量；设备适配与实测记录可置于其他 `docs/*.md`。

## 修改与验证

```bash
python3 scripts/verify_contracts.py
go vet ./...
go test -race -timeout 60s ./...
```

## 按需路由

- [项目说明](README.md)：定位、四组件骨架与设计包络。
- [架构契约](docs/ARCHITECTURE.md)：分层 DAG、13 项原语权属、时钟/信任/失败边界与淘汰决策。
- [体验卡带契约](contracts/experience-cartridge.schema.json)：`ExperienceCartridge`、`RuntimeTarget`、`SpaceRequirement` 与 `ContentBlob`。
- [场馆编排契约](contracts/venue-orchestration.schema.json)：`SpaceZone`、`HeadsetRegistration`、`DeviceTelemetry`、`SafetyLatch`、`ShowSession`、`DeviceDesiredState`/`ObservedState`、`LeaseRenewalFrame` 与上下行空间安全帧。
- [准入授权与闭环账本契约](contracts/access-and-closure.schema.json)：`MoneyAmount`、`AccessGrant`、`SeatSwapAudit` 与 `ClosureRecord`。
- [契约与文档校验器](scripts/verify_contracts.py)：Schema 结构、RE2 正则、RFC 3339、分词反硬编码、锚点与正负向校验。
- [真机实测手册](docs/HARDWARE_SPIKE.md)：目标头显导出、连机压测与跨品牌坐标误差实测步骤。
