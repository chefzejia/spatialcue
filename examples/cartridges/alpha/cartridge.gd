extends Node3D

const GLB_RES_PATH := "res://cartridges/exp_beacon/rel_alpha/stage.glb"

var _ctx: Dictionary = {}
var _room_api = null
var _active: bool = false
var _interaction_done: bool = false
var _completed: bool = false
var _elapsed: float = 0.0
var _beacon_node: Node3D = null

func on_stage(ctx: Dictionary) -> bool:
	_ctx = ctx
	if not FileAccess.file_exists(GLB_RES_PATH):
		push_error("[cartridge:alpha] missing " + GLB_RES_PATH)
		return false
	var raw := FileAccess.get_file_as_bytes(GLB_RES_PATH)
	if raw.is_empty():
		push_error("[cartridge:alpha] empty glb buffer")
		return false
	var gltf := GLTFDocument.new()
	var state := GLTFState.new()
	var err := gltf.append_from_buffer(raw, "", state)
	if err != OK:
		push_error("[cartridge:alpha] GLTF parse failed: %d" % err)
		return false
	var scene := gltf.generate_scene(state)
	if scene == null:
		push_error("[cartridge:alpha] GLTF generate_scene returned null")
		return false
	_beacon_node = scene
	add_child(scene)
	print("[cartridge:alpha] staged glb children=%d bytes=%d" % [scene.get_child_count(), raw.size()])
	return true

func on_start(room_api) -> void:
	_room_api = room_api
	_active = true
	_interaction_done = false
	_completed = false
	_elapsed = 0.0
	_run_interaction()

func _run_interaction() -> void:
	if _room_api != null:
		var cas_res: Dictionary = await _room_api.claim_entity("beacon_core", 0)
		print("[cartridge:alpha] claim beacon_core -> %s" % JSON.stringify(cas_res))
		var kv_res: Dictionary = await _room_api.set_kv("score", "100")
		print("[cartridge:alpha] set_kv score=100 -> %s" % JSON.stringify(kv_res))
	_interaction_done = true

func on_tick(dt: float) -> void:
	if not _active or _completed:
		return
	_elapsed += dt
	if _beacon_node != null:
		_beacon_node.rotate_y(dt * 0.8)
	if _interaction_done and _elapsed >= 1.2:
		_completed = true
		if _ctx.has("complete") and _ctx["complete"] is Callable:
			_ctx["complete"].call()

func on_stop() -> void:
	_active = false
	_room_api = null
