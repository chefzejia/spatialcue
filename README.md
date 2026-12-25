# SpatialCue

**面向 AI 时代强交互 XR 的体验卡带规范、自动验卡脚手架（Verification Harness）与极简场馆运行底座（面向 2–200 台头显设计包络）。**

## 核心定位与分工

- **卡带规范与自动验卡（面向开发者与 AI Agent）**：提供引擎与厂商无关的不可变 `ExperienceCartridge` 契约与确定性验卡工具，校验哈希、安全路径、包体上限与运行兼容后投入内容库。
- **场馆运行底座（面向现场工作人员）**：以单二进制离线本地服务（Edge Host）托管内容库、调度内核与零安装浏览器 Web 控制台（带操作员鉴权），统一管理小空间与共享大空间的入网、编组开演、按席位热换机、安全防撞与账本闭环。

## 核心架构切割

- **同进程热载，零重编换内容**：当前端侧契约收敛于常驻运行壳内热载体验包，确保切换迅捷且安全防护与定位状态持续受控。
- **强交互优先，向下兼容观赏**：统一通过 `interactionModel` 表达观赏与强交互体验；大小空间通过 `SpaceZone`（`local_stage` / `shared_venue_origin`）统一调度。
- **单真相与离线自治**：`ShowSession` 持有唯一场次真相（支持多 `grantIds` 拼团与 `seatIndex` 热换机），`DeviceDesiredState` 为带租约的派发状态；本地 Edge Host 断网即可独立营业，支付核销、供电防盗与云端汇总通过薄接口留于内核之外。
- **设计包络坦诚声明**：骨架按 2–200 台规模规避 $O(N^2)$ P2P 与云依赖反模式，具体并发与射频上限由真机压测确定，契约仅保留已有真实消费方的最小字段集。

## 文档入口

- [AGENTS.md](AGENTS.md)：项目专属约束、契约验证命令与路由。
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)：分层 DAG、原语权属（Truth / Derived / Cache）、信任与失败边界及淘汰决策。

## License

本项目采用 Apache-2.0 协议开源，详见 [LICENSE](LICENSE)。
