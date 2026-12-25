extends Node

const SNAPSHOT_INTERVAL_SEC := 0.25

@export var sandbox: Node3D
var active_instance: Node = null
var active_manifest_hash: String = ""
var _room_api = null
var _running: bool = false
var _started: bool = false
var _snap_accum: float = 0.0
var _snap_inflight: bool = false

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
	inst.set("ctx", ctx)
	sandbox.add_child(inst)
	if inst.has_method("on_stage"):
		var ok: bool = bool(inst.on_stage(ctx))
		if not ok:
			sandbox.remove_child(inst)
			inst.queue_free()
			return false
	active_instance = inst
	active_manifest_hash = manifest_hash
	print("[cartridge_runtime] staged %s (%s)" % [script_path, manifest_hash])
	return true

func start(room_api) -> void:
	_room_api = room_api
	_running = true
	_snap_accum = 0.0
	if not _started and active_instance != null:
		_started = true
		active_instance.set("room_api", room_api)
		if active_instance.has_method("on_start"):
			active_instance.on_start(room_api)

func pause() -> void:
	_running = false

func resume(room_api) -> void:
	_room_api = room_api
	_running = true
	if active_instance != null:
		active_instance.set("room_api", room_api)

func tick(dt: float) -> void:
	if _running and active_instance != null and active_instance.has_method("on_tick"):
		active_instance.on_tick(dt)
	if _running and _room_api != null and not _snap_inflight:
		_snap_accum += dt
		if _snap_accum >= SNAPSHOT_INTERVAL_SEC:
			_snap_accum = 0.0
			_poll_snapshot()

func _poll_snapshot() -> void:
	_snap_inflight = true
	var snap: Dictionary = await _room_api.get_snapshot()
	if _running and active_instance != null and not snap.is_empty() and active_instance.has_method("on_room_snapshot"):
		active_instance.on_room_snapshot(snap)
	_snap_inflight = false

func get_hud_status() -> String:
	if active_instance != null:
		return str(active_instance.get("hud_status"))
	return ""

func stop_and_clear() -> void:
	_running = false
	_started = false
	_room_api = null
	if active_instance != null and active_instance.has_method("on_stop"):
		active_instance.on_stop()
	if sandbox != null:
		for child in sandbox.get_children():
			sandbox.remove_child(child)
			child.queue_free()
	active_instance = null
	active_manifest_hash = ""
