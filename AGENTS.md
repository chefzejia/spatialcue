# SpatialCue

面向 AI 时代强交互 XR 的体验卡带规范、自动验卡脚手架（Verification Harness）与 2–200 台头显极简场馆运行底座；**不做** AI 3D 生成模型或重型编辑器，**不做**原生平板控制端，**不绑死**特定头显厂商、游戏引擎或云服务，**不越界**承担物理供电、防盗或重型门店 ERP。

## 项目专属约束

1. **端侧双层解耦与零重编**：常驻运营壳（`Device Daemon`）永不因内容更新重编；引擎无关的共享契约画在 `Device Daemon ↔ Guest` 协议层，而非 3D 资产格式层。
2. **2–200 台与大小空间统一模型**：`SpaceZone` 统一 `local_stage` 与 `shared_venue_origin`；`AccessGrant`（纯权益）、`ShowSession`（运行编组与热换机）、`DeviceDesiredState`（单调 `generation` 声明式收敛）权属严格分离；跨场次 $O(1)$ 安全面与场次隔离不透明交互总线分离；内容分发采用 CAS 去重与限流预载。
3. **分层 Fail-Closed 与离线自治**：卡带哈希/预算/运行时兼容性、`AccessGrant` 有效性、`trackingHealth == ready` 与 `ClosureRecord` 持久写入无法证明时严格阻断开演；网络抖动（`networkHealth`）与空间定位故障显式区分；本地 Edge Host 须断网可独立营业。
4. **长期文档与契约反硬编码红线**：核心契约与长期文档仅用现在时陈述生效边界，禁硬编码特定硬件厂商、游戏引擎、币种、支付渠道或阶段性计划（由下方验证命令机械拦截）。

## 修改与验证

```bash
python3 - <<'PY'
import json, pathlib, re
root = pathlib.Path(".")
schemas = sorted(root.glob("contracts/*.schema.json")); assert schemas, "missing schemas"
banned_re = re.compile(r"\b(?:" + "|".join(["pi"+"co","h"+"tc","que"+"st","uni"+"ty","unr"+"eal","go"+"dot","web"+"xr","c"+"ny"]) + r")\b", re.I)
banned_lit = ("amount"+"C"+"ny", "revenue"+"C"+"ny", "room_origin_"+"fixed")
def check_text(text, p):
    m = banned_re.search(text); assert not m, f"{p} hardcoded token: {m.group(0)}"
    for lit in banned_lit: assert lit not in text, f"{p} hardcoded literal: {lit}"
def check_node(doc, obj, p):
    if isinstance(obj, dict):
        if obj.get("type") == "object" and "properties" in obj:
            assert obj.get("additionalProperties") is False, f"{p} missing additionalProperties: false"
        ref = obj.get("$ref")
        if isinstance(ref, str) and ref.startswith("#/"):
            cur = doc
            for seg in ref[2:].split("/"): assert seg in cur, f"{p} broken ref {ref}"; cur = cur[seg]
        for v in obj.values(): check_node(doc, v, p)
    elif isinstance(obj, list):
        for v in obj: check_node(doc, v, p)
for p in schemas:
    text = p.read_text("utf-8"); check_text(text, p); doc = json.loads(text)
    for k in ("$schema", "$id", "title", "$defs"): assert doc.get(k), f"{p} missing {k}"
    check_node(doc, doc, p)
agents_lines = (root / "AGENTS.md").read_text("utf-8").splitlines()
assert len(agents_lines) <= 55, f"AGENTS.md too long: {len(agents_lines)}"
for md in [root / "AGENTS.md", root / "README.md", *sorted(root.glob("docs/*.md"))]:
    text = md.read_text("utf-8"); check_text(text, md); assert "\x3c!--" not in text, f"{md} html comment"
    for t in re.findall(r"\[[^\]]+\]\(([^)#]+)", text):
        if not t.startswith(("http://", "https://", "mailto:")): assert (md.parent / t).resolve().exists(), f"{md} broken link: {t}"
print(f"ok: {len(schemas)} schemas and markdown links verified (AGENTS.md {len(agents_lines)} lines)")
PY
```

## 按需路由

- [项目说明](README.md)：定位、分工与核心架构切割。
- [架构契约](docs/ARCHITECTURE.md)：分层 DAG、原语权属、规模不变量、失败边界与淘汰决策。
- [体验卡带契约](contracts/experience-cartridge.schema.json)：`ExperienceCartridge`、`RuntimeTarget`、`SpaceRequirement`、`ResourceBudget` 与 `ContentBlob`。
- [场馆编排与 Guest 契约](contracts/venue-orchestration.schema.json)：`SpaceZone`、`HeadsetNode`、`ShowSession`、`DeviceDesiredState`/`ObservedState`、`SpatialSafetyFrame` 与 `GuestSessionContext`。
- [准入授权与闭环账本契约](contracts/access-and-closure.schema.json)：`MoneyAmount`、`AccessGrant`、`ExternalArtifactRef` 与 `ClosureRecord`。
