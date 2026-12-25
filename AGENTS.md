# SpatialCue

面向后 AI 内容爆发期的 XR 空间体验极速上架、声明式开演与商业收钱闭环系统，聚焦 PICO / HTC XR 头显阵地，让 AI Agent 可开箱即用完成校验、上架与运维；**不做** AI 眼镜统一渲染，**不做**重型内容编辑器，**不绑死**单一游戏引擎或重型门店 ERP。

## 项目专属约束

1. **内容与壳彻底解耦**：`Experience` 是不可变开放内容包；更新内容或上架新体验**严禁**重新编译发版头显主程序。
2. **硬件聚焦与声明式收敛**：首期只面向 PICO / HTC XR 头显。设备控制采用声明式 `DesiredState` / `ObservedState` 收敛（带单调 `generation`），严禁退化为多表命令状态机；实时物理空间位姿采用“最新帧覆盖旧帧、宁丢不重传”语义，严禁与控制面状态混写。
3. **准入、账本与物理安全 Fail-Closed**：`AccessGrant` 授权校验失败、体验包哈希或兼容性未通过、物理空间定位异常或 `ClosureLedger` 持久写入失败时严格阻断开演（Fail-Closed）；宿主主机只是可替换 Shell，核心契约必须让 Agent 开箱即用。
4. **技术栈未锁死原则**：头显渲染承载路线、实时与控制传输协议、支付渠道与宿主语言均记为 `docs/ARCHITECTURE.md` 待实证项，进项目拿 PICO / HTC 真机验证后拍板，不得在原语契约层夹带 Unity 或特定厂商私有假设。

## 修改与验证

```bash
python3 - <<'PY'
import json, pathlib, re
root = pathlib.Path(".")
schemas = sorted(root.glob("contracts/*.schema.json"))
assert schemas, "missing contracts/*.schema.json"
def check_refs(doc, obj, p):
    if isinstance(obj, dict):
        ref = obj.get("$ref")
        if isinstance(ref, str) and ref.startswith("#/"):
            cur = doc
            for seg in ref[2:].split("/"):
                assert seg in cur, f"{p} broken ref {ref}"; cur = cur[seg]
        for v in obj.values(): check_refs(doc, v, p)
    elif isinstance(obj, list):
        for v in obj: check_refs(doc, v, p)
for p in schemas:
    doc = json.loads(p.read_text("utf-8"))
    for k in ("$schema", "$id", "title", "$defs"): assert doc.get(k), f"{p} missing {k}"
    check_refs(doc, doc, p)
for md in [root / "AGENTS.md", root / "README.md", *sorted(root.glob("docs/*.md"))]:
    text = md.read_text("utf-8")
    assert "\x3c!--" not in text, f"{md} contains html comment"
    for target in re.findall(r"\[[^\]]+\]\(([^)#]+)", text):
        if not target.startswith(("http://", "https://", "mailto:")):
            assert (md.parent / target).resolve().exists(), f"{md} broken link: {target}"
print(f"ok: {len(schemas)} schemas and markdown links verified")
PY
```

## 按需路由

- [项目说明](README.md)：人话版定位、旧模式断舍离与真机首切片。
- [架构契约](docs/ARCHITECTURE.md)：核心原语表、`Truth / Derived / Cache` 权属、DAG、失败边界、淘汰方案与待实证项。
- [外部生态深研](docs/RESEARCH.md)：2025–2026 同类项目矩阵、同行者雷达、踩坑清单与首切片校准建议。
- [开放体验包契约](contracts/experience-package.schema.json)：`ExperiencePackage` 定义。
- [设备声明式收敛与空间安全契约](contracts/device-reconciliation.schema.json)：`HeadsetNode`、`DeviceDesiredState`、`DeviceObservedState`、`SpatialSafetyFrame` 定义。
- [准入授权与闭环账本契约](contracts/access-and-closure.schema.json)：`AccessGrant`、`SouvenirArtifact`、`ClosureRecord` 定义。
