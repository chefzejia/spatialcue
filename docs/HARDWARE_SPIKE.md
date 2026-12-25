# Hardware Spike Runbook (PICO 4E & HTC VIVE Focus 3)

本文档记录在 macOS（arm64）上导出并验证 SpatialCue Godot 4.8 运行壳（`runtime/godot-shell`）的真机实证步骤。因涉及具体设备与引擎版本，本文件刻意位于核心契约反硬编码范围之外。

## 1. 一次性 Android 导出环境配置

本机已就绪：
- Godot 4.8 标准版（GDScript）：`/opt/homebrew/bin/godot`
- Blender 5.2.1 LTS：`/opt/homebrew/bin/blender`
- OpenJDK 17：`JAVA_HOME=/opt/homebrew/opt/openjdk@17`
- Android SDK：`~/Library/Android/sdk`（`android-35`、`build-tools 35.0.1`、`ndk 26.3.11579264`、`adb`）

待连接真机前一次性补齐：
1. 在 Godot 4.8 Editor → `Editor → Manage Export Templates` 下载 **4.8.stable Android** 导出模板（落盘于 `~/Library/Application Support/Godot/export_templates/4.8.stable/`）。
2. 为 `runtime/godot-shell` 安装 **`godot_openxr_vendors` v5.x** 插件（Godot 4.6+ 原生内置 Khronos OpenXR Loader，选 `v5.x` 匹配 PICO 4E 与 HTC VIVE Focus 3 企业版）。
3. 在 `Editor Settings → Export → Android` 填入：
   - Java SDK Path：`/opt/homebrew/opt/openjdk@17`
   - Android SDK Path：`~/Library/Android/sdk`
4. 导出 Android 壳 APK（只需首次安装，后续换卡带永不重编）：
   - 架构：`arm64-v8a`
   - 渲染器：`gl_compatibility`（优先对照稳定帧率；`mobile`/Vulkan 作为对照实验）
   - 启用 `gradle_build` 与对应厂商 OpenXR Loader。

## 2. 连接真机与起边缘主机

```bash
# 1. 构建并启动本地 edge-host（局域网 IP 替换为 Mac 真实地址）
go build -o bin/sc-verify ./cmd/sc-verify
go build -o bin/edge-host ./cmd/edge-host
python3 scripts/build_demo_cartridges.py --out-cas /tmp/sc-cas --sc-verify bin/sc-verify
./bin/edge-host --listen 0.0.0.0:8443 --udp-listen 0.0.0.0:7400 \
  --db /tmp/sc-venue.db --cas /tmp/sc-cas --operator-token <TOKEN>

# 2. USB 连接 PICO 4E 或 HTC VIVE Focus 3 后验证在线并安装壳 APK
adb devices
adb install -r spatialcue-daemon.apk
```

## 3. Spike #1：连续 10 次 `.pck` 干净切换、稳帧与看门狗恢复

测试目标（两台机型各跑一轮）：
1. 注册 `alpha` 与 `beta` 两个体验包，连续交替拉起 `ses_alpha` / `ses_beta` 共 **10 轮**。
2. 硬记录 4 个指标：
   - 双目稳态帧率（72/90Hz 与连续 30 分钟热降频情况）；
   - 跨卡带切换退出码 `42` 重启耗时（目标 <4 秒）；
   - 10 轮后 `adb shell dumpsys meminfo <pkg>` 内存净增与回收表现；
   - `adb shell am force-stop <pkg>` 后看门狗自拉起并回归 `idle` 的耗时（验证不重放旧场次）。

## 4. Spike #1B：跨品牌共享大空间坐标误差实测（PICO 4E × Focus 3）

1. 在 8m×8m 以上物理场地标注 4 个固定校验角点，分别导出各自厂商的建图并标定 `T_brand_to_venue`。
2. 两台头显同步走过 4 个角点并自由行走 15 分钟，记录同一时刻双机坐标系偏差均值与 P95：
   - **P95 ≤ 35cm**：允许按逻辑 `trackingMapId` 同厅混跑（防撞告警阈值设 `warning 1.5m / critical 0.9–1.0m`）；
   - **P95 > 35cm**：一期大空间防撞严格按 `hardwareProfile` 同品牌分厅，避免假安全承诺。
