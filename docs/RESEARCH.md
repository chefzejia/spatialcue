# SpatialCue 外部生态与技术实证调研报告（人话版）

> 基准文档：`docs/ARCHITECTURE.md` ｜ 调研窗口：2025–2026（含已公告的 2027 年初变更）

## 1. 一句话总判断

**SpatialCue 目前没有直接撞车的开源或商业竞品，差异化站位准确——市面上被撕成了互不相通的四截：**

1. **商用 LBE 运营 SaaS**（SynthesisVR、SpringboardVR）靠云端订阅和游戏分成赚钱，不是离线自治的开放框架；
2. **XR MDM**（ArborXR、ManageXR）只管锁机和发 APK，不管开演、防撞、授权变现和账本；
3. **开源 LBE 工具链**（STYLY 生态）最接近局域网 PICO 机群，但缺变现授权、内容包校验和声明式设备收敛；
4. **AI 3D / 3DGS / 世界模型工具链**（Spark.js、SuperSplat、SplatXR、XGRIDS、Blender/Unity MCP）解决了内容生成或渲染的一半，但没有任何一家接通“扫码解锁 → 声明式下发 → 大空间防撞 → 完结复位 → 账本与留念”。

**两个核心结论：**

- **当前骨架里的 5 个关键淘汰项全部站得住**：2026-02-20 Meta 免费化 Horizon Managed Services（HMS）、停产商用 Quest 专属 SKU 并将 HMS 转入维护期至 2030-01-04，直接印证了“不绑厂商云、首期押注团队真机最多的 PICO / HTC、核心契约独立于宿主形态”的判断是对的。
- **真正卡生死的不是概念，而是三处工程实证**：① 极薄运行壳能不能同时保住 **90Hz 稳帧 + 厂商大空间 API + 免重编分钟级换包**；② 局域网弱网下控制面与高频位姿面怎么分流才不卡顿；③ 无人/少人现场怎么防住“新手不会戴”和“静默崩溃幽灵停机”。

**公开资料缺失项（不编造，留待真机或后续验证）：**

- 公开渠道未见到“纯靠 AI 生成独立 VR 游戏在 Horizon Store / SideQuest 跑出可观营收”的披露案例（目前看到的都是降原型成本，或卖 3DGS 打卡留念）；
- 尚无 PICO 4 Ultra Enterprise OS 5.15+ 与 HTC VIVE Focus Vision 最新固件上内置浏览器的精确 Chromium 版本、`XRGPUBinding` 开关状态及 LBE 模式下 `updateTargetFrameRate(90)` 实测数据；
- 尚缺 `UnityGaussianSplatting`（`.spz`）、`Spark.js`（`.rad`/`.spz`）与 `supersplat-viewer`（`.sog`）在 PICO 4 Ultra Enterprise 上的双目 90Hz 帧率与热降频横评；
- 尚缺纯本地边缘宿主机离线跑“退出即出留念”（多机位 3DGS 或 `.gvrm` + 集锦视频）的 GPU 占压与出片耗时数据；
- World Labs 已公告 2027 年 1 月初下线旧版 Marble 应用/API 转向 Atlas，Atlas 面向离线 LBE 与 Unity 管线的导出及协议条款尚未明确。

---

## 2. 同类项目与生态全景矩阵

