#!/usr/bin/env python3
"""Verify SpatialCue JSON Schemas, governance docs, anchors, and negative cases."""

import copy
from datetime import datetime
import json
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
SCHEMAS_DIR = ROOT / "contracts"
GOVERNED_DOCS = [ROOT / "AGENTS.md", ROOT / "README.md", ROOT / "docs" / "ARCHITECTURE.md"]
EXPECTED_ANCHOR_COUNT = 13
AGENTS_MAX_LINES = 45

BANNED_TOKENS = {
    "pico",
    "htc",
    "quest",
    "unity",
    "unreal",
    "godot",
    "webxr",
    "visionos",
    "cny",
    "usd",
    "eur",
    "stripe",
    "alipay",
    "wechat",
}
COMPOUND_BRANDS = ("webxr", "visionos", "wechat", "alipay", "stripe")
BANNED_LITERALS = ("room_origin_fixed",)
LOOKAROUND_RE = re.compile(r"\(\?(?:=|!|<=|<!)")
ALPHA_RUN_RE = re.compile(r"[A-Za-z]+")
ACRONYM_SPLIT_RE = re.compile(r"([A-Z]+)([A-Z][a-z])")
CAMEL_SPLIT_RE = re.compile(r"([a-z])([A-Z])")
RFC3339_RE = re.compile(
    r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$"
)


def check_no_hardcoding(text: str, source: str) -> None:
    for run in ALPHA_RUN_RE.findall(text):
        low = run.lower()
        if low in BANNED_TOKENS:
            raise AssertionError(f"{source}: hardcoded banned token {run!r}")
        for brand in COMPOUND_BRANDS:
            if brand in low:
                raise AssertionError(f"{source}: hardcoded compound brand {brand!r} in {run!r}")
        spaced = ACRONYM_SPLIT_RE.sub(r"\1 \2", run)
        spaced = CAMEL_SPLIT_RE.sub(r"\1 \2", spaced)
        for sub in spaced.split():
            if sub.lower() in BANNED_TOKENS:
                raise AssertionError(f"{source}: hardcoded banned token {sub!r} in {run!r}")
    for lit in BANNED_LITERALS:
        if lit in text:
            raise AssertionError(f"{source}: hardcoded banned literal {lit!r}")


def check_schema_node(doc: dict, obj, source: pathlib.Path) -> None:
    if isinstance(obj, dict):
        if obj.get("type") == "object" and ("properties" in obj or "patternProperties" in obj):
            assert obj.get("additionalProperties") is False, (
                f"{source}: object with properties missing additionalProperties: false"
            )
        ref = obj.get("$ref")
        if isinstance(ref, str) and ref.startswith("#/"):
            cur = doc
            for seg in ref[2:].split("/"):
                assert isinstance(cur, dict) and seg in cur, f"{source}: broken $ref {ref}"
                cur = cur[seg]
        pat = obj.get("pattern")
        if isinstance(pat, str):
            assert not LOOKAROUND_RE.search(pat), (
                f"{source}: regex pattern uses non-RE2 lookaround: {pat!r}"
            )
            re.compile(pat)
        pat_props = obj.get("patternProperties")
        if isinstance(pat_props, dict):
            for pat_key, sub in pat_props.items():
                assert not LOOKAROUND_RE.search(pat_key), (
                    f"{source}: patternProperties key uses non-RE2 lookaround: {pat_key!r}"
                )
                re.compile(pat_key)
                check_schema_node(doc, sub, source)
        for key, val in obj.items():
            if key == "patternProperties":
                continue
            check_schema_node(doc, val, source)
    elif isinstance(obj, list):
        for val in obj:
            check_schema_node(doc, val, source)


def is_type(val, expected: str) -> bool:
    if expected == "object":
        return isinstance(val, dict)
    if expected == "array":
        return isinstance(val, list)
    if expected == "string":
        return isinstance(val, str)
    if expected == "boolean":
        return isinstance(val, bool)
    if expected == "integer":
        return isinstance(val, int) and not isinstance(val, bool)
    if expected == "number":
        return isinstance(val, (int, float)) and not isinstance(val, bool)
    if expected == "null":
        return val is None
    raise AssertionError(f"unsupported schema type: {expected}")


def resolve_ref(root_schema: dict, ref: str):
    assert ref.startswith("#/"), f"unsupported external $ref: {ref}"
    cur = root_schema
    for seg in ref[2:].split("/"):
        cur = cur[seg]
    return cur


