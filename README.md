# SpatialCue

**面向 AI 时代强交互 XR 的体验卡带规范、自动验卡脚手架（Verification Harness）与极简场馆运行底座（面向 2–200 台头显设计包络）。**

## 四组件极简骨架

- **`spatialcue-core`**：共享契约校验、RFC 8785 JCS `manifestHash` 与紧凑二进制实时帧编解码。
- **`sc-verify`**：给开发者与 AI Agent 使用的确定性验卡 CLI（`pack`/`check`：规范化哈希、路径唯一、外部策略包体上限与实文件校验）。
- **`edge-host`**：单二进制离线本地服务（SQLite WAL + 并发限流 HTTP Range CAS 目录 + HMAC-SHA256 认证二进制 UDP 防撞与 Tier 1 纯数据交互房 + 鉴权 Web 控制台与 CLI API），断网独立营业。
- **`device-daemon`**：单前景常驻开放 XR / 桌面模拟运行壳（凭据指纹认证接入、单调时钟租约、LRU 防重放、同进程热载与切换 `exit 42` 干净重启回收），换内容永不重编。

## 核心架构切割

- **强交互优先，大小空间统一**：统一 `passive`/`interactive` 体验与 `local_stage`/`shared_venue_origin` 空间调度；多人强交互采用内核零引擎耦合的 Tier 1 房态与快照，支持按 `seatIndex` 运行中热换机。
- **离线时钟与单一真相**：`ShowSession` 为唯一场次真相（多 `grantIds` 拼团 + 热换机史）；控制收敛按持久 `(hostEpoch, generation)` 排序，租约走相对 `leaseDurationMs` 与独立 `LeaseRenewalFrame` 心跳，冷重启回 `idle` 对账。
- **薄外围与诚实边界**：支付/POS、供电防盗与云端汇总留在内核之外；具体并发、射频与跨品牌大空间漂移上限由真机压测确定。

## 文档入口

- [AGENTS.md](AGENTS.md)：项目专属约束、验证命令与路由。
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)：分层 DAG、13 项原语权属、四组件骨架、时钟/信任/失败边界与淘汰决策。
- [docs/HARDWARE_SPIKE.md](docs/HARDWARE_SPIKE.md)：真机导出、连机压测与跨品牌坐标误差实测步骤。

## License

本项目采用 Apache-2.0 协议开源，详见 [LICENSE](LICENSE)。
