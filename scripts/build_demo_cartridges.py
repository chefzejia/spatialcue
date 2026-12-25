#!/usr/bin/env python3
"""Build demo OpenXR cartridges via Blender 5.2 -> Godot 4.8 PCKPacker -> sc-verify CAS."""

import argparse
import json
import pathlib
import shutil
import subprocess
import sys
import tempfile

ROOT = pathlib.Path(__file__).resolve().parent.parent

# Remember Blender uses Z-up; export_yup=True maps Blender (x, y, z) -> glTF/Godot (x, z, -y).
BLENDER_ALPHA_SCRIPT = r"""
import bpy, sys
out_path = sys.argv[-1]
bpy.ops.wm.read_factory_settings(use_empty=True)

def make_mat(name, col, emit=0.0):
    m = bpy.data.materials.new(name)
    m.use_nodes = True
    bsdf = m.node_tree.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = col
    if emit > 0.0:
        bsdf.inputs["Emission Color"].default_value = col
        bsdf.inputs["Emission Strength"].default_value = emit
    return m

ped_mat = make_mat("PedestalMat", (0.14, 0.19, 0.27, 1.0))
core_mat = make_mat("CoreMat", (0.28, 0.38, 0.48, 1.0), 0.3)

positions = [(-1.6, 1.2), (0.0, 2.0), (1.6, 1.2)]
for i, (x, y) in enumerate(positions):
    bpy.ops.mesh.primitive_cylinder_add(radius=0.38, depth=0.85, location=(x, y, 0.425))
    ped = bpy.context.active_object
    ped.name = f"Pedestal_{i}"
    ped.data.materials.append(ped_mat)

    bpy.ops.mesh.primitive_ico_sphere_add(subdivisions=2, radius=0.22, location=(x, y, 1.2))
    core = bpy.context.active_object
    core.name = f"Core_{i}"
    core.data.materials.append(core_mat)

bpy.ops.mesh.primitive_cylinder_add(radius=0.65, depth=0.2, location=(0.0, 1.0, 0.1))
reactor = bpy.context.active_object
reactor.name = "CenterReactor"
reactor.data.materials.append(make_mat("ReactorMat", (0.08, 0.42, 0.65, 1.0), 1.0))

bpy.ops.export_scene.gltf(filepath=out_path, export_format="GLB", export_yup=True)
"""

BLENDER_BETA_SCRIPT = r"""
import bpy, sys
out_path = sys.argv[-1]
bpy.ops.wm.read_factory_settings(use_empty=True)

def make_mat(name, col, emit=0.0):
    m = bpy.data.materials.new(name)
    m.use_nodes = True
    bsdf = m.node_tree.nodes["Principled BSDF"]
    bsdf.inputs["Base Color"].default_value = col
    if emit > 0.0:
        bsdf.inputs["Emission Color"].default_value = col
        bsdf.inputs["Emission Strength"].default_value = emit
    return m

console_mat = make_mat("ConsoleMat", (0.18, 0.22, 0.28, 1.0))
sw_mat = make_mat("SwitchMat", (0.96, 0.52, 0.08, 1.0), 0.7)
frame_mat = make_mat("FrameMat", (0.12, 0.16, 0.22, 1.0))
gate_mat = make_mat("GateMat", (0.72, 0.22, 0.18, 1.0), 0.4)

for label, x in (("A", -1.1), ("B", 1.1)):
    bpy.ops.mesh.primitive_cube_add(size=1.0, location=(x, 0.8, 0.45))
    con = bpy.context.active_object
    con.scale = (0.65, 0.55, 0.9)
    con.name = f"Console_{label}"
    con.data.materials.append(console_mat)

    bpy.ops.mesh.primitive_cylinder_add(radius=0.16, depth=0.16, location=(x, 0.8, 1.0))
    sw = bpy.context.active_object
    sw.name = f"Switch_{label}"
    sw.data.materials.append(sw_mat)

bpy.ops.mesh.primitive_cube_add(size=1.0, location=(0.0, 2.2, 2.6))
top = bpy.context.active_object
top.scale = (3.4, 0.45, 0.35)
top.name = "GateFrame"
top.data.materials.append(frame_mat)

for side, x in (("L", -1.55), ("R", 1.55)):
    bpy.ops.mesh.primitive_cube_add(size=1.0, location=(x, 2.2, 1.25))
    pil = bpy.context.active_object
    pil.scale = (0.35, 0.45, 2.5)
    pil.name = f"GatePillar_{side}"
    pil.data.materials.append(frame_mat)

bpy.ops.mesh.primitive_cube_add(size=1.0, location=(0.0, 2.2, 1.25))
gate = bpy.context.active_object
gate.scale = (2.75, 0.18, 2.4)
gate.name = "SlidingGate"
gate.data.materials.append(gate_mat)

bpy.ops.export_scene.gltf(filepath=out_path, export_format="GLB", export_yup=True)
"""

