# SpatialCue

面向 AI 时代强交互 XR 的体验卡带规范、自动验卡脚手架（Verification Harness）与极简场馆运行底座（2–200 台设计包络）；**不做** AI 3D 生成模型或重型编辑器，**不做**原生平板控制端，**不绑死**特定头显厂商、游戏引擎或云服务，**不越界**承担物理供电、防盗或重型门店 ERP。

## 项目专属约束

1. **端侧零重编与单一合成器边界**：常驻运行壳（`Device Daemon`）永不因内容更新重编；当前契约以同进程热载体验包为准，不在未经真机证伪前承诺后台安全/定位穿透独立前景 XR 进程。
2. **唯一真相与大小空间统一**：`SpaceZone` 统一 `local_stage` 与 `shared_venue_origin`；`ShowSession` 为唯一场次 Truth（多 `grantIds`、按 `seatIndex` 绑定与换机史），`DeviceDesiredState` 为物化派发视图（带 `leaseExpiresAt` 租约与端侧防重放终态）；`HeadsetRegistration`（静态 Truth）与 `DeviceTelemetry`（带时间戳 Cache）分离；`DevicePoseFrame` 与 `SafetyProximityFrame` 分流且仅同 `trackingMapId` 参与跨机防撞。
3. **分层 Fail-Closed、认证与离线自治**：开演前卡带/包体/运行时兼容性、原子预占核销与新鲜 `trackingHealth == ready` 失败阻断本次开演（预开演中止释放 `reserved` 权益）；完结后 `ClosureRecord` 写入失败停留在 `ending` 并触发场馆写入熔断，阻断后续新开演与核销。二层发现不授予信任，入群须绑定 `credentialFingerprint`；Web 控制台与 CLI 共用鉴权 API；Edge Host 须断网可独立营业。
4. **核心契约反硬编码红线**：`contracts/*.schema.json`、`AGENTS.md`、`README.md` 与 `docs/ARCHITECTURE.md` 仅用现在时陈述生效边界，禁硬编码特定硬件厂商、游戏引擎、币种、支付渠道或旧单空间字面量；具体设备适配与实测记录可置于其他 `docs/*.md`。

## 修改与验证

```bash
python3 scripts/verify_contracts.py
```

## 按需路由

- [项目说明](README.md)：定位、分工、架构切割与设计包络声明。
- [架构契约](docs/ARCHITECTURE.md)：分层 DAG、原语权属、规模/信任边界、失败语义与淘汰决策。
- [体验卡带契约](contracts/experience-cartridge.schema.json)：`ExperienceCartridge`、`RuntimeTarget`、`SpaceRequirement` 与 `ContentBlob`。
- [场馆编排契约](contracts/venue-orchestration.schema.json)：`SpaceZone`、`HeadsetRegistration`、`DeviceTelemetry`、`ShowSession`、`DeviceDesiredState`/`ObservedState` 与上下行空间安全帧。
- [准入授权与闭环账本契约](contracts/access-and-closure.schema.json)：`MoneyAmount`、`AccessGrant`、`SeatSwapAudit` 与 `ClosureRecord`。
- [契约与文档校验器](scripts/verify_contracts.py)：Schema 结构、RE2 正则、反硬编码分词、锚点与正负向校验。