| 项目（链接） | 定位 | 做得好的点 | 明显短板 / 与 SpatialCue 的差异 |
| --- | --- | --- | --- |
| [SynthesisVR](https://synthesisvr.com) | 商用 LBE/VR 门店 SaaS（Deploy Reality） | 约 30–40 美元/工位/月（另有 0 美元入门档 + 按分钟/包月/捆绑分成）；集成游戏商城、预约/免责书/CRM、头显大厅、无人自助 API，原生识别 PICO 企业 LBE 标签页 | 半离线模式仍须定期联网续约握手；重心在 PCVR/商业游戏目录，无开放包声明式收敛和实时空间防撞面 |
| [SpringboardVR](https://springboardvr.com) | 商用 VR 门店 SaaS（Deploy Reality） | 年付约 30–35 美元/工位/月 + 内容费；多机批量开场、头显内自助预览/续时/呼救、Stripe/Square 预约 | 同样绑定云端 SaaS 与按台月租，缺乏离线本地权威内核、热换机收敛与多组空间防撞 |
| [ArborXR](https://arborxr.com) | 商用跨厂商 XR MDM | 约 70–150+ 美元/台/年（教育 4–6 美元/台/月）；Kiosk 锁死、分通道灰度回滚、APK+OBB（≤4GB）与远程 POV 串流，已加 Assistant 与 MCP | 纯设备管家，无变现授权、账本与高频位姿同步；Quest v74+ 仍依赖进入维护期的 Meta HMS |
| [ManageXR](https://managexr.com) | 商用 XR MDM | Essential 7–8 美元/台/月、Premium 10–12 美元/台/月、Rooms 3.5–4 美元/台/月；支持离线 USB-C 预置、断点续传、白标桌面与预发布通道 | 无 LBE 实时位姿、内容包哈希契约与完结账本，持续按台收云端年费 |
| [PICO Business Suite & BDM](https://business.picoxr.com/) | 厂商企业 LBE 套件与 MDM | **Enterprise SDK 与 LBE 方案免费**（云端 MDM 9 美元/台/月或 99 美元/台/年）；主从地图导出导入（`pbsExportMaps`/`pbsImportMaps`）、ArUco 重定位、场景切换与多机同步 | 绑死 PICO 硬件，不含变现闭环与跨厂商调度；适合当 SpatialCue 极薄运行壳的底层适配器 |
| [HTC VIVE Business+ & LBSS](https://business.vive.com/) | 厂商企业 LBE 套件 | 最大 1000m²（33m×30m）LBE、即时 6DoF、混合模式、内网批量发图、离线控制台，以及 ArUco 共享/对齐/防漂移/重定位全套原语 | LBSS 绑 Pro 订阅（约 120 美元/席位/年，或 3 年 10 席约 2,500 美元）；仅限 HTC 且 Focus 3/Vision 与 XR Elite 间地图不互通，无业务闭环 |
| [STYLY-MDM](https://github.com/styly-dev/STYLY-MDM) / [STYLY-NetSync](https://github.com/styly-dev/STYLY-NetSync) | 开源局域网 PICO LBE 工具链（Apache-2.0） | 零云端依赖；MDM 本地 Web 控制台静默装包、电量告警、短发现窗口+指数退避省电；NetSync（Python+ZeroMQ/UDP）支持 50–100 台头显位姿同步与防撞；另有 XR-Rig 自动重居中 | 最像我们的半壁江山，但缺 `AccessGrant` 变现授权、不可变内容包哈希校验、声明式 `DesiredState` 与不可篡改账本 |
| [VR_HEADSET_MANAGER](https://github.com/lyon-esport/VR_HEADSET_MANAGER) | 开源局域网 VR 监控与 Kiosk 工具 | 100% 本地 Windows PowerShell + ADB/scrcpy 画面墙、电量与机身温度监控、远程装包与计时 | **PolyForm Noncommercial 1.0 禁止商用**；仅是 Windows 脚本工具，无跨平台内核、大空间位姿与账本 |
| [OpenArcade](https://github.com/aprabh96/openarcade) | 开源 VR 街机套件（AGPL-3.0） | 预约 + 前台启停面板 + SteamVR 头显内启动器与计时 | 仅 PCVR/SteamVR，不支持一体机、大空间定位和离线开放包热更 |
| [Headwind MDM](https://github.com/h-mdm/h-mdm) / [MDMesh](https://github.com/MDMesh-app/MDMesh) | 开源自托管 Android MDM（Apache-2.0） | Device Owner / COSU Kiosk 锁死与静默装 APK；MDMesh 补了 React 控制台和启动/签到漂移检测 | 通用安卓设备管理，无 XR 空间追踪、实时位姿、内容包与变现闭环 |
| [Flight Control (flightctl)](https://github.com/flightctl/flightctl) | 边缘机群声明式收敛框架 | 最干净的“目标状态模板 + 灰度/中断预算 + 弱网拉取收敛”样板，不必在端侧塞全套 K8s | 面向 Linux/容器主机，不直接管安卓 XR；但其 `Desired`→`Observed` 模型极值得抄作业 |
| [KubeEdge](https://github.com/kubeedge/kubeedge) | 边缘容器协同（CNCF 毕业） | `DeviceTwin`（期望 vs 上报）配本地 SQLite 缓存（`edgecore.db`），证明断网自治模式稳固 | 全套 K8s 控制面过重，单店场景杀鸡用牛刀 |
| [Mender](https://github.com/mendersoftware/mender) | 开源嵌入式 OTA | A/B 原子升级 + 升级后健康检查失败自动回滚 | 面向 Linux rootfs 而非安卓 XR 体验包，但其“防变砖回滚”理念无人值守必学 |
| [webtransport-go](https://github.com/quic-go/webtransport-go) | Go HTTP/3 WebTransport 服务端 | 2026-03 Safari 26.4 原生支持后 WebTransport 达成 W3C Baseline；单连接同时提供可靠流与 RFC 9221 不可靠数据报，无需 WebRTC SDP/ICE | 坑多：~1200B MTU 不分片、拥塞控制丢突发包、TLS 1.3 禁裸 IP 自签证书、Nginx 反代弱、场馆拦 UDP 需回退 |
| [kcp-go](https://github.com/xtaci/kcp-go) / [kcp2k](https://github.com/MirrorNetworking/kcp2k) | Go / Unity C# KCP 可靠 UDP | 局域网原生端 CPU 低，10%+ 丢包下延迟低于 TCP/QUIC | 浏览器直连不了；拿 KCP 流传高频位姿仍会触发 ARQ 队头阻塞（验证了我们的淘汰决定） |
| [Lightyear](https://github.com/cBournhonesque/lightyear) | Rust/Bevy 传输无关网游栈 | 同一服务端兼顾原生 UDP/QUIC 与浏览器 WebTransport，自带预测、插值、回滚 | 生态是 Rust/Bevy，但“双语义传输解耦”架构极具参考价值 |
| [LiveKit](https://github.com/livekit/livekit) / [Colyseus](https://github.com/colyseus/colyseus) | WebRTC SFU / Node 权威多人服 | LiveKit 擅长空间语音与 NAT 穿透；Colyseus 房间状态与增量二进制补丁简洁 | LiveKit 的无序数据通道仍压在 SCTP 拥塞控制与 ~1200B 整丢限制上；Colyseus 纯 WebSocket 怕 TCP 队头阻塞 |
| [Wolvic](https://github.com/Igalia/wolvic) / [pico-webxr-kiosk](https://github.com/robinhuse/pico-webxr-kiosk) | 开源 XR 浏览器 / PICO 企业 WebXR 启动器 | Wolvic（2026-10 v1.4 升 Chromium M150；12 月发 1.5/Gecko 1.11）支持 PICO/HTC 与无地址栏 Kiosk；`pico-webxr-kiosk` 用 `?xr=1` 免手点直进 VR | 浏览器沙盒碰不到 PICO `pbsImportMaps` 与 HTC LBSS；强制 HTTPS/localhost；消费版 PICO 拦开机劫持 |
| [godot_openxr_vendors](https://github.com/GodotVR/godot_openxr_vendors) | Godot 4 OpenXR 厂商扩展 | v4.0 切 Khronos 标准 Loader，2026 底 v5 支持 Godot 4.6+ 与 OpenXR 空间实体，配 `.pck`/`GLTFDocument` 可免重编加载 | 无开箱 `pbsImportMaps` / HTC LBSS 封装，须自写 Android 插件；有 PICO Vulkan 眼动崩退与 HTC manifest 回退历史坑 |
| [StereoKit](https://github.com/StereoKit/StereoKit) / [LÖVR](https://github.com/bjornbytes/lovr) | 极薄原生 OpenXR 壳（C# / C11+Lua） | 包体小、启动极快、直接控 90Hz OpenXR/Vulkan；StereoKit 以 glTF 为一等资产，LÖVR 有 Lua 热载潜力 | 无现成厂商 LBE/MDM SDK 封装，缺商业生态与可视化管线，所有门店运行层都得从头接 |
| [glTFast](https://github.com/Unity-Technologies/com.unity.cloud.gltfast) | Unity 运行时 glTF/GLB 加载器 | 在现有 Unity OpenXR/URP 壳里免重编热载 `.glb`，保住 90Hz 与 PICO/HTC 企业 LBE API | 须预包含 URP 着色器防洋红材质；若还要热更 C# 脚本（如配 HybridCLR）会抬高 IL2CPP 复杂度 |
| [Google Three-Live](https://github.com/google/three-live) | AI 写 3D → `.glb` 沙盒编译器 | LLM 写最擅长的声明式 Three.js 作受限 IR，2–5ms 编译成标准 `.glb`/`.usdz`，同时喂 WebXR 和原生壳，带 MCP 与 CLI | 不管多机位姿与门店闭环，但精准补齐了“AI 友好创作”和“原生 90Hz 运行壳”之间的断层 |
| [Spark.js](https://github.com/sparkjsdev/spark) / [SuperSplat](https://github.com/playcanvas/supersplat) | WebXR 3DGS 引擎与压缩生态 | Spark 2.0 支持 `.rad`/`.spz` 流式 LoD 分页（建议 <100 万 Splats）；SuperSplat `.sog` 极省体积，配 [Niantic SPZ](https://github.com/nianticlabs/spz)（比 `.ply` 小 ~10 倍） | SuperSplat 3.0 编辑器已变纯 WebGPU（头显 WebGL 不可用），独立头显须走 `supersplat-viewer` 并压在 15–50 万 Splats @ 72Hz |
| [UnityGaussianSplatting](https://github.com/aras-p/UnityGaussianSplatting) / [SplatXR](https://github.com/splatxr/splatxr) | Unity 原生 XR 3DGS 工具包 | 绕开浏览器开销直接跑 `.ply`/`.spz`；SplatXR 拆出渲染层 + 简化 Mesh 碰撞层 + 透视传送门 | 纯渲染/单机交互包，无 LBE 调度与多机防撞；Quest URP 需强开 HDR 否则黑屏 |
| [XGRIDS（其域创新）](https://xgrids.cn) | 工业级 LBE 3DGS 流式方案 | 2026-12 公布 PICO Space Pro 合作及 PortalPark；十亿级 LCC/LCC2 LOD 流，落地“视觉 3DGS + 对齐碰撞 Mesh” | 聚焦内容渲染侧，不拥有我们这套门店授权、声明式收敛与账本内核 |
| [Gracia AI](https://gracia.ai) / [Arrival.Space](https://arrival.space) | 4DGS 体积流 / 变现型空间 Web | Gracia 以 ~17–75 Mbps 推 4DGS（1.5–12 万 splats/帧）；Arrival.Space 用 WebXR 链接免安装分发并绕过商店抽成（同类平台还有 HTC VIVERSE） | 依赖云端或工作室托管流，不适合离线门店强自治；但验证了“链接免装 + 绕商店抽成”的分发价值 |
| [Xangle](https://xanglecs.com) | 活动 3DGS 自动化留念亭 | 多机位同步拍 → 套预设镜头轨迹/粒子/品牌水印 → 秒出 MP4 或 3D 链接推手机（同赛道商业方案还有 Pixow） | 纯拍摄留念硬件软件，无头显主体验与门店闭环；却是最清晰的 `SouvenirArtifact` 变现样板 |

---

## 3. 同行者雷达（Kindred Spirits）

最值得长期盯住、对标甚至交流的对象：

- **局域网 LBE 开源同路人 — [styly-dev 生态](https://github.com/styly-dev/)**：Apache-2.0，和 SpatialCue 最贴脸。重点抄三个小巧思：MDM 的短发现窗口+指数退避省电、NetSync 的近距人际防撞、XR-Rig 的 PICO LBE 自动重居中。
- **AI 创作与原生运行壳的解耦范式 — [Google Three-Live](https://github.com/google/three-live)**：直接拆穿了“想让 AI 写内容就必须把头显运行时换成浏览器”的伪命题。把 Three.js 当上游受限 IR 编译 `.glb`，既吃 LLM 红利又保住真机 90Hz 与企业 LBE SDK。
- **边缘自治与传输参考 — [Flight Control](https://github.com/flightctl/flightctl)、[Lightyear](https://github.com/cBournhonesque/lightyear)、[Ubiq](https://github.com/UCL-VR/ubiq)**：`flightctl` 教我们把 `DesiredState` 写干净；`Lightyear` 示范同一套服务端如何并存原生 UDP/QUIC 与浏览器 WebTransport；`Ubiq` 展示 Unity 原生与 WebXR 混场连线。
- **3DGS 混合交互与数字人留念 — [Princeton PSI Lab (SplatXR)](https://github.com/splatxr/splatxr)、[Naruya Kondo (Gaussian-VRM)](https://github.com/naruya/gaussian-vrm)、[Aras Pranckevičius (UnityGaussianSplatting)](https://github.com/aras-p/UnityGaussianSplatting)、[ninjamode (Unity-VR-Gaussian-Splatting)](https://github.com/ninjamode/Unity-VR-Gaussian-Splatting)、[Daniel Skaale (Splat World 案例)](https://www.worldlabs.ai/case-studies/3-gaussian-mansion)**：关注点在“视觉 Splats + 碰撞代理网格”和 `.gvrm`（3DGS 绑 VRM 骨架可做玩家驱动留念化身）。中文区重点看 [XGRIDS](https://xgrids.cn) 与 [知天下AI Explorer 1.3B](https://explorerglobal.cn)（2026-09 开源的 1.3B 高斯世界模型，主打稀疏照片 360° 重建与文旅打卡）。
- **独立 XR 浏览器与 Web 3DGS — [Igalia (Wolvic)](https://github.com/Igalia/wolvic)、[World Labs (Spark.js)](https://github.com/sparkjsdev/spark)、[PlayCanvas (SuperSplat)](https://github.com/playcanvas/supersplat)**：哪怕首期不拿 WebXR 当主运行壳，这三家也决定了 `SouvenirArtifact` 免安装手机/头显分享页的天花板。
- **MCP 自动化资产管线（守门员而非美工）— [ahujasid/blender-mcp](https://github.com/ahujasid/blender-mcp)、[harveyxiacn/blender-mcp-ai](https://github.com/harveyxiacn/blender-mcp-ai)、[dwgx/blender-copilot](https://github.com/dwgx/blender-copilot)、[Meta Quest Unity-MCP-Extensions](https://github.com/meta-quest/Unity-MCP-Extensions)、[IvanMurzak/Unity-MCP](https://github.com/IvanMurzak/Unity-MCP)**、**[tripo-mcp](https://github.com/Tripo-Developer/tripo-mcp)**、**[connect-ai-xr](https://github.com/wonseokjung/connect-ai-xr)**：可借鉴其 FBX 导出校验、Quest 性能分级闸门与白模自动装配（另有自托管离线参考 [Hunyuan3D-2.1-Unity-XR-PC-Phone](https://github.com/VR-Jobs/Hunyuan3D-2.1-Unity-XR-PC-Phone)）。
- **一线商用少人/大空间参考 — [Hero Zone](https://herozonevr.com)、[VAR LIVE (VAR BOX)](https://var.live)、[HOLOGATE](https://www.hologate.com/)、[Creative Works (Limitless VR)](https://wearecreativeworks.com/)**：Hero Zone（3×3m 起步、押注 PICO 4 Ultra Enterprise + 触屏大厅 + 积分制）与 VAR BOX（立式少人亭 + 硬件脉冲收款）最贴近 SpatialCue 的首轮商业验证形态；HOLOGATE 示范了如何接 Embed/Sacoa/Intercard 传统无现金卡。

---

## 4. 反面教材与高频踩坑清单

1. **云端绑定与平台变脸坑**
   - 2026-02 Meta 停产商用 Quest 专属 SKU 并把 HMS 冻结进维护期（至 2030），押宝厂商企业云随时可能被釜底抽薪。
   - 商用平台“半离线”仍会定期断线催授权；叠加门店 SaaS（30–40 美元/工位/月）+ MDM（7–12 美元/台/月）+ 按分钟游戏分成，毛利直接被三重抽干。
   - OEM 固件静默自动升级曾大面积打穿 Kiosk 模式和 SLAM 阈值，必须锁版本、分批灰度升级。
   - 消费版 PICO 固件通过 `FEAT_PROCESS_INTERCEPT` 封死了开机自启劫持——要做无人开机直进 Kiosk，必须核实采购的是企业版 SKU 与权限。

2. **WebXR 与 Godot 承载深坑**
   - **`XRGPUBinding`（WebXR 内跑 WebGPU）在 2025–2026 的 PICO Browser（Chromium 125+）与 VIVE Browser 上仍未就绪**，仅停留在实验/Flag 阶段，现阶段拿 WebGPU 当跨头显 WebXR 底座必翻车。
   - 浏览器沙盒叫不动 `pbsImportMaps` 与 HTC LBSS；且 `navigator.xr` 强制要求 HTTPS / `localhost`（局域网裸 IP 明文 HTTP 直接挂）外加用户点击手势；SuperSplat 3.0 编辑器已变纯 WebGPU，不兼容头显 WebGL2。
   - Godot 4 动态 `.pck` 坑明确：`user://` 里的 `.pck` 不能加载原生 C++ GDExtension `.so`，必须死锁底座 APK 的 Godot 小版本，不能动态增 Autoload/项目设置，首帧着色器编译会冻屏（须过场预热）；`godot_openxr_vendors` 曾出现 PICO Vulkan 眼动查询崩退（被迫降级 OpenGL Compatibility）和 HTC Focus manifest 版本回退。

3. **大空间追踪与传输协议坑**
   - 现场最常见误诊：**把 Wi-Fi 抖动/丢包或 2.4GHz 蓝牙手柄干扰错当成 SLAM 追踪故障**，白花几小时反复重标场地。
   - 200–1000m² 纯 inside-out SLAM 遇到光照变化、玻璃/白墙必累积漂移，必须上“主从地图共享 + ArUco 物理标记重定位”。别过度依赖 Meta Shared Spatial Anchors（实测约 3m 误差、云端锚点 TTL 过期需重传、蓝牙发现距约 10m 上限）。
   - 用 KCP 流传 JSON 高频位姿一样会触发 ARQ 队头阻塞。
   - **WebTransport 绝非开箱银弹**：RFC 9221 数据报超 ~1200B 不分片直接丢、仍受连接级拥塞控制影响（tick 突发就丢）、TLS 1.3 拒绝局域网裸 IP 自签证书、Nginx 反代复用拉胯、企业/场馆 Wi-Fi 常拦 UDP 必须备 WebSocket 回退。
   - **WebRTC DataChannel 同样不是裸 UDP**：即便设了 `ordered=false, maxRetransmits=0`，底层 SCTP 仍在做拥塞/流控且 ~1200B 单片不分片，丢一片整条弃。

4. **AI 3D / 3DGS / MCP 幻觉坑**
   - **世界模型导出≠直接能玩**：Marble 的块状碰撞网格没法看，烘焙 1 小时的 Pro GLB 又满是漂浮噪点、破洞且家具和地板粘连；而且托管平台变动剧烈（Marble 2027 年 1 月初即下线），核心资产绝不能只存某一家闭源云格式。
   - **独立头显算力墙极其刚性**：Quest 3（XR2 Gen 2）72–90 FPS 双目下，本地活跃 Splats 安全天花板仅约 **15 万–30 万**（PlayCanvas 推荐 15–50 万@72Hz，Godot 栅格化 <10–20 万），Spark 2.0 开 LoD 也要压在 100 万内且仍见视锥排序卡顿；AI 直出的 10 万+ 面非流形网格塞进头显必炸帧，道具必须减至 **~1k–3k 面**。
   - **两个暗坑**：OpenCV/Marble 坐标系导进 Unity/Blender 会上下颠倒或侧翻（必须卡死 Z-Forward / Y-Up）；Unity URP XR 跑密集 Splats 在 Quest 上**没强制开 HDR 会直接全黑屏**。
   - **别拿 MCP 当美工**：社区复盘一致证实 `blender-mcp` 只适合白模、减面、轴向缩放归一化和 FBX 校验，搞有机拓扑和 `bpy` API 迁移极易翻车；`Unity-MCP` 不加沙盒易改坏程序集，且面对 Unity “Authorized Agentic Access” 服务条款灰区。

5. **内容分发、现场运营与开源协议坑**
   - **别走 MDM 推 APK+OBB 老路**：Android 11+ 分区存储直接拦死第三方 MDM 写 `Android/data/<package>`，OBB 还卡死 4GB（FAT32）与强绑 `versionCode`。
   - **无人/少人现场两大收入黑洞**：新手卡在头显松紧/镜片模糊（缺视听佩戴引导），以及应用静默崩溃没人发现造成“幽灵停机”（缺看门狗自拉起）。
   - **开源许可雷区**：像 `VR_HEADSET_MANAGER` 用的是 PolyForm Noncommercial 1.0，严禁直接搬进商业门店。

---

## 5. 对现有原语、骨架与首切片的具体启发与校准建议

### 5.1 对照 `docs/ARCHITECTURE.md` 逐项校准

| 架构项 | 建议 | 具体动作 |
| --- | --- | --- |
| **分层 DAG** | 保留 + 补上游桥 | 单向依赖不变。在“AI 外部生产流”层明确推荐 **“Three.js 声明式 IR → 编译 `.glb` + 简化碰撞网格（+ `.spz`/`.sog`）”**（参考 `Three-Live` / `SplatXR`），并把 Blender MCP 轴向/面数/流形检查收编成**入包 CI 闸门**，不靠人肉修模 |
| **`Experience`** | 保留 + 强化字段 | 分发确定走**本地静态 HTTP 不可变包**（避开 Android 11+ `Android/data` 与 4GB OBB 坑）。建议包描述显式拆开 **视觉资产（`.glb`/`.spz`/`.sog`）**、**简化碰撞代理网格（Collision Mesh）**、**渲染预算声明（面数/Splats/URP HDR 要求）**，并预留**运行壳最低兼容版本**（防引擎小版本错配崩包） |
| **`HeadsetNode`** | 保留 + 补字段 | `Cache` 补充**当前固件版本、机身温度/热降频状态**（学 `VRHM`，防静默升级和过热卡顿）；配置锚点补充**大空间地图 ID 与 ArUco 标定版本**，并注明团队真机是否为可 Kiosk 的企业版 SKU |
| **`AccessGrant`** | 保留 | 行业最佳实践完全支持把 Nayax 脉冲、Embed/Intercard 卡、QR→Stripe Token、人工/测试开场都收敛成短期一次性 `AccessGrant` 签发接口，不侵入头显壳。流程上记得把**“新手佩戴/清晰度确认”置于正式计费倒计时之前** |
| **`DesiredState` / `ObservedState`** | 保留 + 补 3 个收敛细节 | ① 端侧本地落盘最近一份合法 `DesiredState`，断网重启仍能自治；② 启动和重连时显式做**漂移校验**（Kiosk 锁态、地图版本、包哈希）；③ 空置头显轮询加**短发现窗口 + 指数退避**（学 `STYLY-MDM` 保电池），外加预留 **ADB/MDM 侧车逃生口**，防止运行壳自己崩溃后拉不起自己 |
| **`SpatialSafetyFrame`** | 保留 + 排障区分 | 语义不变。排障指标里务必拆开 **“网络丢包/2.4GHz 干扰”** 与 **“头显 SLAM 定位异常（`trackingHealth != ready`）”**，避免门店误判重标场地；近距人际防撞可直接对齐 `STYLY-NetSync` 思路 |
| **`ClosureRecord` & `SouvenirArtifact`** | 保留 + 调整留念预期 | `ClosureRecord` 持久化失败继续 Fail-Closed。`SouvenirArtifact` 别押注机内重度 3DGS/录屏（会抢 90Hz 帧率），参考 `Xangle` 优先用**外置相机/预设轨迹合成 MP4** 或异步推轻量 `.gvrm`/`.spz` 分享页（这里正好用得上免安装 WebXR） |
| **经营与场地汇总视图** | 保留 | 继续纯现算投影，禁落盘双写 |

### 5.2 待决项（Open Decisions）收敛建议

1. **开放内容承载**：**主测极薄原生/Unity OpenXR 壳 + `glTFast` 热载 `.glb`（选配 `UnityGaussianSplatting` 测 `.spz`）**；上游借 `Three-Live` 思路保住 AI 创作效率。**WebXR 首期不进主运行壳**（仅作留念与手机预览），Godot 4 只留作备选对照组。
2. **控制面 + 实时面传输**：PICO/HTC 原生头显首期别急着押注单一 WebTransport 全家桶。优先对比 **“HTTP/WebSocket 控制面 + 裸 UDP `seq` 紧凑二进制位姿帧（<1200B）”** vs **`webtransport-go`（需配本地 CA/`serverCertificateHashes`、pacing 与 WebSocket 回退）**；只有未来确需接浏览器 WebXR 玩家端时，再升 WebTransport 统一入口。
3. **商业收钱与首轮场景**：照 `VAR BOX` / `Hero Zone` 逻辑，首轮先打 **单/双人扫码微舱 + 3 分钟高频体验**（验证解锁率、佩戴引导顺滑度与自动复位），比直接上重人力多组大空间更容易拿闭环数据。
4. **边缘宿主与同步**：单二进制本地服务 + SQLite，升级策略照 `Mender` 留分批灰度与健康检查失败回滚。
5. **打卡留念**：优先测**外置拍摄/预设轨迹模板出 MP4**，把重渲染甩出头显 90Hz 热预算。

### 5.3 首个实证切片（Slice 1）最该验证哪一刀

**别同时铺开 5 个待决项，第一刀只劈最致命的那条根假设：极薄运行壳能否同时做到“免重编分钟级热换开放包 + 厂商大空间地图稳住定位与 72–90Hz + 完结/崩溃全自动复位”。**

用团队手头 **1–2 台 PICO / HTC 企业真机**，一周内跑完一条最小可证伪闭环：

1. **造一个最小开放包**：AI 生成或手搓 1 份 `.glb` + 简化碰撞网格（外加 1 份 **15 万–30 万 Splats 的 `.spz`** 做压力上限对照），入包前过自动化检查（Z-Forward/Y-Up 轴向、道具面数、URP HDR 强制开关、SHA-256 哈希）。
2. **验证免重编与断网自治**：通过本地静态 HTTP（不碰 APK/OBB、不写 `Android/data`）把 `DesiredState` 的 `generation + 1`，实测从发包到头显切换完成的真实分钟数；拔掉外网重启头显，验证从本地缓存恢复。
3. **验证 LBE 地图与两类失败语义**：接入真实 `pbsImportMaps`/`pbsExportMaps`（或 HTC LBSS）+ 物理 ArUco 标定；① 人为制造追踪丢失确认严格 **Fail-Closed 阻断开演**；② 人工强杀头显运行壳进程，验证侧车看门狗能自动拉起并按 `DesiredState` 复位（同时用抓包人为制造 Wi-Fi 丢包，验证后台能区分“网络抖动”而非误报“定位故障”）。
4. **挂上最小变现收尾与硬指标**：用 1 次性扫码/Mock Webhook 签发 `AccessGrant` 跑完 3 分钟体验，落 1 条 `ClosureRecord` 并自动回待机态，**硬记录 4 个数**：双目稳态帧率（90Hz/72Hz 与 30 分钟热降频）、位姿 P99 抖动（UDP 裸帧 vs WebTransport）、场间全自动复位耗时、崩溃恢复耗时。

**剪枝红线**：备选路线（WebXR 浏览器 / Godot 4 / 某种传输协议）只要在真机实测中出现 **“调不到厂商 LBE 地图 API”或“锁不住 72–90Hz”或“断网明文局域网跑不通”** 任一一条，当场淘汰，不在方案里留双轨。
