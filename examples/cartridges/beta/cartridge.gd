extends "res://scripts/cartridge_base.gd"

const GLB_RES_PATH := "res://cartridges/exp_switch/rel_beta/stage.glb"

var _switch_nodes: Array[Node3D] = []
var _gate_node: Node3D = null
var _gate_base_y: float = 1.25
var _pressed: Array[bool] = [false, false]
var _door_open: bool = false
var _door_published: bool = false
var _active: bool = false
var _auto_play: bool = false
var _seat_index: int = 0
var _elapsed: float = 0.0
var _open_timer: float = 0.0
var _completed: bool = false
var _auto_done: bool = false

func on_stage(p_ctx: Dictionary) -> bool:
	_auto_play = bool(p_ctx.get("autoPlay", false))
	_seat_index = int(p_ctx.get("seatIndex", 0))
	var scene := load_bundled_glb(GLB_RES_PATH)
	if scene == null:
		return false
	_switch_nodes.clear()
	for i in range(2):
		var label := "A" if i == 0 else "B"
		var sw := scene.find_child("Switch_" + label, true, false) as Node3D
		if sw == null:
			push_error("[cartridge:beta] missing Switch_%s in GLB" % label)
			return false
		_switch_nodes.append(sw)
		set_mesh_emission(sw, Color(0.96, 0.52, 0.08), 0.7)
		var prompt: String = ("[点击/F] 按下开关 %s" % label) if is_zh() else ("[Click/F] Press Switch " + label)
		register_interactable(sw, "switch_" + label.to_lower(), prompt, Callable(self, "_press_switch").bind(i), 0.42)
	_gate_node = scene.find_child("SlidingGate", true, false) as Node3D
	if _gate_node != null:
		_gate_base_y = _gate_node.position.y
	_sync_hud()
	print("[cartridge:beta] staged glb children=%d switches=%d locale=%s" % [scene.get_child_count(), _switch_nodes.size(), str(p_ctx.get("locale", "en"))])
	return true

func on_start(_p_room_api) -> void:
	_active = true
	_elapsed = 0.0
	_open_timer = 0.0
	_completed = false
	_auto_done = false

func _press_switch(idx: int) -> void:
	if not _active or _completed or _pressed[idx]:
		return
	if room_api != null:
		var key := "switch_a" if idx == 0 else "switch_b"
		var cas_res: Dictionary = await room_api.claim_entity(key, 0)
		print("[cartridge:beta] claim %s -> %s" % [key, JSON.stringify(cas_res)])
		if not bool(cas_res.get("ok", false)):
			return
		_pressed[idx] = true
		set_mesh_emission(_switch_nodes[idx], Color(0.18, 0.90, 0.45), 2.5)
		_sync_hud()
		var kv_res: Dictionary = await room_api.set_kv(key, "on")
		print("[cartridge:beta] set_kv %s=on -> %s" % [key, JSON.stringify(kv_res)])
		if _pressed[0] and _pressed[1] and not _door_published:
			_publish_door_open()
		return
	_pressed[idx] = true
	set_mesh_emission(_switch_nodes[idx], Color(0.18, 0.90, 0.45), 2.5)
	_sync_hud()
	if _pressed[0] and _pressed[1] and not _door_published:
		_publish_door_open()

func _publish_door_open() -> void:
	_door_published = true
	_door_open = true
	if _gate_node != null:
		set_mesh_emission(_gate_node, Color(0.18, 0.90, 0.45), 1.4)
	_sync_hud()
	if room_api != null:
		var kv_res: Dictionary = await room_api.set_kv("door", "open")
		print("[cartridge:beta] set_kv door=open -> %s" % JSON.stringify(kv_res))

func on_room_snapshot(snap: Dictionary) -> void:
	var kv: Dictionary = snap.get("kv", {})
	for i in range(2):
		var key := "switch_a" if i == 0 else "switch_b"
		if kv.has(key):
			var val := Marshalls.base64_to_utf8(str(kv[key].get("value", "")))
			if val == "on" and not _pressed[i]:
				_pressed[i] = true
				set_mesh_emission(_switch_nodes[i], Color(0.18, 0.90, 0.45), 2.5)
	if kv.has("door"):
		var dval := Marshalls.base64_to_utf8(str(kv["door"].get("value", "")))
		if dval == "open" and not _door_open:
			_door_open = true
			if _gate_node != null:
				set_mesh_emission(_gate_node, Color(0.18, 0.90, 0.45), 1.4)
	if _pressed[0] and _pressed[1] and not _door_published:
		_publish_door_open()
	_sync_hud()

func _sync_hud() -> void:
	var count := (1 if _pressed[0] else 0) + (1 if _pressed[1] else 0)
	if is_zh():
		hud_status = "开关：%d/2 — %s" % [count, "闸门正在开启！" if _door_open else "请按下两个开关"]
	else:
		hud_status = "Switches: %d/2 — %s" % [count, "GATE OPENING!" if _door_open else "Press both switches"]

func on_tick(dt: float) -> void:
	if not _active or _completed:
		return
	_elapsed += dt
	if _auto_play and not _auto_done:
		if _seat_index == 0 and _elapsed >= 0.4:
			trigger_interactable("switch_a")
			_auto_done = true
		elif _seat_index != 0 and _elapsed >= 0.55:
			trigger_interactable("switch_b")
			_auto_done = true
	if _auto_play and _seat_index == 0 and _elapsed >= 1.2 and not _pressed[1]:
		trigger_interactable("switch_b")

	if _door_open:
		if _gate_node != null:
			_gate_node.position.y = lerpf(_gate_node.position.y, _gate_base_y + 2.2, minf(1.0, dt * 3.5))
		_open_timer += dt
		if _open_timer >= 0.8:
			_completed = true
			complete_session()

func on_stop() -> void:
	_active = false
