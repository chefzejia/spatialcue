extends "res://scripts/cartridge_base.gd"

const GLB_RES_PATH := "res://cartridges/exp_beacon/rel_alpha/stage.glb"

var _cores: Array[Node3D] = []
var _lit: Array[bool] = [false, false, false]
var _base_y: Array[float] = [1.2, 1.2, 1.2]
var _active: bool = false
var _auto_play: bool = false
var _elapsed: float = 0.0
var _auto_step: int = 0
var _all_lit_timer: float = 0.0
var _completed: bool = false
var _seat_index: int = 0

func on_stage(p_ctx: Dictionary) -> bool:
	_auto_play = bool(p_ctx.get("autoPlay", false))
	_seat_index = int(p_ctx.get("seatIndex", 0))
	var scene := load_bundled_glb(GLB_RES_PATH)
	if scene == null:
		return false
	_cores.clear()
	for i in range(3):
		var core := scene.find_child("Core_%d" % i, true, false) as Node3D
		if core == null:
			push_error("[cartridge:alpha] missing Core_%d in GLB" % i)
			return false
		_cores.append(core)
		_base_y[i] = core.position.y
		set_mesh_emission(core, Color(0.25, 0.35, 0.45), 0.25)
		var prompt: String = ("[点击/F] 激活信标 %d" % (i + 1)) if is_zh() else ("[Click/F] Activate Beacon %d" % (i + 1))
		register_interactable(core, "beacon_%d" % i, prompt, Callable(self, "_activate_beacon").bind(i), 0.42)
	_sync_hud()
	print("[cartridge:alpha] staged glb children=%d cores=%d locale=%s" % [scene.get_child_count(), _cores.size(), str(p_ctx.get("locale", "en"))])
	return true

func on_start(_p_room_api) -> void:
	_active = true
	_elapsed = 0.0
	_auto_step = 0
	_all_lit_timer = 0.0
	_completed = false

func _activate_beacon(idx: int) -> void:
	if not _active or _completed or _lit[idx]:
		return
	if room_api != null:
		var key := "beacon_%d" % idx
		var cas_res: Dictionary = await room_api.claim_entity(key, 0)
		print("[cartridge:alpha] claim %s -> %s" % [key, JSON.stringify(cas_res)])
		if not bool(cas_res.get("ok", false)):
			return
		_lit[idx] = true
		set_mesh_emission(_cores[idx], Color(0.14, 0.85, 1.0), 3.0)
		_sync_hud()
		var kv_res: Dictionary = await room_api.set_kv(key, "lit")
		print("[cartridge:alpha] set_kv %s=lit -> %s" % [key, JSON.stringify(kv_res)])
		return
	_lit[idx] = true
	set_mesh_emission(_cores[idx], Color(0.14, 0.85, 1.0), 3.0)
	_sync_hud()

func on_room_snapshot(snap: Dictionary) -> void:
	var kv: Dictionary = snap.get("kv", {})
	for i in range(3):
		var key := "beacon_%d" % i
		if kv.has(key):
			var val := Marshalls.base64_to_utf8(str(kv[key].get("value", "")))
			if val == "lit" and not _lit[i]:
				_lit[i] = true
				set_mesh_emission(_cores[i], Color(0.14, 0.85, 1.0), 3.0)
	_sync_hud()

func _sync_hud() -> void:
	var count := 0
	for flag in _lit:
		if flag:
			count += 1
	if is_zh():
		hud_status = "信标：%d/3 — %s" % [count, "全部激活！" if count == 3 else "对准信标按 点击/F/空格 激活"]
	else:
		hud_status = "Beacons: %d/3 — %s" % [count, "ALL ACTIVATED!" if count == 3 else "Aim & press Click/F/Space"]

func on_tick(dt: float) -> void:
	if not _active or _completed:
		return
	_elapsed += dt
	for i in range(_cores.size()):
		if _lit[i]:
			_cores[i].rotate_y(dt * 1.8)
			_cores[i].position.y = _base_y[i] + 0.18 + sin(_elapsed * 3.0 + float(i)) * 0.06
		else:
			_cores[i].rotate_y(dt * 0.4)

	if _auto_play:
		if _seat_index == 0 and _auto_step < 2 and _elapsed >= 0.4 + float(_auto_step) * 0.35:
			trigger_interactable("beacon_%d" % _auto_step)
			_auto_step += 1
		elif _seat_index != 0 and _auto_step == 0 and _elapsed >= 0.6:
			trigger_interactable("beacon_2")
			_auto_step = 1
		elif _seat_index == 0 and _auto_step == 2 and _elapsed >= 1.5 and not _lit[2]:
			trigger_interactable("beacon_2")
			_auto_step = 3

	var all_lit := _lit[0] and _lit[1] and _lit[2]
	if all_lit:
		_all_lit_timer += dt
		if _all_lit_timer >= 0.5:
			_completed = true
			complete_session()

func on_stop() -> void:
	_active = false
