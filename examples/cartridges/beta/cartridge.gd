extends Node3D

const GLB_RES_PATH := "res://cartridges/exp_switch/rel_beta/stage.glb"

var _ctx: Dictionary = {}
var _room_api = null
var _active: bool = false
var _interaction_done: bool = false
var _completed: bool = false
var _elapsed: float = 0.0
var _console_node: Node3D = null

func on_stage(ctx: Dictionary) -> bool:
	_ctx = ctx
	if not FileAccess.file_exists(GLB_RES_PATH):
		push_error("[cartridge:beta] missing " + GLB_RES_PATH)
		return false
	var raw := FileAccess.get_file_as_bytes(GLB_RES_PATH)
	if raw.is_empty():
		push_error("[cartridge:beta] empty glb buffer")
		return false
	var gltf := GLTFDocument.new()
	var state := GLTFState.new()
	var err := gltf.append_from_buffer(raw, "", state)
	if err != OK:
		push_error("[cartridge:beta] GLTF parse failed: %d" % err)
		return false
	var scene := gltf.generate_scene(state)
	if scene == null:
		push_error("[cartridge:beta] GLTF generate_scene returned null")
		return false
	_console_node = scene
	add_child(scene)
	print("[cartridge:beta] staged glb children=%d bytes=%d" % [scene.get_child_count(), raw.size()])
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
		var cas_res: Dictionary = await _room_api.claim_entity("switch_a", 0)
		print("[cartridge:beta] claim switch_a -> %s" % JSON.stringify(cas_res))
		var kv_res: Dictionary = await _room_api.set_kv("door", "open")
		print("[cartridge:beta] set_kv door=open -> %s" % JSON.stringify(kv_res))
	_interaction_done = true

func on_tick(dt: float) -> void:
	if not _active or _completed:
		return
	_elapsed += dt
	if _console_node != null:
		_console_node.rotate_y(-dt * 0.5)
	if _interaction_done and _elapsed >= 0.8:
		_completed = true
		if _ctx.has("complete") and _ctx["complete"] is Callable:
			_ctx["complete"].call()

func on_stop() -> void:
	_active = false
	_room_api = null
