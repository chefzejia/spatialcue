extends Node3D

const I18nScript := preload("res://scripts/i18n.gd")

# Standard base class inherited by interactive SpatialCue cartridges.
var ctx: Dictionary = {}
var room_api = null
var hud_status: String = ""
var _interactables: Dictionary = {}

func is_zh() -> bool:
	return str(ctx.get("locale", "en")).to_lower().begins_with("zh")

func load_bundled_glb(res_path: String) -> Node3D:
	if not FileAccess.file_exists(res_path):
		push_error("[cartridge_base] missing glb: " + res_path)
		return null
	var raw := FileAccess.get_file_as_bytes(res_path)
	if raw.is_empty():
		push_error("[cartridge_base] empty glb buffer: " + res_path)
		return null
	var gltf := GLTFDocument.new()
	var state := GLTFState.new()
	var err := gltf.append_from_buffer(raw, "", state)
	if err != OK:
		push_error("[cartridge_base] GLTF parse failed: %d" % err)
		return null
	var scene := gltf.generate_scene(state)
	if scene != null:
		add_child(scene)
	return scene

func register_interactable(target: Node3D, interact_id: String, prompt: String, callback: Callable, radius: float = 0.45) -> StaticBody3D:
	var body := StaticBody3D.new()
	body.name = "Interact_" + interact_id
	body.add_to_group("sc_interactable")
	body.set_meta("sc_interact_id", interact_id)
	body.set_meta("sc_prompt", prompt)
	body.set_meta("sc_callback", callback)

	var col := CollisionShape3D.new()
	var sph := SphereShape3D.new()
	sph.radius = radius
	col.shape = sph
	body.add_child(col)

	var lbl := Label3D.new()
	lbl.font = I18nScript.get_cjk_font()
	lbl.text = prompt
	lbl.billboard = BaseMaterial3D.BILLBOARD_ENABLED
	lbl.font_size = 28
	lbl.position = Vector3(0.0, radius + 0.25, 0.0)
	lbl.modulate = Color(0.95, 0.98, 1.0, 0.92)
	body.add_child(lbl)

	target.add_child(body)
	_interactables[interact_id] = callback
	return body

func trigger_interactable(interact_id: String) -> bool:
	if _interactables.has(interact_id):
		var cb = _interactables[interact_id]
		if cb is Callable:
			cb.call()
			return true
	return false

func set_mesh_emission(node: Node3D, color: Color, strength: float) -> void:
	if node == null:
		return
	var targets: Array = []
	if node is MeshInstance3D:
		targets.append(node)
	for child in node.find_children("*", "MeshInstance3D", true, false):
		targets.append(child)
	for m in targets:
		var mat := StandardMaterial3D.new()
		mat.albedo_color = color
		mat.emission_enabled = true
		mat.emission = color
		mat.emission_energy_multiplier = strength
		m.material_override = mat

func complete_session() -> void:
	if ctx.has("complete") and ctx["complete"] is Callable:
		ctx["complete"].call()

# Virtual lifecycle hooks for cartridge implementations:
func on_stage(_p_ctx: Dictionary) -> bool:
	return true

func on_start(_p_room_api) -> void:
	pass

func on_tick(_dt: float) -> void:
	pass

func on_room_snapshot(_snap: Dictionary) -> void:
	pass

func on_stop() -> void:
	pass
