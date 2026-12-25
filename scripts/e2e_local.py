#!/usr/bin/env python3
"""2-player local E2E: Blender 5.2 -> Godot 4.8 PCK -> sc-verify -> edge-host -> 2x Godot + HMAC-UDP."""

import hashlib
import json
import pathlib
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request

ROOT = pathlib.Path(__file__).resolve().parent.parent
RECYCLE_EXIT_CODE = 42


def free_port(kind: int) -> int:
    with socket.socket(socket.AF_INET, kind) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def http_json(url: str, method: str = "GET", body=None, headers: dict | None = None) -> tuple[int, object]:
    hdrs = dict(headers or {})
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    try:
        with urllib.request.urlopen(req, timeout=5) as res:
            raw = res.read().decode("utf-8")
            return res.status, json.loads(raw) if raw else None
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8")
        return e.code, json.loads(raw) if raw else None


def wait_until(desc: str, timeout_sec: float, fn):
    deadline = time.monotonic() + timeout_sec
    last_err = None
    while time.monotonic() < deadline:
        try:
            val = fn()
            if val:
                return val
        except Exception as exc:
            last_err = exc
        time.sleep(0.2)
    raise AssertionError(f"timeout waiting for {desc} (last_err={last_err})")


class GodotSupervisor:
    def __init__(self, name: str, cmd: list[str]):
        self.name = name
        self.cmd = cmd
        self.stop_event = threading.Event()
        self.proc: subprocess.Popen | None = None
        self.logs: list[str] = []
        self.lock = threading.Lock()
        self.recycle_count = 0
        self.unexpected_exits: list[int] = []
        self.thread = threading.Thread(target=self._run, daemon=True)

    def start(self) -> None:
        self.thread.start()

    def _run(self) -> None:
        while not self.stop_event.is_set():
            proc = subprocess.Popen(
                self.cmd, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, bufsize=1,
            )
            with self.lock:
                self.proc = proc
            assert proc.stdout is not None
            for line in proc.stdout:
                with self.lock:
                    self.logs.append(line.rstrip("\n"))
            rc = proc.wait()
            if self.stop_event.is_set():
                return
            if rc == RECYCLE_EXIT_CODE:
                with self.lock:
                    self.recycle_count += 1
                continue
            with self.lock:
                self.unexpected_exits.append(rc)
            return

    def stop(self) -> None:
        self.stop_event.set()
        with self.lock:
            p = self.proc
        if p is not None and p.poll() is None:
            p.terminate()
            try:
                p.wait(timeout=5)
            except subprocess.TimeoutExpired:
                p.kill()
                p.wait(timeout=3)
        self.thread.join(timeout=5)

    def has_log(self, needle: str) -> bool:
        with self.lock:
            return any(needle in ln for ln in self.logs)

    def count_log(self, needle: str) -> int:
        with self.lock:
            return sum(1 for ln in self.logs if needle in ln)

    def tail(self, n: int = 35) -> str:
        with self.lock:
            return f"[{self.name}]\n" + "\n".join(self.logs[-n:])


