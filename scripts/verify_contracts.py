#!/usr/bin/env python3
"""Verify SpatialCue JSON Schemas, governance docs, anchors, and negative cases."""

import copy
import json
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
SCHEMAS_DIR = ROOT / "contracts"
GOVERNED_DOCS = [ROOT / "AGENTS.md", ROOT / "README.md", ROOT / "docs" / "ARCHITECTURE.md"]
EXPECTED_ANCHOR_COUNT = 11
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
BANNED_LITERALS = ("room_origin_fixed",)
LOOKAROUND_RE = re.compile(r"\(\?(?:=|!|<=|<!)")
CAMEL_SPLIT_RE = re.compile(r"([a-z])([A-Z])")
NON_ALPHA_SPLIT_RE = re.compile(r"[^A-Za-z]+")


def tokenize_for_guard(text: str) -> list[str]:
    spaced = CAMEL_SPLIT_RE.sub(r"\1 \2", text)
    return [tok.lower() for tok in NON_ALPHA_SPLIT_RE.split(spaced) if tok]


def check_no_hardcoding(text: str, source: str) -> None:
    for tok in tokenize_for_guard(text):
        if tok in BANNED_TOKENS:
            raise AssertionError(f"{source}: hardcoded banned token {tok!r}")
    for lit in BANNED_LITERALS:
        if lit in text:
            raise AssertionError(f"{source}: hardcoded banned literal {lit!r}")