def validate_rfc3339(val: str, path: str) -> None:
    assert "\n" not in val and "\r" not in val, f"{path}: newline in date-time {val!r}"
    assert RFC3339_RE.fullmatch(val), f"{path}: invalid RFC 3339 date-time {val!r}"
    try:
        datetime.fromisoformat(val.replace("Z", "+00:00"))
    except ValueError as exc:
        raise AssertionError(f"{path}: unparseable RFC 3339 date-time {val!r}: {exc}") from exc


def validate(val, schema, root_schema: dict, path: str = "$") -> None:
    if isinstance(schema, bool):
        if not schema:
            raise AssertionError(f"{path}: property/value forbidden by false schema")
        return
    if "$ref" in schema:
        validate(val, resolve_ref(root_schema, schema["$ref"]), root_schema, path)
    if "const" in schema:
        assert val == schema["const"] and type(val) is type(schema["const"]), (
            f"{path}: expected const {schema['const']!r}, got {val!r}"
        )
    if "enum" in schema:
        assert any(val == e and type(val) is type(e) for e in schema["enum"]), (
            f"{path}: {val!r} not in enum {schema['enum']}"
        )
    if "type" in schema:
        assert is_type(val, schema["type"]), (
            f"{path}: expected {schema['type']}, got {type(val).__name__}"
        )
    if isinstance(val, str):
        if "minLength" in schema:
            assert len(val) >= schema["minLength"], (
                f"{path}: length {len(val)} < minLength {schema['minLength']}"
            )
        if "pattern" in schema:
            assert "\n" not in val and "\r" not in val, (
                f"{path}: newline forbidden in pattern-checked string {val!r}"
            )
            assert re.fullmatch(schema["pattern"], val), (
                f"{path}: {val!r} failed fullmatch pattern {schema['pattern']!r}"
            )
        if schema.get("format") == "date-time":
            validate_rfc3339(val, path)
    if isinstance(val, (int, float)) and not isinstance(val, bool):
        if "minimum" in schema:
            assert val >= schema["minimum"], f"{path}: {val} < minimum {schema['minimum']}"
        if "exclusiveMinimum" in schema:
            assert val > schema["exclusiveMinimum"], (
                f"{path}: {val} <= exclusiveMinimum {schema['exclusiveMinimum']}"
            )
        if "maximum" in schema:
            assert val <= schema["maximum"], f"{path}: {val} > maximum {schema['maximum']}"
        if "exclusiveMaximum" in schema:
            assert val < schema["exclusiveMaximum"], (
                f"{path}: {val} >= exclusiveMaximum {schema['exclusiveMaximum']}"
            )
    if isinstance(val, list):
        if "minItems" in schema:
            assert len(val) >= schema["minItems"], (
                f"{path}: len {len(val)} < minItems {schema['minItems']}"
            )
        if schema.get("uniqueItems"):
            seen = [json.dumps(x, sort_keys=True) for x in val]
            assert len(seen) == len(set(seen)), f"{path}: duplicate array items"
        if "items" in schema:
            for idx, item in enumerate(val):
                validate(item, schema["items"], root_schema, f"{path}[{idx}]")
    if isinstance(val, dict):
        props = schema.get("properties", {})
        pat_props = schema.get("patternProperties", {})
        if "minProperties" in schema:
            assert len(val) >= schema["minProperties"], (
                f"{path}: {len(val)} properties < minProperties {schema['minProperties']}"
            )
        for req in schema.get("required", []):
            assert req in val, f"{path}: missing required {req!r}"
        extra = []
        for key, item in val.items():
            matched_pat = False
            for pat_key, sub in pat_props.items():
                if "\n" not in key and "\r" not in key and re.fullmatch(pat_key, key):
                    matched_pat = True
                    validate(item, sub, root_schema, f"{path}.{key}")
            if key in props:
                validate(item, props[key], root_schema, f"{path}.{key}")
            elif not matched_pat:
                extra.append(key)
        if schema.get("additionalProperties") is False:
            assert not extra, f"{path}: unexpected additionalProperties {sorted(extra)}"
    if "if" in schema:
        matched = True
        try:
            validate(val, schema["if"], root_schema, path)
        except AssertionError:
            matched = False
        if matched and "then" in schema:
            validate(val, schema["then"], root_schema, path)
    if "allOf" in schema:
        for idx, sub in enumerate(schema["allOf"]):
            validate(val, sub, root_schema, f"{path}<allOf[{idx}]>")


def expect_fail(label: str, fn) -> None:
    try:
        fn()
    except AssertionError:
        return
    raise AssertionError(f"negative test [{label}] unexpectedly passed")