def main() -> int:
    sc_verify = ROOT / "bin" / "sc-verify"
    edge_host = ROOT / "bin" / "edge-host"
    if not sc_verify.exists() or not edge_host.exists():
        raise RuntimeError("build bin/sc-verify and bin/edge-host first")

    op_token = "e2e-op-token"
    op_hdr = {"X-Operator-Token": op_token}
    devices = [
        ("hd_godot_1", "sha256:" + hashlib.sha256(b"e2e-hd-1").hexdigest(), "-0.35,1.5"),
        ("hd_godot_2", "sha256:" + hashlib.sha256(b"e2e-hd-2").hexdigest(), "0.35,1.5"),
    ]

    with tempfile.TemporaryDirectory(prefix="sc-e2e-") as td:
        tmp = pathlib.Path(td)
        cas_dir = tmp / "cas"
        db_path = tmp / "venue.db"

        print("[e2e] building alpha & beta interactive cartridges (Blender 5.2 + Godot 4.8 + sc-verify)...")
        build_res = subprocess.run(
            [sys.executable, str(ROOT / "scripts" / "build_demo_cartridges.py"), "--out-cas", str(cas_dir), "--sc-verify", str(sc_verify)],
            capture_output=True, text=True, check=True, timeout=120,
        )
        carts = json.loads(build_res.stdout)
        alpha, beta = carts["alpha"], carts["beta"]

        http_port = free_port(socket.SOCK_STREAM)
        udp_port = free_port(socket.SOCK_DGRAM)
        base_url = f"http://127.0.0.1:{http_port}"

        edge_proc = subprocess.Popen(
            [
                str(edge_host),
                "--listen", f"127.0.0.1:{http_port}",
                "--udp-listen", f"127.0.0.1:{udp_port}",
                "--db", str(db_path),
                "--cas", str(cas_dir),
                "--operator-token", op_token,
                "--telemetry-ttl-ms", "8000",
                "--lease-ms", "4000",
            ],
            stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
        )
        sups: list[GodotSupervisor] = []
        sup_cold: GodotSupervisor | None = None
        try:
            wait_until("edge-host ready", 10, lambda: http_json(f"{base_url}/api/v1/overview", headers=op_hdr)[0] == 200)

            st, _ = http_json(f"{base_url}/api/v1/zones", "POST", {
                "zoneId": "z_hall_a", "label": "Hall A", "widthM": 8.0, "depthM": 8.0,
                "anchorCapability": "shared_venue_origin", "trackingMapId": "map_hall_a", "maxConcurrentHeadsets": 8,
            }, op_hdr)
            assert st == 200

            for info in (alpha, beta):
                manifest = json.loads(pathlib.Path(info["manifestPath"]).read_text("utf-8"))["cartridge"]
                st, body = http_json(f"{base_url}/api/v1/cartridges/register", "POST", manifest, op_hdr)
                assert st == 201, f"register failed: {st} {body}"

            cmds = {}
            for dev_id, fp, start_pos in devices:
                st, body = http_json(f"{base_url}/api/v1/headsets/enroll", "POST", {
                    "deviceId": dev_id, "hardwareProfile": "desktop_sim", "credentialFingerprint": fp,
                }, op_hdr)
                assert st == 201, f"enroll {dev_id} failed: {st} {body}"
                udp_key_hex = body["udpKeyHex"]
                cmds[dev_id] = [
                    "godot", "--headless", "--path", str(ROOT / "runtime" / "godot-shell"), "--",
                    f"--edge-url={base_url}",
                    f"--udp-host=127.0.0.1",
                    f"--udp-port={udp_port}",
                    f"--udp-key-hex={udp_key_hex}",
                    f"--device-id={dev_id}",
                    f"--fingerprint={fp}",
                    f"--cache-dir={tmp / ('cache_' + dev_id)}",
                    "--anchor-mode=shared_venue_origin",
                    "--tracking-map-id=map_hall_a",
                    f"--start-pos={start_pos}",
                    "--zone-size=8,8",
                    "--auto-play",
                ]
                s = GodotSupervisor(dev_id, cmds[dev_id])
                s.start()
                sups.append(s)

            def overview():
                st, ov = http_json(f"{base_url}/api/v1/overview", headers=op_hdr)
                return ov if st == 200 else None

            def both_online():
                ov = overview()
                if not ov:
                    return False
                online_ids = {h["registration"]["deviceId"] for h in ov["headsets"] if h.get("online")}
                return {"hd_godot_1", "hd_godot_2"}.issubset(online_ids)

            def both_live_poses():
                ov = overview()
                if not ov:
                    return False
                pose_ids = {p["deviceId"] for p in (ov.get("livePoses") or [])}
                return {"hd_godot_1", "hd_godot_2"}.issubset(pose_ids)

            wait_until("both headsets online", 20, both_online)
            wait_until("both headsets live UDP poses", 15, both_live_poses)
            for s in sups:
                wait_until(
                    f"{s.name} critical proximity UDP frame",
                    15,
                    lambda s=s: s.has_log("[udp_safety] proximity risk=critical peers=1"),
                )
            print("[e2e] 2x Godot <-> Go HMAC-SHA256 binary UDP interop verified (risk=critical, peers=1, livePoses active)")

            def session_status(sid: str):
                ov = overview()
                if not ov:
                    return None
                for sess in ov["sessions"]:
                    if sess["sessionId"] == sid:
                        return sess["status"]
                return None

            # --- 2-player Session Alpha (beacons synced via Tier 1 Room) ---
            st, _ = http_json(f"{base_url}/api/v1/grants", "POST", {
                "grantId": "gr_alpha", "issuer": "e2e", "experienceId": alpha["experienceId"], "seatCount": 2,
            }, op_hdr)
            assert st == 201
            st, body = http_json(f"{base_url}/api/v1/sessions", "POST", {
                "sessionId": "ses_alpha", "grantIds": ["gr_alpha"], "zoneId": "z_hall_a",
                "manifestHash": alpha["manifestHash"],
                "locale": "en",
                "seats": [
                    {"seatIndex": 0, "deviceId": "hd_godot_1", "locale": "zh-CN"},
                    {"seatIndex": 1, "deviceId": "hd_godot_2"},
                ],
            }, op_hdr)
            assert st == 201, f"launch alpha failed: {st} {body}"

            wait_until("ses_alpha closed", 30, lambda: session_status("ses_alpha") == "closed")
            assert sups[0].has_log("[cartridge:alpha] staged glb") and sups[1].has_log("[cartridge:alpha] staged glb"), (
                f"alpha glb not staged on both:\n{sups[0].tail()}\n{sups[1].tail()}"
            )
            assert sups[0].has_log("locale=zh-CN") and sups[1].has_log("locale=en"), (
                f"alpha per-seat/inherited locale missing:\n{sups[0].tail()}\n{sups[1].tail()}"
            )
            assert sups[0].has_log("claim beacon_0") and sups[1].has_log("claim beacon_2"), (
                f"alpha cooperative CAS claims missing:\n{sups[0].tail()}\n{sups[1].tail()}"
            )
            assert sups[0].has_log("lease renewed") or sups[1].has_log("lease renewed"), (
                f"lease renewal log missing:\n{sups[0].tail()}"
            )
            print("[e2e] 2-player ses_alpha completed with locale override (zh-CN/en), cooperative Tier 1 CAS/KV sync & closure #1")

            # --- 2-player Session Beta (verifies clean exit-42 recycle on BOTH headsets + zh-CN session locale + monotonic streamEpoch UDP survival) ---
            pre_beta_prox = [s.count_log("[udp_safety] proximity risk=critical peers=1") for s in sups]
            st, _ = http_json(f"{base_url}/api/v1/grants", "POST", {
                "grantId": "gr_beta", "issuer": "e2e", "experienceId": beta["experienceId"], "seatCount": 2,
            }, op_hdr)
            assert st == 201
            st, body = http_json(f"{base_url}/api/v1/sessions", "POST", {
                "sessionId": "ses_beta", "grantIds": ["gr_beta"], "zoneId": "z_hall_a",
                "manifestHash": beta["manifestHash"],
                "locale": "zh-CN",
                "seats": [{"seatIndex": 0, "deviceId": "hd_godot_1"}, {"seatIndex": 1, "deviceId": "hd_godot_2"}],
            }, op_hdr)
            assert st == 201, f"launch beta failed: {st} {body}"

            wait_until("ses_beta closed", 30, lambda: session_status("ses_beta") == "closed")
            for idx, s in enumerate(sups):
                assert s.recycle_count >= 1, f"{s.name} did not recycle exit 42:\n{s.tail()}"
                assert s.has_log("epoch=2"), f"{s.name} did not persist incremented streamEpoch=2:\n{s.tail()}"
                wait_until(
                    f"{s.name} post-recycle critical proximity UDP frame",
                    15,
                    lambda s=s, prev=pre_beta_prox[idx]: s.count_log("[udp_safety] proximity risk=critical peers=1") > prev,
                )
            def both_fresh_live_poses():
                ov = overview()
                if not ov:
                    return False
                fresh_ids = {p["deviceId"] for p in (ov.get("livePoses") or []) if not p.get("stale")}
                return {"hd_godot_1", "hd_godot_2"}.issubset(fresh_ids)
            wait_until("both headsets fresh UDP poses post-recycle", 10, both_fresh_live_poses)
            assert sups[0].has_log("[cartridge:beta] staged glb") and sups[0].has_log("locale=zh-CN") and sups[1].has_log("locale=zh-CN"), (
                f"beta zh-CN session locale missing:\n{sups[0].tail()}\n{sups[1].tail()}"
            )
            assert sups[0].has_log("claim switch_a") and sups[1].has_log("claim switch_b"), (
                f"beta cooperative switch claims missing:\n{sups[0].tail()}\n{sups[1].tail()}"
            )
            assert sups[0].has_log("set_kv door=open") or sups[1].has_log("set_kv door=open"), (
                f"beta door=open missing:\n{sups[0].tail()}\n{sups[1].tail()}"
            )
            print("[e2e] 2-player ses_beta completed after exit-42 clean recycle on both headsets (streamEpoch=2 + live UDP verified) & closure #2")

            ov = overview()
            assert len(ov["closures"]) == 2
            assert set(ov["closures"][0]["participatingDeviceIds"]) == {"hd_godot_1", "hd_godot_2"}
            for s in sups:
                s.stop()
            sups.clear()

            # --- Cold boot idle check + SafetyLatch emergency stop ---
            sup_cold = GodotSupervisor("hd_godot_1_cold", cmds["hd_godot_1"])
            sup_cold.start()
            wait_until("cold boot idle", 15, lambda: sup_cold.has_log("cold boot idle"))

            def hd1_observed():
                ov = overview()
                if not ov:
                    return None
                for h in ov["headsets"]:
                    if h["registration"]["deviceId"] == "hd_godot_1":
                        return (h.get("observed") or {}).get("mode")
                return None

            wait_until("cold boot observed idle", 15, lambda: hd1_observed() == "idle")
            st, _ = http_json(f"{base_url}/api/v1/latches", "POST", {
                "latchId": "lat_e2e", "scope": "venue", "active": True, "reason": "e2e_estop",
            }, op_hdr)
            assert st == 200
            wait_until("observed emergency_stop", 15, lambda: hd1_observed() == "emergency_stop")
            assert sup_cold.has_log("safety_overlay=true"), f"safety overlay missing:\n{sup_cold.tail()}"
            assert not sup_cold.unexpected_exits, f"unexpected exits: {sup_cold.unexpected_exits}\n{sup_cold.tail()}"
            print("[e2e] cold boot idle & venue SafetyLatch emergency_stop overlay verified")
            return 0
        except Exception:
            for s in sups:
                print(s.tail(), file=sys.stderr)
            if sup_cold is not None:
                print(sup_cold.tail(), file=sys.stderr)
            raise
        finally:
            for s in sups:
                s.stop()
            if sup_cold is not None:
                sup_cold.stop()
            edge_proc.terminate()
            try:
                edge_proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                edge_proc.kill()
                edge_proc.wait(timeout=3)


if __name__ == "__main__":
    sys.exit(main())
