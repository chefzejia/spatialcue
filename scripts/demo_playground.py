#!/usr/bin/env python3
"""One-command interactive macOS playground: edge-host + Web Radar + 2x playable Godot 4.8 windows."""

import argparse
import hashlib
import json
import pathlib
import shutil
import signal
import subprocess
import sys
import threading
import time
import urllib.request

ROOT = pathlib.Path(__file__).resolve().parent.parent
RECYCLE_EXIT_CODE = 42


def http_json(url: str, method: str = "GET", body=None, headers: dict | None = None):
    hdrs = dict(headers or {})
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    with urllib.request.urlopen(req, timeout=5) as res:
        raw = res.read().decode("utf-8")
        return res.status, json.loads(raw) if raw else None


class WindowSupervisor:
    def __init__(self, label: str, cmd: list[str], stop_event: threading.Event):
        self.label = label
        self.cmd = cmd
        self.stop_event = stop_event
        self.proc: subprocess.Popen | None = None
        self.thread = threading.Thread(target=self._run, daemon=True)

    def start(self) -> None:
        self.thread.start()

    def _run(self) -> None:
        while not self.stop_event.is_set():
            proc = subprocess.Popen(self.cmd)
            self.proc = proc
            rc = proc.wait()
            if self.stop_event.is_set():
                return
            if rc == RECYCLE_EXIT_CODE:
                print(f"[playground] {self.label} cleanly recycled (exit 42) -> relaunching...", flush=True)
                continue
            print(f"[playground] {self.label} exited with code {rc}", flush=True)
            return

    def stop(self) -> None:
        p = self.proc
        if p is not None and p.poll() is None:
            p.terminate()
            try:
                p.wait(timeout=4)
            except subprocess.TimeoutExpired:
                p.kill()
        self.thread.join(timeout=4)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--http-port", type=int, default=18443)
    parser.add_argument("--udp-port", type=int, default=17400)
    parser.add_argument("--token", default="demo-op-token")
    parser.add_argument("--workdir", default="/tmp/spatialcue-playground")
    parser.add_argument("--locale", default="", help="Optional default BCP 47 locale passed to headsets (e.g. zh-CN or en)")
    parser.add_argument("--headless", action="store_true", help="Run headless (smoke/CI mode)")
    args = parser.parse_args()

    sc_verify = ROOT / "bin" / "sc-verify"
    edge_host = ROOT / "bin" / "edge-host"
    if not sc_verify.exists() or not edge_host.exists():
        print("Building bin/sc-verify and bin/edge-host...")
        subprocess.run(["go", "build", "-o", str(sc_verify), "./cmd/sc-verify"], cwd=ROOT, check=True)
        subprocess.run(["go", "build", "-o", str(edge_host), "./cmd/edge-host"], cwd=ROOT, check=True)

    work = pathlib.Path(args.workdir)
    if work.exists():
        shutil.rmtree(work)
    cas_dir = work / "cas"
    db_path = work / "venue.db"
    cas_dir.mkdir(parents=True)

    print("[playground] building interactive demo cartridges...")
    build_res = subprocess.run(
        [sys.executable, str(ROOT / "scripts" / "build_demo_cartridges.py"), "--out-cas", str(cas_dir), "--sc-verify", str(sc_verify)],
        capture_output=True, text=True, check=True,
    )
    carts = json.loads(build_res.stdout)

    base_url = f"http://127.0.0.1:{args.http_port}"
    op_hdr = {"X-Operator-Token": args.token}
    edge_proc = subprocess.Popen([
        str(edge_host),
        "--listen", f"127.0.0.1:{args.http_port}",
        "--udp-listen", f"127.0.0.1:{args.udp_port}",
        "--db", str(db_path),
        "--cas", str(cas_dir),
        "--operator-token", args.token,
        "--telemetry-ttl-ms", "15000",
        "--lease-ms", "30000",
    ])
    stop_event = threading.Event()
    sups: list[WindowSupervisor] = []

    def handle_sig(_sig, _frame):
        stop_event.set()

    signal.signal(signal.SIGINT, handle_sig)
    signal.signal(signal.SIGTERM, handle_sig)

    try:
        for _ in range(50):
            try:
                if http_json(f"{base_url}/api/v1/overview", headers=op_hdr)[0] == 200:
                    break
            except Exception:
                time.sleep(0.15)

        http_json(f"{base_url}/api/v1/zones", "POST", {
            "zoneId": "z_hall_a", "label": "Hall A", "widthM": 8.0, "depthM": 8.0,
            "anchorCapability": "shared_venue_origin", "trackingMapId": "map_hall_a", "maxConcurrentHeadsets": 8,
        }, op_hdr)
        http_json(f"{base_url}/api/v1/zones", "POST", {
            "zoneId": "z_bay_1", "label": "Bay 1", "widthM": 4.0, "depthM": 4.0,
            "anchorCapability": "local_stage", "maxConcurrentHeadsets": 2,
        }, op_hdr)
        for info in (carts["alpha"], carts["beta"]):
            manifest = json.loads(pathlib.Path(info["manifestPath"]).read_text("utf-8"))["cartridge"]
            http_json(f"{base_url}/api/v1/cartridges/register", "POST", manifest, op_hdr)

        specs = [
            ("hd_1", "-0.65,2.2", "40,120"),
            ("hd_2", "0.65,2.2", "680,120"),
        ]
        for dev_id, start_pos, win_pos in specs:
            fp = "sha256:" + hashlib.sha256(dev_id.encode()).hexdigest()
            _, enrolled = http_json(f"{base_url}/api/v1/headsets/enroll", "POST", {
                "deviceId": dev_id, "hardwareProfile": "desktop_sim", "credentialFingerprint": fp,
            }, op_hdr)
            cmd = ["godot"]
            if args.headless:
                cmd.append("--headless")
            cmd += [
                "--path", str(ROOT / "runtime" / "godot-shell"), "--",
                f"--edge-url={base_url}",
                f"--udp-host=127.0.0.1",
                f"--udp-port={args.udp_port}",
                f"--udp-key-hex={enrolled['udpKeyHex']}",
                f"--device-id={dev_id}",
                f"--fingerprint={fp}",
                f"--cache-dir={work / ('cache_' + dev_id)}",
                "--anchor-mode=shared_venue_origin",
                "--tracking-map-id=map_hall_a",
                f"--start-pos={start_pos}",
                "--zone-size=8,8",
                f"--window-title=SpatialCue {dev_id}",
                f"--window-pos={win_pos}",
            ]
            if args.locale:
                cmd.append(f"--locale={args.locale}")
            sup = WindowSupervisor(dev_id, cmd, stop_event)
            sup.start()
            sups.append(sup)

        print(
            "\n=== SpatialCue Interactive Playground Ready / 互动演练场已就绪 ===\n"
            f"  Web Ops Console / 离线中控台 : {base_url}/\n"
            f"  Operator Token / 操作员口令  : {args.token}\n"
            "  Headsets / 头显窗口          : hd_1 & hd_2 (shared_venue_origin map_hall_a)\n"
            "  Controls / 操作              : WASD/Arrows move · Click-look or Q/E turn · Click/F/Space interact · ESC free cursor\n"
            "  Press Ctrl+C to stop / 按 Ctrl+C 退出.\n",
            flush=True,
        )
        while not stop_event.is_set():
            time.sleep(0.5)
        return 0
    finally:
        stop_event.set()
        for sup in sups:
            sup.stop()
        edge_proc.terminate()
        try:
            edge_proc.wait(timeout=4)
        except subprocess.TimeoutExpired:
            edge_proc.kill()


if __name__ == "__main__":
    sys.exit(main())