def run_structural_and_doc_checks() -> dict[str, dict]:
    schema_paths = sorted(SCHEMAS_DIR.glob("*.schema.json"))
    assert schema_paths, "missing contracts/*.schema.json"
    schemas: dict[str, dict] = {}
    for path in schema_paths:
        text = path.read_text("utf-8")
        check_no_hardcoding(text, str(path.relative_to(ROOT)))
        doc = json.loads(text)
        assert doc.get("$schema") == "https://json-schema.org/draft/2020-12/schema", (
            f"{path}: unexpected $schema"
        )
        for key in ("$id", "title", "$defs"):
            assert doc.get(key), f"{path}: missing {key}"
        check_schema_node(doc, doc, path)
        schemas[path.name] = doc

    for lib_name in ("venue-orchestration.schema.json", "access-and-closure.schema.json"):
        lib = schemas[lib_name]
        assert "properties" not in lib and "required" not in lib, (
            f"{lib_name}: $defs library must not declare root properties/required"
        )

    agents_lines = (ROOT / "AGENTS.md").read_text("utf-8").splitlines()
    assert len(agents_lines) <= AGENTS_MAX_LINES, (
        f"AGENTS.md too long: {len(agents_lines)} > {AGENTS_MAX_LINES}"
    )
    for md in GOVERNED_DOCS:
        text = md.read_text("utf-8")
        rel = str(md.relative_to(ROOT))
        assert "<!--" not in text, f"{rel}: contains html comment"
        check_no_hardcoding(text, rel)
        for target in re.findall(r"\[[^\]]+\]\(([^)#]+)", text):
            if not target.startswith(("http://", "https://", "mailto:")):
                assert (md.parent / target).resolve().exists(), f"{rel}: broken link {target}"

    arch_text = (ROOT / "docs" / "ARCHITECTURE.md").read_text("utf-8")
    anchors = re.findall(
        r"\(\.\./contracts/([^)]+\.schema\.json)\)\s+`#/\$defs/([A-Za-z0-9_]+)`",
        arch_text,
    )
    assert len(anchors) == EXPECTED_ANCHOR_COUNT, (
        f"expected {EXPECTED_ANCHOR_COUNT} ARCHITECTURE.md $defs anchors, found {len(anchors)}"
    )
    for fname, symbol in anchors:
        assert fname in schemas, f"ARCHITECTURE.md references missing schema {fname}"
        assert symbol in schemas[fname]["$defs"], f"{fname} missing $defs/{symbol}"

    print(
        f"ok: {len(schemas)} schemas, {len(anchors)} anchors, "
        f"{len(GOVERNED_DOCS)} governed docs (AGENTS.md {len(agents_lines)} lines)"
    )
    return schemas


