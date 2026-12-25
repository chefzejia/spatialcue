extends Node

@export var sandbox: Node3D
var active_instance: Node = null
var active_manifest_hash: String = ""

func load_and_stage(local_pck_path: String, namespace_prefix: String, manifest_hash: String, ctx: Dictionary) -> bool:
	if sandbox == null:
		push_error("[cartridge_runtime] sandbox node missing")
		return false
	if not FileAccess.file_exists(local_pck_path):
		push_error("[cartridge_runtime] missing local pck: " + local_pck_path)
		return false
	var mounted := ProjectSettings.load_resource_pack(local_pck_path, false)
	if not mounted:
		push_error("[cartridge_runtime] load_resource_pack failed: " + local_pck_path)
		return false
	var script_path := namespace_prefix.trim_suffix("/") + "/cartridge.gd"
	if not ResourceLoader.exists(script_path):
		push_error("[cartridge_runtime] missing cartridge script: " + script_path)
		return false
	var res := load(script_path)
	if res == null or not (res is Script):
		push_error("[cartridge_runtime] failed to load cartridge script: " + script_path)
		return false
	var inst = res.new()
	if inst == null or not (inst is Node):
		push_error("[cartridge_runtime] cartridge script must extend Node")
		return false
	sandbox.add_child(inst)
	if inst.has_method("on_stage"):
		var ok: bool = bool(inst.on_stage(ctx))
		if not ok:
			inst.queue_free()
			return false
	active_instance = inst
	active_manifest_hash = manifest_hash
	print("[cartridge_runtime] staged %s (%s)" % [script_path, manifest_hash])
	return true

func start(room_api) -> void:
	if active_instance != null and active_instance.has_method("on_start"):
		active_instance.on_start(room_api)

func tick(dt: float) -> void:
	if active_instance != null and active_instance.has_method("on_tick"):
		active_instance.on_tick(dt)

func stop_and_clear() -> void:
	if active_instance != null and active_instance.has_method("on_stop"):
		active_instance.on_stop()
	if sandbox != null:
		for child in sandbox.get_children():
			sandbox.remove_child(child)
			child.queue_free()
	active_instance = null
	active_manifest_hash = ""
