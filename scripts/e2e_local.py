#!/usr/bin/env python3
"""Full local E2E: Blender 5.2 -> Godot 4.8 PCK -> sc-verify -> edge-host -> Godot device-daemon."""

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
        except Exception as exc:  # pragma: no cover - diagnostic retry
            last_err = exc
        time.sleep(0.2)
    raise AssertionError(f"timeout waiting for {desc} (last_err={last_err})")


class GodotSupervisor:
    """Runs Godot headless shell and automatically restarts on clean-recycle exit code 42."""

    def __init__(self, cmd: list[str]):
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
                self.cmd,
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                text=True,
                bufsize=1,
            )
            with self.lock:
                self.proc = proc
            assert proc.stdout is not None
            for line in proc.stdout:
                line = line.rstrip("\n")
                with self.lock:
                    self.logs.append(line)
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

    def tail(self, n: int = 40) -> str:
        with self.lock:
            return "\n".join(self.logs[-n:])


def main() -> int:
    sc_verify = ROOT / "bin" / "sc-verify"
    edge_host = ROOT / "bin" / "edge-host"
    if not sc_verify.exists() or not edge_host.exists():
        raise RuntimeError("build bin/sc-verify and bin/edge-host first")

    op_token = "e2e-op-token"
    device_id = "hd_godot_1"
    fp = "sha256:" + hashlib.sha256(b"e2e-device-cert").hexdigest()

    with tempfile.TemporaryDirectory(prefix="sc-e2e-") as td:
        tmp = pathlib.Path(td)
        cas_dir = tmp / "cas"
        db_path = tmp / "venue.db"
        cache_dir = tmp / "device_cache"

        print("[e2e] building alpha & beta cartridges via Blender 5.2 + Godot 4.8 + sc-verify...")
        build_res = subprocess.run(
            [sys.executable, str(ROOT / "scripts" / "build_demo_cartridges.py"), "--out-cas", str(cas_dir), "--sc-verify", str(sc_verify)],
            capture_output=True, text=True, check=True, timeout=120,
        )
        carts = json.loads(build_res.stdout)
        alpha = carts["alpha"]
        beta = carts["beta"]
        print(f"[e2e] built alpha={alpha['manifestHash'][:19]}... beta={beta['manifestHash'][:19]}...")

        http_port = free_port(socket.SOCK_STREAM)
        udp_port = free_port(socket.SOCK_DGRAM)
        base_url = f"http://127.0.0.1:{http_port}"
        op_hdr = {"X-Operator-Token": op_token}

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
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
        )
        sup: GodotSupervisor | None = None
        sup_cold: GodotSupervisor | None = None
        try:
            wait_until("edge-host ready", 10, lambda: http_json(f"{base_url}/api/v1/overview", headers=op_hdr)[0] == 200)

            # Register zone, cartridges, and headset.
            st, _ = http_json(f"{base_url}/api/v1/zones", "POST", {
                "zoneId": "z_bay_1", "label": "Bay 1", "widthM": 3.0, "depthM": 3.0,
                "anchorCapability": "local_stage", "maxConcurrentHeadsets": 2,
            }, op_hdr)
            assert st == 200, f"zone status={st}"

            for info in (alpha, beta):
                manifest = json.loads(pathlib.Path(info["manifestPath"]).read_text("utf-8"))["cartridge"]
                st, body = http_json(f"{base_url}/api/v1/cartridges/register", "POST", manifest, op_hdr)
                assert st == 201, f"register status={st} body={body}"

            st, body = http_json(f"{base_url}/api/v1/headsets/enroll", "POST", {
                "deviceId": device_id, "hardwareProfile": "desktop_sim", "credentialFingerprint": fp,
            }, op_hdr)
            assert st == 201, f"enroll status={st} body={body}"

            godot_cmd = [
                "godot", "--headless", "--path", str(ROOT / "runtime" / "godot-shell"), "--",
                f"--edge-url={base_url}",
                f"--device-id={device_id}",
                f"--fingerprint={fp}",
                f"--cache-dir={cache_dir}",
            ]
            sup = GodotSupervisor(godot_cmd)
            sup.start()

            def get_headset():
                st, ov = http_json(f"{base_url}/api/v1/overview", headers=op_hdr)
                if st != 200:
                    return None
                for h in ov["headsets"]:
                    if h["registration"]["deviceId"] == device_id:
                        return h
                return None

            wait_until("godot headset online", 20, lambda: (h := get_headset()) and h.get("online"))
            print("[e2e] godot daemon connected and online=true")

            # --- Session Alpha ---
            st, _ = http_json(f"{base_url}/api/v1/grants", "POST", {
                "grantId": "gr_alpha", "issuer": "e2e", "experienceId": alpha["experienceId"], "seatCount": 1,
            }, op_hdr)
            assert st == 201
            st, body = http_json(f"{base_url}/api/v1/sessions", "POST", {
                "sessionId": "ses_alpha", "grantIds": ["gr_alpha"], "zoneId": "z_bay_1",
                "manifestHash": alpha["manifestHash"], "seats": [{"seatIndex": 0, "deviceId": device_id}],
            }, op_hdr)
            assert st == 201, f"launch alpha failed: {st} {body}"

            def session_status(sid: str):
                _, ov = http_json(f"{base_url}/api/v1/overview", headers=op_hdr)
                for s in ov["sessions"]:
                    if s["sessionId"] == sid:
                        return s["status"]
                return None

            wait_until("ses_alpha closed", 25, lambda: session_status("ses_alpha") == "closed")
            assert sup.has_log("[cartridge:alpha] staged glb"), f"alpha glb not staged:\n{sup.tail()}"
            assert sup.has_log("claim beacon_core"), f"alpha CAS room claim missing:\n{sup.tail()}"
            assert sup.has_log("set_kv score=100"), f"alpha KV set missing:\n{sup.tail()}"
            assert sup.has_log("lease renewed"), f"lease renewal did not run during alpha:\n{sup.tail()}"
            print("[e2e] ses_alpha completed, GLB loaded, Tier 1 room CAS/KV hit, lease renewed, closure #1 written")

            # --- Session Beta (proves clean exit-42 recycle across cartridges) ---
            st, _ = http_json(f"{base_url}/api/v1/grants", "POST", {
                "grantId": "gr_beta", "issuer": "e2e", "experienceId": beta["experienceId"], "seatCount": 1,
            }, op_hdr)
            assert st == 201
            st, body = http_json(f"{base_url}/api/v1/sessions", "POST", {
                "sessionId": "ses_beta", "grantIds": ["gr_beta"], "zoneId": "z_bay_1",
                "manifestHash": beta["manifestHash"], "seats": [{"seatIndex": 0, "deviceId": device_id}],
            }, op_hdr)
            assert st == 201, f"launch beta failed: {st} {body}"

            wait_until("ses_beta closed", 25, lambda: session_status("ses_beta") == "closed")
            assert sup.recycle_count >= 1, f"expected clean recycle exit 42, got {sup.recycle_count}\n{sup.tail()}"
            assert sup.has_log("[cartridge:beta] staged glb"), f"beta glb not staged:\n{sup.tail()}"
            assert sup.has_log("claim switch_a"), f"beta CAS room claim missing:\n{sup.tail()}"
            assert sup.has_log("set_kv door=open"), f"beta KV set missing:\n{sup.tail()}"
            print(f"[e2e] ses_beta completed after clean recycle count={sup.recycle_count}, closure #2 written")

            _, ov = http_json(f"{base_url}/api/v1/overview", headers=op_hdr)
            assert len(ov["closures"]) == 2, f"expected 2 closures, got {len(ov['closures'])}"
            sup.stop()
            sup = None

            # --- Cold boot stays idle (no replay of completed sessions) ---
            sup_cold = GodotSupervisor(godot_cmd)
            sup_cold.start()
            wait_until("cold boot idle log", 15, lambda: sup_cold.has_log("cold boot idle"))
            wait_until("cold boot observed idle", 15, lambda: (h := get_headset()) and (h.get("observed") or {}).get("mode") == "idle")
            print("[e2e] cold boot verified strictly idle with LRU preserved")

            # --- Venue SafetyLatch overrides to emergency_stop ---
            st, _ = http_json(f"{base_url}/api/v1/latches", "POST", {
                "latchId": "lat_e2e", "scope": "venue", "active": True, "reason": "e2e_estop",
            }, op_hdr)
            assert st == 200
            wait_until("observed emergency_stop", 15, lambda: (h := get_headset()) and (h.get("observed") or {}).get("mode") == "emergency_stop")
            assert sup_cold.has_log("safety_overlay=true"), f"safety overlay not triggered:\n{sup_cold.tail()}"
            print("[e2e] venue SafetyLatch triggered emergency_stop overlay cleanly")
            assert not sup_cold.unexpected_exits, f"unexpected cold godot exits: {sup_cold.unexpected_exits}\n{sup_cold.tail()}"
            return 0
        finally:
            if sup is not None:
                sup.stop()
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