def run_fixture_and_negative_tests(schemas: dict[str, dict]) -> None:
    s_cart = schemas["experience-cartridge.schema.json"]
    s_orch = schemas["venue-orchestration.schema.json"]
    s_acct = schemas["access-and-closure.schema.json"]

    def def_schema(name: str) -> dict:
        return {"$ref": f"#/$defs/{name}"}

    h_a = "sha256:" + "a" * 64
    h_b = "sha256:" + "b" * 64
    h_c = "sha256:" + "c" * 64
    ts = "2026-12-25T12:00:00Z"

    pos_cart = {
        "schemaVersion": "1.0",
        "cartridge": {
            "experienceId": "exp_demo",
            "releaseId": "rel_001",
            "title": "Demo Cartridge",
            "supportedLocales": ["zh-CN", "en"],
            "localizedTitles": {"zh-CN": "示例卡带", "en": "Demo Cartridge"},
            "manifestHash": h_a,
            "runtime": {"runtimeKind": "sample_runtime", "runtimeVersion": "abi-1"},
            "entrypoint": "scenes/scene..v2.glb",
            "interactionModel": "interactive",
            "nominalDurationSeconds": 180,
            "spaceRequirement": {
                "minWidthM": 2.5,
                "minDepthM": 2.5,
                "anchorRequirement": "shared_venue_origin",
                "minPlayers": 1,
                "maxPlayers": 4,
            },
            "assets": [
                {"path": "scenes/scene..v2.glb", "sha256": h_b, "bytes": 1024},
                {"path": ".meta/manifest.json", "sha256": h_c, "bytes": 128},
            ],
        },
    }
    validate(pos_cart, s_cart, s_cart)

    zone_local = {
        "zoneId": "z_bay_1",
        "label": "Bay 1",
        "widthM": 3.0,
        "depthM": 3.0,
        "anchorCapability": "local_stage",
        "maxConcurrentHeadsets": 1,
    }
    zone_shared = {
        "zoneId": "z_hall_a",
        "label": "Hall A",
        "widthM": 12.0,
        "depthM": 10.0,
        "anchorCapability": "shared_venue_origin",
        "trackingMapId": "map_hall_a_v1",
        "maxConcurrentHeadsets": 12,
    }
    validate(zone_local, def_schema("SpaceZone"), s_orch)
    validate(zone_shared, def_schema("SpaceZone"), s_orch)

    pos_reg_active = {
        "deviceId": "hd_001",
        "hardwareProfile": "xr_standalone_gen1",
        "credentialFingerprint": h_a,
        "status": "active",
        "enrolledAt": ts,
    }
    pos_reg_revoked = {
        "deviceId": "hd_002",
        "hardwareProfile": "xr_standalone_gen1",
        "credentialFingerprint": h_b,
        "status": "revoked",
        "revokedAt": ts,
        "enrolledAt": ts,
    }
    validate(pos_reg_active, def_schema("HeadsetRegistration"), s_orch)
    validate(pos_reg_revoked, def_schema("HeadsetRegistration"), s_orch)

    pos_tel = {
        "deviceId": "hd_001",
        "bootId": "boot_01",
        "uptimeMs": 42000,
        "installedRuntimes": [{"runtimeKind": "sample_runtime", "runtimeVersion": "abi-1"}],
        "batteryPercent": 85,
        "freeStorageBytes": 16106127360,
        "trackingMapId": "map_hall_a_v1",
        "trackingHealth": "ready",
        "networkHealth": "ok",
        "cachedManifestHashes": [h_a],
    }
    validate(pos_tel, def_schema("DeviceTelemetry"), s_orch)

    latch_venue = {
        "latchId": "lat_01",
        "scope": "venue",
        "active": True,
        "reason": "operator_estop",
        "updatedAt": ts,
    }
    latch_device = {
        "latchId": "lat_02",
        "scope": "device",
        "targetId": "hd_002",
        "active": True,
        "reason": "hardware_fault",
        "updatedAt": ts,
    }
    validate(latch_venue, def_schema("SafetyLatch"), s_orch)
    validate(latch_device, def_schema("SafetyLatch"), s_orch)

    pos_session_run = {
        "sessionId": "ses_01",
        "grantIds": ["gr_01", "gr_02"],
        "zoneId": "z_hall_a",
        "experienceId": "exp_demo",
        "releaseId": "rel_001",
        "manifestHash": h_a,
        "status": "running",
        "locale": "en",
        "seats": [
            {
                "seatIndex": 0,
                "deviceId": "hd_001",
                "locale": "zh-CN",
                "scenePlacement": {"x": 0.0, "y": 0.0, "z": 0.0, "yawDeg": 0.0},
            },
            {"seatIndex": 1, "deviceId": "hd_088"},
        ],
        "swapHistory": [
            {
                "seatIndex": 1,
                "fromDeviceId": "hd_002",
                "toDeviceId": "hd_088",
                "swappedAt": ts,
                "reason": "low_battery",
            }
        ],
        "startedAt": ts,
        "createdAt": ts,
        "updatedAt": ts,
    }
    pos_session_aborted = copy.deepcopy(pos_session_run)
    pos_session_aborted["status"] = "aborted"
    del pos_session_aborted["startedAt"]
    validate(pos_session_run, def_schema("ShowSession"), s_orch)
    validate(pos_session_aborted, def_schema("ShowSession"), s_orch)

    des_idle = {
        "deviceId": "hd_001",
        "hostEpoch": 2,
        "generation": 1,
        "mode": "idle",
        "preloadManifestHashes": [h_b],
        "updatedAt": ts,
    }
    des_estop = {
        "deviceId": "hd_001",
        "hostEpoch": 2,
        "generation": 2,
        "mode": "emergency_stop",
        "updatedAt": ts,
    }
    des_stage = {
        "deviceId": "hd_001",
        "hostEpoch": 2,
        "generation": 3,
        "mode": "stage",
        "sessionId": "ses_01",
        "seatIndex": 0,
        "experienceId": "exp_demo",
        "releaseId": "rel_001",
        "manifestHash": h_a,
        "zoneId": "z_hall_a",
        "locale": "zh-CN",
        "preloadManifestHashes": [h_b],
        "leaseDurationMs": 30000,
        "updatedAt": ts,
    }
    des_running = {
        "deviceId": "hd_001",
        "hostEpoch": 2,
        "generation": 4,
        "mode": "running",
        "sessionId": "ses_01",
        "seatIndex": 0,
        "experienceId": "exp_demo",
        "releaseId": "rel_001",
        "manifestHash": h_a,
        "zoneId": "z_hall_a",
        "locale": "zh-CN",
        "scenePlacement": {"x": 1.0, "y": 0.0, "z": -1.0, "yawDeg": 90.0},
        "leaseDurationMs": 30000,
        "updatedAt": ts,
    }
    for obj in (des_idle, des_estop, des_stage, des_running):
        validate(obj, def_schema("DeviceDesiredState"), s_orch)

    pos_renewal = {
        "deviceId": "hd_001",
        "hostEpoch": 2,
        "generation": 4,
        "leaseDurationMs": 30000,
    }
    validate(pos_renewal, def_schema("LeaseRenewalFrame"), s_orch)

    obs_running = {
        "deviceId": "hd_001",
        "bootId": "boot_01",
        "uptimeMs": 45000,
        "appliedHostEpoch": 2,
        "appliedGeneration": 4,
        "mode": "running",
        "activeSessionId": "ses_01",
        "activeManifestHash": h_a,
    }
    obs_completed = {
        "deviceId": "hd_001",
        "bootId": "boot_01",
        "uptimeMs": 225000,
        "appliedHostEpoch": 2,
        "appliedGeneration": 4,
        "mode": "completed",
        "completedSessionId": "ses_01",
    }
    obs_fault = {
        "deviceId": "hd_001",
        "bootId": "boot_01",
        "uptimeMs": 50000,
        "appliedHostEpoch": 2,
        "appliedGeneration": 4,
        "mode": "fault",
        "errorCode": "TRACKING_LOST",
        "errorDetail": "slam lost",
    }
    for obj in (obs_running, obs_completed, obs_fault):
        validate(obj, def_schema("DeviceObservedState"), s_orch)

    pose_local = {
        "deviceId": "hd_001",
        "streamEpoch": 1,
        "anchorMode": "local_stage",
        "seq": 10,
        "uptimeMs": 1000,
        "positionM": {"x": 0.1, "y": 1.6, "z": -0.2},
        "headingDeg": 359.5,
        "trackingState": "ready",
        "boundaryStatus": "ok",
    }
    pose_shared = {
        "deviceId": "hd_001",
        "streamEpoch": 1,
        "anchorMode": "shared_venue_origin",
        "trackingMapId": "map_hall_a_v1",
        "seq": 11,
        "uptimeMs": 1050,
        "positionM": {"x": 1.2, "y": 1.65, "z": -0.4},
        "headingDeg": 0.0,
        "trackingState": "ready",
        "boundaryStatus": "near_wall",
    }
    validate(pose_local, def_schema("DevicePoseFrame"), s_orch)
    validate(pose_shared, def_schema("DevicePoseFrame"), s_orch)

    prox_frame = {
        "deviceId": "hd_001",
        "trackingMapId": "map_hall_a_v1",
        "seq": 11,
        "timestampMs": 1055,
        "proximityRisk": "warning",
        "nearbyPeers": [
            {
                "peerDeviceId": "hd_088",
                "positionM": {"x": 2.0, "y": 1.6, "z": -0.5},
                "peerTrackingState": "ready",
            }
        ],
    }
    validate(prox_frame, def_schema("SafetyProximityFrame"), s_orch)

    pos_grant_issued = {
        "grantId": "gr_01",
        "issuer": "pos_gateway_a",
        "experienceId": "exp_demo",
        "seatCount": 1,
        "externalOrderRef": "ORD-1",
        "price": {"minorUnits": 4900, "currency": "USD"},
        "status": "issued",
        "issuedAt": ts,
        "expiresAt": ts,
    }
    pos_grant_reserved = copy.deepcopy(pos_grant_issued)
    pos_grant_reserved["status"] = "reserved"
    validate(pos_grant_issued, def_schema("AccessGrant"), s_acct)
    validate(pos_grant_reserved, def_schema("AccessGrant"), s_acct)

    pos_closure = {
        "recordId": "rec_01",
        "sessionId": "ses_01",
        "grantIds": ["gr_01", "gr_02"],
        "zoneId": "z_hall_a",
        "experienceId": "exp_demo",
        "releaseId": "rel_001",
        "manifestHash": h_a,
        "participatingDeviceIds": ["hd_001", "hd_002", "hd_088"],
        "seatSwaps": [
            {
                "seatIndex": 1,
                "fromDeviceId": "hd_002",
                "toDeviceId": "hd_088",
                "swappedAt": ts,
                "reason": "low_battery",
            }
        ],
        "outcome": "completed",
        "startedAt": ts,
        "endedAt": ts,
        "settledAmount": {"minorUnits": 9800, "currency": "USD"},
    }
    pos_closure_fault = copy.deepcopy(pos_closure)
    pos_closure_fault["outcome"] = "faulted"
    pos_closure_fault["faultSummary"] = "headset crashed"
    validate(pos_closure, def_schema("ClosureRecord"), s_acct)
    validate(pos_closure_fault, def_schema("ClosureRecord"), s_acct)

    neg_count = 0

    def fail_case(label: str, fn) -> None:
        nonlocal neg_count
        expect_fail(label, fn)
        neg_count += 1

    # 1. Cross-platform path traversal & trailing-newline bypasses
    bad_paths = [
        "../a",
        "a/../b",
        "./a",
        "/a",
        "a//b",
        r"\etc\passwd",
        r"C:\win",
        r"foo\bar",
        "a\x00b",
        "   ",
        "scenes/main.glb\n",
    ]
    for bad_path in bad_paths:
        b = copy.deepcopy(pos_cart)
        b["cartridge"]["entrypoint"] = bad_path
        fail_case(f"entrypoint {bad_path!r}", lambda b=b: validate(b, s_cart, s_cart))
        b2 = copy.deepcopy(pos_cart)
        b2["cartridge"]["assets"][0]["path"] = bad_path
        fail_case(f"asset path {bad_path!r}", lambda b2=b2: validate(b2, s_cart, s_cart))

    # 2. Hash formatting, newline bypass, and forbidden self-declared maxPackageBytes
    b = copy.deepcopy(pos_cart)
    b["cartridge"]["assets"][0]["sha256"] = "b" * 64
    fail_case("unprefixed blob sha256", lambda: validate(b, s_cart, s_cart))
    b = copy.deepcopy(pos_cart)
    b["cartridge"]["manifestHash"] = "sha256:short"
    fail_case("short manifestHash", lambda: validate(b, s_cart, s_cart))
    b = copy.deepcopy(pos_cart)
    b["cartridge"]["manifestHash"] = h_a + "\n"
    fail_case("manifestHash trailing newline", lambda: validate(b, s_cart, s_cart))
    b = copy.deepcopy(pos_cart)
    b["cartridge"]["maxPackageBytes"] = 1024
    fail_case("cartridge forbidden maxPackageBytes", lambda: validate(b, s_cart, s_cart))

    # 3. RFC 3339 date-time validation
    for bad_ts in ("not-a-timestamp", "2026-12-25 12:00:00", "2026-13-45T99:00:00Z"):
        b = copy.deepcopy(pos_reg_active)
        b["enrolledAt"] = bad_ts
        fail_case(f"invalid date-time {bad_ts!r}", lambda b=b: validate(b, def_schema("HeadsetRegistration"), s_orch))

    # 4. HeadsetRegistration revocation rules
    b = copy.deepcopy(pos_reg_revoked)
    del b["revokedAt"]
    fail_case("revoked missing revokedAt", lambda: validate(b, def_schema("HeadsetRegistration"), s_orch))
    b = copy.deepcopy(pos_reg_active)
    b["revokedAt"] = ts
    fail_case("active with revokedAt", lambda: validate(b, def_schema("HeadsetRegistration"), s_orch))

    # 5. DeviceTelemetry removed wall-clock/derived fields & empty trackingMapId
    for bad_key, bad_val in (("online", True), ("reportedAt", ts), ("trackingMapId", "")):
        b = copy.deepcopy(pos_tel)
        b[bad_key] = bad_val
        fail_case(f"telemetry bad {bad_key}", lambda b=b: validate(b, def_schema("DeviceTelemetry"), s_orch))

    # 6. SafetyLatch scope rules
    b = copy.deepcopy(latch_venue)
    b["targetId"] = "z_hall_a"
    fail_case("venue latch with targetId", lambda: validate(b, def_schema("SafetyLatch"), s_orch))
    b = copy.deepcopy(latch_device)
    del b["targetId"]
    fail_case("device latch missing targetId", lambda: validate(b, def_schema("SafetyLatch"), s_orch))

    # 7. SpaceZone conditional trackingMapId
    b = copy.deepcopy(zone_shared)
    del b["trackingMapId"]
    fail_case("shared zone missing trackingMapId", lambda: validate(b, def_schema("SpaceZone"), s_orch))
    b = copy.deepcopy(zone_local)
    b["trackingMapId"] = "map_unexpected"
    fail_case("local zone with trackingMapId", lambda: validate(b, def_schema("SpaceZone"), s_orch))

    # 8. ShowSession startedAt rules
    b = copy.deepcopy(pos_session_aborted)
    b["startedAt"] = ts
    fail_case("aborted session with startedAt", lambda: validate(b, def_schema("ShowSession"), s_orch))
    b = copy.deepcopy(pos_session_run)
    del b["startedAt"]
    fail_case("running session missing startedAt", lambda: validate(b, def_schema("ShowSession"), s_orch))

    # 9. DeviceDesiredState rules (epoch, lease, preload, session fields)
    for missing_key in ("sessionId", "seatIndex", "manifestHash", "leaseDurationMs"):
        b = copy.deepcopy(des_running)
        del b[missing_key]
        fail_case(f"running desired missing {missing_key}", lambda b=b: validate(b, def_schema("DeviceDesiredState"), s_orch))
    b = copy.deepcopy(des_running)
    b["preloadManifestHashes"] = [h_b]
    fail_case("running desired with preloadManifestHashes", lambda: validate(b, def_schema("DeviceDesiredState"), s_orch))
    b = copy.deepcopy(des_estop)
    b["preloadManifestHashes"] = [h_b]
    fail_case("emergency_stop desired with preloadManifestHashes", lambda: validate(b, def_schema("DeviceDesiredState"), s_orch))
    b = copy.deepcopy(des_idle)
    b["leaseDurationMs"] = 30000
    fail_case("idle desired with leaseDurationMs", lambda: validate(b, def_schema("DeviceDesiredState"), s_orch))
    b = copy.deepcopy(des_estop)
    b["leaseDurationMs"] = 30000
    fail_case("emergency_stop desired with leaseDurationMs", lambda: validate(b, def_schema("DeviceDesiredState"), s_orch))
    b = copy.deepcopy(des_idle)
    b["sessionId"] = "ses_01"
    fail_case("idle desired with sessionId", lambda: validate(b, def_schema("DeviceDesiredState"), s_orch))
    b = copy.deepcopy(des_idle)
    b["hostEpoch"] = 0
    fail_case("desired hostEpoch 0", lambda: validate(b, def_schema("DeviceDesiredState"), s_orch))
    b = copy.deepcopy(des_idle)
    b["generation"] = 0
    fail_case("desired generation 0", lambda: validate(b, def_schema("DeviceDesiredState"), s_orch))

    # 10. DeviceObservedState rules
    for missing_key in ("activeSessionId", "activeManifestHash"):
        b = copy.deepcopy(obs_running)
        del b[missing_key]
        fail_case(f"running observed missing {missing_key}", lambda b=b: validate(b, def_schema("DeviceObservedState"), s_orch))
    b = copy.deepcopy(obs_fault)
    del b["errorCode"]
    fail_case("fault observed missing errorCode", lambda: validate(b, def_schema("DeviceObservedState"), s_orch))
    b = copy.deepcopy(obs_completed)
    del b["completedSessionId"]
    fail_case("completed observed missing completedSessionId", lambda: validate(b, def_schema("DeviceObservedState"), s_orch))
    b = copy.deepcopy(obs_completed)
    b["completedGeneration"] = 4
    fail_case("completed observed forbidden completedGeneration", lambda: validate(b, def_schema("DeviceObservedState"), s_orch))

    # 11. DevicePoseFrame & NearbyPeerPose rules
    b = copy.deepcopy(pose_shared)
    b["zoneId"] = "z_hall_a"
    fail_case("pose forbidden zoneId", lambda: validate(b, def_schema("DevicePoseFrame"), s_orch))
    b = copy.deepcopy(pose_shared)
    b["streamEpoch"] = 0
    fail_case("pose streamEpoch 0", lambda: validate(b, def_schema("DevicePoseFrame"), s_orch))
    b = copy.deepcopy(pose_shared)
    del b["trackingMapId"]
    fail_case("shared pose missing trackingMapId", lambda: validate(b, def_schema("DevicePoseFrame"), s_orch))
    b = copy.deepcopy(pose_local)
    b["trackingMapId"] = "map_unexpected"
    fail_case("local pose with trackingMapId", lambda: validate(b, def_schema("DevicePoseFrame"), s_orch))
    b = copy.deepcopy(pose_shared)
    b["headingDeg"] = 360.0
    fail_case("pose headingDeg 360.0", lambda: validate(b, def_schema("DevicePoseFrame"), s_orch))
    b = copy.deepcopy(prox_frame)
    b["nearbyPeers"][0]["distanceM"] = 0.81
    fail_case("nearbyPeer forbidden distanceM", lambda: validate(b, def_schema("SafetyProximityFrame"), s_orch))

    # 12. AccessGrant constraints
    b = copy.deepcopy(pos_grant_issued)
    b["seatCount"] = 0
    fail_case("grant seatCount 0", lambda: validate(b, def_schema("AccessGrant"), s_acct))
    b = copy.deepcopy(pos_grant_issued)
    b["price"]["currency"] = "usd"
    fail_case("grant lowercase currency", lambda: validate(b, def_schema("AccessGrant"), s_acct))
    b = copy.deepcopy(pos_grant_issued)
    b["price"]["minorUnits"] = -1
    fail_case("grant negative minorUnits", lambda: validate(b, def_schema("AccessGrant"), s_acct))

    # 13. ClosureRecord rules
    b = copy.deepcopy(pos_closure)
    b["elapsedSeconds"] = 180
    fail_case("closure forbidden elapsedSeconds", lambda: validate(b, def_schema("ClosureRecord"), s_acct))
    b = copy.deepcopy(pos_closure)
    b["artifacts"] = []
    fail_case("closure forbidden artifacts", lambda: validate(b, def_schema("ClosureRecord"), s_acct))
    b = copy.deepcopy(pos_closure)
    b["grantIds"] = []
    fail_case("closure empty grantIds", lambda: validate(b, def_schema("ClosureRecord"), s_acct))
    b = copy.deepcopy(pos_closure_fault)
    del b["faultSummary"]
    fail_case("faulted closure missing faultSummary", lambda: validate(b, def_schema("ClosureRecord"), s_acct))
    b = copy.deepcopy(pos_closure_fault)
    b["faultSummary"] = ""
    fail_case("faulted closure empty faultSummary", lambda: validate(b, def_schema("ClosureRecord"), s_acct))

    # 14. Anti-hardcoding tokenizer self-test (including all 6 previously escaped compounds)
    must_catch = [
        "pico_sdk",
        "quest3",
        "unity_2022",
        "amount_cny",
        "amountCny",
        "stripe",
        "alipay",
        "USD",
        "WebXR",
        "visionOS",
        "WeChatPay",
        "AliPay",
        "USDPrice",
        "CNYPrice",
        "room_origin_fixed",
    ]
    for bad_sample in must_catch:
        fail_case(f"guard catches {bad_sample}", lambda s=bad_sample: check_no_hardcoding(s, "selftest"))
    for ok_sample in ("community", "request", "question", "status", "custom", "epoch"):
        check_no_hardcoding(ok_sample, "selftest")

    # 15. BCP 47 locale rules across cartridge, session, seat, and desired state
    for bad_loc in ("zh_CN", "123", "en\n", "", "english"):
        b = copy.deepcopy(pos_cart)
        b["cartridge"]["supportedLocales"] = [bad_loc]
        fail_case(f"supportedLocales bad {bad_loc!r}", lambda b=b: validate(b, s_cart, s_cart))
        b2 = copy.deepcopy(pos_cart)
        b2["cartridge"]["localizedTitles"] = {bad_loc: "Title"}
        fail_case(f"localizedTitles bad key {bad_loc!r}", lambda b2=b2: validate(b2, s_cart, s_cart))
        b3 = copy.deepcopy(pos_session_run)
        b3["locale"] = bad_loc
        fail_case(f"session bad locale {bad_loc!r}", lambda b3=b3: validate(b3, def_schema("ShowSession"), s_orch))
        b4 = copy.deepcopy(pos_session_run)
        b4["seats"][0]["locale"] = bad_loc
        fail_case(f"seat bad locale {bad_loc!r}", lambda b4=b4: validate(b4, def_schema("ShowSession"), s_orch))
    b = copy.deepcopy(pos_cart)
    b["cartridge"]["supportedLocales"] = ["zh-CN", "zh-CN"]
    fail_case("duplicate supportedLocales", lambda: validate(b, s_cart, s_cart))
    b = copy.deepcopy(pos_cart)
    b["cartridge"]["localizedTitles"] = {}
    fail_case("empty localizedTitles", lambda: validate(b, s_cart, s_cart))
    b = copy.deepcopy(pos_cart)
    b["cartridge"]["localizedTitles"] = {"zh-CN": ""}
    fail_case("empty localizedTitles value", lambda: validate(b, s_cart, s_cart))
    b = copy.deepcopy(des_idle)
    b["locale"] = "en"
    fail_case("idle desired with locale", lambda: validate(b, def_schema("DeviceDesiredState"), s_orch))
    b = copy.deepcopy(des_estop)
    b["locale"] = "zh-CN"
    fail_case("emergency_stop desired with locale", lambda: validate(b, def_schema("DeviceDesiredState"), s_orch))

    print(f"ok: all positive fixtures and {neg_count} negative tests passed")


def main() -> int:
    schemas = run_structural_and_doc_checks()
    run_fixture_and_negative_tests(schemas)
    return 0


if __name__ == "__main__":
    sys.exit(main())
