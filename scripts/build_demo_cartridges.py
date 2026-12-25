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

BLENDER_ALPHA_SCRIPT = r"""
import bpy, sys
out_path = sys.argv[-1]
bpy.ops.wm.read_factory_settings(use_empty=True)
bpy.ops.mesh.primitive_cylinder_add(radius=0.45, depth=0.9, location=(0, 0, 0.45))
ped = bpy.context.active_object
ped.name = "Pedestal"
mat_ped = bpy.data.materials.new("PedestalMat")
mat_ped.use_nodes = True
mat_ped.node_tree.nodes["Principled BSDF"].inputs["Base Color"].default_value = (0.16, 0.22, 0.30, 1.0)
ped.data.materials.append(mat_ped)

bpy.ops.mesh.primitive_ico_sphere_add(subdivisions=2, radius=0.22, location=(0, 0, 1.2))
beacon = bpy.context.active_object
beacon.name = "BeaconCore"
mat_b = bpy.data.materials.new("BeaconMat")
mat_b.use_nodes = True
bsdf = mat_b.node_tree.nodes["Principled BSDF"]
bsdf.inputs["Base Color"].default_value = (0.18, 0.78, 0.96, 1.0)
bsdf.inputs["Emission Color"].default_value = (0.18, 0.78, 0.96, 1.0)
bsdf.inputs["Emission Strength"].default_value = 3.0
beacon.data.materials.append(mat_b)

bpy.ops.export_scene.gltf(filepath=out_path, export_format="GLB", export_yup=True)
"""

BLENDER_BETA_SCRIPT = r"""
import bpy, sys
out_path = sys.argv[-1]
bpy.ops.wm.read_factory_settings(use_empty=True)
bpy.ops.mesh.primitive_cube_add(size=1.0, location=(0, 0, 0.45))
desk = bpy.context.active_object
desk.scale = (1.2, 0.55, 0.9)
desk.name = "SwitchConsole"
mat_d = bpy.data.materials.new("ConsoleMat")
mat_d.use_nodes = True
mat_d.node_tree.nodes["Principled BSDF"].inputs["Base Color"].default_value = (0.20, 0.24, 0.28, 1.0)
desk.data.materials.append(mat_d)

for idx, x in enumerate((-0.28, 0.28)):
    bpy.ops.mesh.primitive_cylinder_add(radius=0.1, depth=0.12, location=(x, 0, 0.96))
    btn = bpy.context.active_object
    btn.name = f"Switch_{idx}"
    mat = bpy.data.materials.new(f"SwitchMat_{idx}")
    mat.use_nodes = True
    bsdf = mat.node_tree.nodes["Principled BSDF"]
    col = (0.96, 0.62, 0.08, 1.0) if idx == 0 else (0.18, 0.85, 0.45, 1.0)
    bsdf.inputs["Base Color"].default_value = col
    bsdf.inputs["Emission Color"].default_value = col
    bsdf.inputs["Emission Strength"].default_value = 2.0
    btn.data.materials.append(mat)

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
        # Minimal Godot project directory solely for invoking pack_pck.gd headlessly.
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
