# SpatialCue

**面向 AI 时代强交互 XR 的体验卡带规范、自动验卡脚手架（Verification Harness）与 2–200 台头显极简场馆运行底座。**

## 核心定位与分工

- **卡带规范与自动验卡（面向开发者与 AI Agent）**：提供引擎与厂商无关的不可变 `ExperienceCartridge` 契约和确定性验卡 CLI，让外部开发者或 AI Agent 把强交互体验校验合格后直接投入内容库。
- **场馆运行底座（面向现场工作人员）**：以单二进制离线本地服务（Edge Host）托管内容库、调度内核与零安装浏览器 Web 控制台，在 2–200 台头显规模下做到开箱入网、一键编组开演、故障热换机、安全防撞与自动复位记账。

## 核心架构切割

- **强交互优先，向下兼容观赏**：统一通过标准 OpenXR 输入画像表达交互，不按纯观赏或强交互割裂系统。
- **大小空间统一**：通过 `SpaceZone` 的 `local_stage` 与 `shared_venue_origin` 能力声明，将单人小空间与多人大空间收敛为同一套调度模型。
- **内容与常驻壳彻底解耦**：引擎无关边界画在 `Device Daemon ↔ Guest` 协议层；常驻运营壳永不因换内容而重编，体验包通过内容寻址（CAS）增量限流分发。
- **离线自治与极简外围**：本地 Edge Host 断网即可独立营业，现场无需安装原生平板控制端，支付核销、供电防盗与云端汇总通过薄接口留于内核之外。

## 文档入口

- [AGENTS.md](AGENTS.md)：项目专属红线、验证命令（含反硬编码机械守卫）与契约路由。
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)：分层 DAG、原语权属（Truth / Derived / Cache）、规模不变量、失败边界与淘汰决策。

## License

本项目采用 Apache-2.0 协议开源，详见 [LICENSE](LICENSE)。