CARTRIDGES = [
    ("alpha", BLENDER_ALPHA_SCRIPT),
    ("beta", BLENDER_BETA_SCRIPT),
]


def run_checked(cmd: list[str], cwd: pathlib.Path | None = None) -> str:
    res = subprocess.run(cmd, cwd=cwd, capture_output=True, text=True)
    if res.returncode != 0:
        raise RuntimeError(
            f"command failed ({res.returncode}): {' '.join(cmd)}\nSTDOUT:\n{res.stdout}\nSTDERR:\n{res.stderr}"
        )
    return res.stdout


def build_all(out_cas: pathlib.Path, sc_verify: pathlib.Path) -> dict:
    for tool in ("blender", "godot"):
        if shutil.which(tool) is None:
            raise RuntimeError(f"missing required tool on PATH: {tool}")
    if not sc_verify.exists():
        raise RuntimeError(f"sc-verify binary not found: {sc_verify}")

    pack_script = ROOT / "scripts" / "pack_pck.gd"
    out_cas.mkdir(parents=True, exist_ok=True)
    results = {}

    with tempfile.TemporaryDirectory(prefix="sc-build-") as td:
        tmp = pathlib.Path(td)
        packer_proj = tmp / "packer_proj"
        packer_proj.mkdir()
        (packer_proj / "project.godot").write_text('config_version=5\n[application]\nconfig/name="sc_packer"\n', "utf-8")

        for name, blender_expr in CARTRIDGES:
            src_dir = ROOT / "examples" / "cartridges" / name
            meta_path = src_dir / "meta.json"
            meta = json.loads(meta_path.read_text("utf-8"))
            exp_id = meta["experienceId"]
            rel_id = meta["releaseId"]

            stage_dir = tmp / f"stage_{name}"
            pkg_dir = tmp / f"pkg_{name}"
            stage_dir.mkdir()
            pkg_dir.mkdir()

            glb_path = stage_dir / "stage.glb"
            run_checked(["blender", "--background", "--python-expr", blender_expr, "--", str(glb_path)])
            if not glb_path.exists() or glb_path.stat().st_size == 0:
                raise RuntimeError(f"Blender failed to export {glb_path}")

            shutil.copy2(src_dir / "cartridge.gd", stage_dir / "cartridge.gd")
            pck_path = pkg_dir / "cartridge.pck"
            prefix = f"res://cartridges/{exp_id}/{rel_id}"
            run_checked([
                "godot", "--headless", "--path", str(packer_proj),
                "--script", str(pack_script), "--",
                f"--src={stage_dir}", f"--prefix={prefix}", f"--out={pck_path}",
            ])
            if not pck_path.exists() or pck_path.stat().st_size == 0:
                raise RuntimeError(f"Godot failed to pack {pck_path}")

            pack_out = run_checked([
                str(sc_verify), "pack",
                "--dir", str(pkg_dir),
                "--meta", str(meta_path),
                "--out", str(out_cas),
            ])
            summary = json.loads(pack_out.strip())
            run_checked([
                str(sc_verify), "check",
                "--manifest", summary["manifestPath"],
                "--cas", str(out_cas),
            ])
            results[name] = {
                "experienceId": exp_id,
                "releaseId": rel_id,
                "manifestHash": summary["manifestHash"],
                "manifestPath": summary["manifestPath"],
                "totalBytes": summary["totalBytes"],
                "glbBytes": glb_path.stat().st_size,
                "pckBytes": pck_path.stat().st_size,
            }
    return results


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--out-cas", required=True, help="Output CAS directory")
    parser.add_argument("--sc-verify", default=str(ROOT / "bin" / "sc-verify"), help="Path to sc-verify binary")
    args = parser.parse_args()
    results = build_all(pathlib.Path(args.out_cas), pathlib.Path(args.sc_verify))
    print(json.dumps(results, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