def check_schema_node(doc: dict, obj, source: pathlib.Path) -> None:
    if isinstance(obj, dict):
        if obj.get("type") == "object" and "properties" in obj:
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
        for val in obj.values():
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
            assert re.search(schema["pattern"], val), (
                f"{path}: {val!r} failed pattern {schema['pattern']!r}"
            )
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
        for req in schema.get("required", []):
            assert req in val, f"{path}: missing required {req!r}"
        if schema.get("additionalProperties") is False:
            extra = set(val.keys()) - set(props.keys())
            assert not extra, f"{path}: unexpected additionalProperties {sorted(extra)}"
        for key, item in val.items():
            if key in props:
                validate(item, props[key], root_schema, f"{path}.{key}")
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

    def def_schema(root_doc: dict, name: str) -> dict:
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
            "contentHash": h_a,
            "runtime": {"runtimeKind": "sample_runtime", "runtimeVersion": "1.0.0"},
            "entrypoint": "scenes/scene..v2.glb",
            "interactionModel": "interactive",
            "nominalDurationSeconds": 180,
            "maxPackageBytes": 268435456,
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
    validate(zone_local, def_schema(s_orch, "SpaceZone"), s_orch)
    validate(zone_shared, def_schema(s_orch, "SpaceZone"), s_orch)

    pos_reg = {
        "deviceId": "hd_001",
        "hardwareProfile": "xr_standalone_gen1",
        "credentialFingerprint": h_a,
        "enrolledAt": ts,
    }
    validate(pos_reg, def_schema(s_orch, "HeadsetRegistration"), s_orch)

    pos_tel = {
        "deviceId": "hd_001",
        "reportedAt": ts,
        "online": True,
        "installedRuntimes": [{"runtimeKind": "sample_runtime", "runtimeVersion": "1.0.0"}],
        "batteryPercent": 85,
        "freeStorageBytes": 16106127360,
        "trackingMapId": "map_hall_a_v1",
        "trackingHealth": "ready",
        "networkHealth": "ok",
        "cachedReleaseIds": ["rel_001"],
    }
    validate(pos_tel, def_schema(s_orch, "DeviceTelemetry"), s_orch)

    pos_session = {
        "sessionId": "ses_01",
        "grantIds": ["gr_01", "gr_02"],
        "zoneId": "z_hall_a",
        "experienceId": "exp_demo",
        "releaseId": "rel_001",
        "status": "running",
        "seats": [
            {
                "seatIndex": 0,
                "deviceId": "hd_001",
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
    validate(pos_session, def_schema(s_orch, "ShowSession"), s_orch)

    des_idle = {
        "deviceId": "hd_001",
        "generation": 1,
        "mode": "idle",
        "preloadReleaseIds": ["rel_002"],
        "leaseExpiresAt": ts,
        "updatedAt": ts,
    }
    des_stage = {
        "deviceId": "hd_001",
        "generation": 2,
        "mode": "stage",
        "sessionId": "ses_01",
        "seatIndex": 0,
        "experienceId": "exp_demo",
        "releaseId": "rel_001",
        "zoneId": "z_hall_a",
        "preloadReleaseIds": ["rel_002"],
        "leaseExpiresAt": ts,
        "updatedAt": ts,
    }
    des_running = {
        "deviceId": "hd_001",
        "generation": 3,
        "mode": "running",
        "sessionId": "ses_01",
        "seatIndex": 0,
        "experienceId": "exp_demo",
        "releaseId": "rel_001",
        "zoneId": "z_hall_a",
        "scenePlacement": {"x": 1.0, "y": 0.0, "z": -1.0, "yawDeg": 90.0},
        "leaseExpiresAt": ts,
        "updatedAt": ts,
    }
    for obj in (des_idle, des_stage, des_running):
        validate(obj, def_schema(s_orch, "DeviceDesiredState"), s_orch)

    obs_running = {
        "deviceId": "hd_001",
        "appliedGeneration": 3,
        "mode": "running",
        "activeSessionId": "ses_01",
        "activeReleaseId": "rel_001",
        "observedAt": ts,
    }
    obs_completed = {
        "deviceId": "hd_001",
        "appliedGeneration": 3,
        "mode": "completed",
        "completedSessionId": "ses_01",
        "completedGeneration": 3,
        "observedAt": ts,
    }
    obs_fault = {
        "deviceId": "hd_001",
        "appliedGeneration": 3,
        "mode": "fault",
        "errorCode": "TRACKING_LOST",
        "errorDetail": "slam lost",
        "observedAt": ts,
    }
    for obj in (obs_running, obs_completed, obs_fault):
        validate(obj, def_schema(s_orch, "DeviceObservedState"), s_orch)

    pose_local = {
        "deviceId": "hd_001",
        "zoneId": "z_bay_1",
        "anchorMode": "local_stage",
        "seq": 10,
        "timestampMs": 1000,
        "positionM": {"x": 0.1, "y": 1.6, "z": -0.2},
        "headingDeg": 359.5,
        "boundaryStatus": "ok",
    }
    pose_shared = {
        "deviceId": "hd_001",
        "zoneId": "z_hall_a",
        "anchorMode": "shared_venue_origin",
        "trackingMapId": "map_hall_a_v1",
        "seq": 11,
        "timestampMs": 1050,
        "positionM": {"x": 1.2, "y": 1.65, "z": -0.4},
        "headingDeg": 0.0,
        "boundaryStatus": "near_wall",
    }
    validate(pose_local, def_schema(s_orch, "DevicePoseFrame"), s_orch)
    validate(pose_shared, def_schema(s_orch, "DevicePoseFrame"), s_orch)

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
                "distanceM": 0.81,
            }
        ],
    }
    validate(prox_frame, def_schema(s_orch, "SafetyProximityFrame"), s_orch)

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
    validate(pos_grant_issued, def_schema(s_acct, "AccessGrant"), s_acct)
    validate(pos_grant_reserved, def_schema(s_acct, "AccessGrant"), s_acct)

    pos_closure = {
        "recordId": "rec_01",
        "sessionId": "ses_01",
        "grantIds": ["gr_01", "gr_02"],
        "zoneId": "z_hall_a",
        "experienceId": "exp_demo",
        "releaseId": "rel_001",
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
    validate(pos_closure, def_schema(s_acct, "ClosureRecord"), s_acct)

    neg_count = 0

    def fail_case(label: str, fn) -> None:
        nonlocal neg_count
        expect_fail(label, fn)
        neg_count += 1

    # 1. Cross-platform path traversal bypasses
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
    ]
    for bad_path in bad_paths:
        b = copy.deepcopy(pos_cart)
        b["cartridge"]["entrypoint"] = bad_path
        fail_case(f"entrypoint {bad_path!r}", lambda b=b: validate(b, s_cart, s_cart))
        b2 = copy.deepcopy(pos_cart)
        b2["cartridge"]["assets"][0]["path"] = bad_path
        fail_case(f"asset path {bad_path!r}", lambda b2=b2: validate(b2, s_cart, s_cart))

    # 2. Hash formatting
    b = copy.deepcopy(pos_cart)
    b["cartridge"]["assets"][0]["sha256"] = "b" * 64
    fail_case("unprefixed blob sha256", lambda: validate(b, s_cart, s_cart))
    b = copy.deepcopy(pos_cart)
    b["cartridge"]["contentHash"] = "sha256:short"
    fail_case("short contentHash", lambda: validate(b, s_cart, s_cart))

    # 3. SpaceZone conditional trackingMapId
    b = copy.deepcopy(zone_shared)
    del b["trackingMapId"]
    fail_case("shared zone missing trackingMapId", lambda: validate(b, def_schema(s_orch, "SpaceZone"), s_orch))
    b = copy.deepcopy(zone_local)
    b["trackingMapId"] = "map_unexpected"
    fail_case("local zone with trackingMapId", lambda: validate(b, def_schema(s_orch, "SpaceZone"), s_orch))

    # 4. DeviceDesiredState conditional rules
    for missing_key in ("sessionId", "seatIndex"):
        b = copy.deepcopy(des_running)
        del b[missing_key]
        fail_case(f"running desired missing {missing_key}", lambda b=b: validate(b, def_schema(s_orch, "DeviceDesiredState"), s_orch))
    b = copy.deepcopy(des_running)
    b["preloadReleaseIds"] = ["rel_002"]
    fail_case("running desired with preloadReleaseIds", lambda: validate(b, def_schema(s_orch, "DeviceDesiredState"), s_orch))
    b = copy.deepcopy(des_idle)
    b["sessionId"] = "ses_01"
    fail_case("idle desired with sessionId", lambda: validate(b, def_schema(s_orch, "DeviceDesiredState"), s_orch))
    b = copy.deepcopy(des_idle)
    b["generation"] = 0
    fail_case("desired generation 0", lambda: validate(b, def_schema(s_orch, "DeviceDesiredState"), s_orch))
    b = copy.deepcopy(des_idle)
    del b["leaseExpiresAt"]
    fail_case("desired missing leaseExpiresAt", lambda: validate(b, def_schema(s_orch, "DeviceDesiredState"), s_orch))

    # 5. DeviceObservedState conditional rules
    b = copy.deepcopy(obs_fault)
    del b["errorCode"]
    fail_case("fault observed missing errorCode", lambda: validate(b, def_schema(s_orch, "DeviceObservedState"), s_orch))
    for missing_key in ("completedSessionId", "completedGeneration"):
        b = copy.deepcopy(obs_completed)
        del b[missing_key]
        fail_case(f"completed observed missing {missing_key}", lambda b=b: validate(b, def_schema(s_orch, "DeviceObservedState"), s_orch))

    # 6. DevicePoseFrame conditional & angle bounds
    b = copy.deepcopy(pose_shared)
    del b["trackingMapId"]
    fail_case("shared pose missing trackingMapId", lambda: validate(b, def_schema(s_orch, "DevicePoseFrame"), s_orch))
    b = copy.deepcopy(pose_local)
    b["trackingMapId"] = "map_unexpected"
    fail_case("local pose with trackingMapId", lambda: validate(b, def_schema(s_orch, "DevicePoseFrame"), s_orch))
    b = copy.deepcopy(pose_shared)
    b["headingDeg"] = 360.0
    fail_case("pose headingDeg 360.0", lambda: validate(b, def_schema(s_orch, "DevicePoseFrame"), s_orch))

    # 7. DeviceTelemetry empty trackingMapId
    b = copy.deepcopy(pos_tel)
    b["trackingMapId"] = ""
    fail_case("telemetry empty trackingMapId", lambda: validate(b, def_schema(s_orch, "DeviceTelemetry"), s_orch))

    # 8. AccessGrant constraints
    b = copy.deepcopy(pos_grant_issued)
    b["seatCount"] = 0
    fail_case("grant seatCount 0", lambda: validate(b, def_schema(s_acct, "AccessGrant"), s_acct))
    b = copy.deepcopy(pos_grant_issued)
    b["price"]["currency"] = "usd"
    fail_case("grant lowercase currency", lambda: validate(b, def_schema(s_acct, "AccessGrant"), s_acct))
    b = copy.deepcopy(pos_grant_issued)
    b["price"]["minorUnits"] = -1
    fail_case("grant negative minorUnits", lambda: validate(b, def_schema(s_acct, "AccessGrant"), s_acct))

    # 9. ClosureRecord forbidden subtracted fields & empty grantIds
    b = copy.deepcopy(pos_closure)
    b["elapsedSeconds"] = 180
    fail_case("closure forbidden elapsedSeconds", lambda: validate(b, def_schema(s_acct, "ClosureRecord"), s_acct))
    b = copy.deepcopy(pos_closure)
    b["artifacts"] = []
    fail_case("closure forbidden artifacts", lambda: validate(b, def_schema(s_acct, "ClosureRecord"), s_acct))
    b = copy.deepcopy(pos_closure)
    b["grantIds"] = []
    fail_case("closure empty grantIds", lambda: validate(b, def_schema(s_acct, "ClosureRecord"), s_acct))

    # 10. Anti-hardcoding tokenizer self-test
    must_catch = [
        "pico_sdk",
        "quest3",
        "unity_2022",
        "amount_cny",
        "amountCny",
        "stripe",
        "alipay",
        "USD",
        "room_origin_fixed",
    ]
    for bad_sample in must_catch:
        fail_case(f"guard catches {bad_sample}", lambda s=bad_sample: check_no_hardcoding(s, "selftest"))
    for ok_sample in ("community", "request", "question", "status", "custom"):
        check_no_hardcoding(ok_sample, "selftest")

    print(f"ok: all positive fixtures and {neg_count} negative tests passed")


def main() -> int:
    schemas = run_structural_and_doc_checks()
    run_fixture_and_negative_tests(schemas)
    return 0


if __name__ == "__main__":
    sys.exit(main())
