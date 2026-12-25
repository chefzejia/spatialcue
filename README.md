# SpatialCue

内容一就位，头显立刻开演收钱（*On Cue*）。

## 核心定位

当 AI 打开 3D 与空间内容生产闸口后，**SpatialCue** 把 **「AI 产出开放体验包 → 分钟级上线到 PICO / HTC 真机 → 用户扫码付费或核销开玩 → 自动复位并记账复盘」** 的商业闭环摩擦压到最低。

## 与旧 LBE XR 思路的彻底切割

- 抛弃“换一部剧就重编一次 APK”——改为不可变开放体验包，分钟级上下架。
- 抛弃“专职店员 + 5 页重型门店 ERP”——统一为极简 `AccessGrant` 准入凭证，天然支持零人工自助扫码即玩即付。
- 抛弃“多张命令表与繁琐重连/换机状态机”——改为带单调 `generation` 的声明式 `DesiredState` 收敛，断线重连与完结复位天然幂等。
- 抛弃“把 AI 眼镜与 VR 头显硬揉进同一渲染框架”——聚焦手头真机最多的 PICO / HTC XR 头显。

## Agent 开箱即用

不论运行在本地边缘盒、Mac mini 还是云边架构上，宿主都只是可替换 Shell 壳。AI Agent 可直接读取开放包契约，完成校验、上架、查询设备健康度、触发测试运行并读取闭环账本，无需人工点复杂后台。

## 首个真机验证切片

1. 用 AI 产出 1 个极简 3 分钟开放体验包并完成哈希与空间边界校验上架。
2. 扫码生成一张 `AccessGrant`。
3. 让 1–2 台 PICO / HTC 真机按 `DesiredState` 自动从待机收敛到运行，播完自动复位并写入不可篡改的 `ClosureRecord` 账本。

## 文档入口

- [AGENTS.md](AGENTS.md)：项目专属约束、校验命令与文件路由。
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)：确定性骨架、原语权属、失败语义、淘汰方案与待实证技术项。
- [docs/RESEARCH.md](docs/RESEARCH.md)：2025–2026 外部生态深研报告、同行者雷达与首切片校准建议。

## License

本项目采用 Apache-2.0 协议开源，详见 [LICENSE](LICENSE)。
