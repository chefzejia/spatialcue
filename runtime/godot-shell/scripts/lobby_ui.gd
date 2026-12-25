extends Node3D

const I18nScript := preload("res://scripts/i18n.gd")

var _locale: String = "en"
var _pedestal_root: Node3D
var _status_label3d: Label3D
var _hud_layer: CanvasLayer
var _hud_label: Label
var _prompt_label: Label
var _crosshair: ColorRect

func _ready() -> void:
	_build_environment()
	_build_floor(8.0, 8.0)
	_build_pedestal()
	_build_hud()

func configure_zone(width_m: float, depth_m: float) -> void:
	var old_floor := get_node_or_null("Floor")
	if old_floor != null:
		old_floor.queue_free()
	_build_floor(maxf(2.0, width_m), maxf(2.0, depth_m))

func _build_environment() -> void:
	var env := Environment.new()
	env.background_mode = Environment.BG_COLOR
	env.background_color = Color(0.05, 0.07, 0.11, 1.0)
	env.ambient_light_source = Environment.AMBIENT_SOURCE_COLOR
	env.ambient_light_color = Color(0.35, 0.45, 0.60, 1.0)
	env.ambient_light_energy = 0.65

	var world_env := WorldEnvironment.new()
	world_env.name = "WorldEnvironment"
	world_env.environment = env
	add_child(world_env)

	var sun := DirectionalLight3D.new()
	sun.name = "KeyLight"
	sun.rotation_degrees = Vector3(-48.0, 32.0, 0.0)
	sun.light_energy = 1.4
	add_child(sun)

func _build_floor(w: float, d: float) -> void:
	var root := Node3D.new()
	root.name = "Floor"
	add_child(root)

	var mat := StandardMaterial3D.new()
	mat.albedo_color = Color(0.09, 0.12, 0.17, 1.0)
	mat.roughness = 0.85

	var floor_mesh := MeshInstance3D.new()
	var pm := PlaneMesh.new()
	pm.size = Vector2(w, d)
	floor_mesh.mesh = pm
	floor_mesh.material_override = mat
	root.add_child(floor_mesh)

	var line_mat := StandardMaterial3D.new()
	line_mat.shading_mode = BaseMaterial3D.SHADING_MODE_UNSHADED
	line_mat.albedo_color = Color(0.20, 0.35, 0.50, 1.0)

	var im := ImmediateMesh.new()
	var hw := w * 0.5
	var hd := d * 0.5
	im.surface_begin(Mesh.PRIMITIVE_LINES, line_mat)
	for gx in range(int(ceil(-hw)), int(floor(hw)) + 1):
		im.surface_add_vertex(Vector3(gx, 0.005, -hd))
		im.surface_add_vertex(Vector3(gx, 0.005, hd))
	for gz in range(int(ceil(-hd)), int(floor(hd)) + 1):
		im.surface_add_vertex(Vector3(-hw, 0.005, gz))
		im.surface_add_vertex(Vector3(hw, 0.005, gz))
	im.surface_end()

	var grid := MeshInstance3D.new()
	grid.mesh = im
	root.add_child(grid)

func _build_pedestal() -> void:
	_pedestal_root = Node3D.new()
	_pedestal_root.name = "LobbyPedestal"
	add_child(_pedestal_root)

	var ped := MeshInstance3D.new()
	var cyl := CylinderMesh.new()
	cyl.top_radius = 0.45
	cyl.bottom_radius = 0.52
	cyl.height = 0.85
	ped.mesh = cyl
	ped.position = Vector3(0.0, 0.425, 0.0)
	var mat := StandardMaterial3D.new()
	mat.albedo_color = Color(0.14, 0.22, 0.34, 1.0)
	mat.emission_enabled = true
	mat.emission = Color(0.10, 0.42, 0.65, 1.0)
	mat.emission_energy_multiplier = 0.4
	ped.material_override = mat
	_pedestal_root.add_child(ped)

	_status_label3d = Label3D.new()
	_status_label3d.font = I18nScript.get_cjk_font()
	_status_label3d.text = "SpatialCue"
	_status_label3d.billboard = BaseMaterial3D.BILLBOARD_ENABLED
	_status_label3d.font_size = 44
	_status_label3d.position = Vector3(0.0, 1.6, 0.0)
	_pedestal_root.add_child(_status_label3d)

func _build_hud() -> void:
	_hud_layer = CanvasLayer.new()
	_hud_layer.layer = 10
	add_child(_hud_layer)

	_hud_label = Label.new()
	_hud_label.position = Vector2(14, 52)
	_hud_label.add_theme_font_override("font", I18nScript.get_cjk_font())
	_hud_label.add_theme_font_size_override("font_size", 14)
	_hud_label.add_theme_color_override("font_color", Color(0.88, 0.94, 1.0, 0.95))
	_hud_layer.add_child(_hud_label)

	_crosshair = ColorRect.new()
	_crosshair.anchor_left = 0.5
	_crosshair.anchor_top = 0.5
	_crosshair.anchor_right = 0.5
	_crosshair.anchor_bottom = 0.5
	_crosshair.offset_left = -3
	_crosshair.offset_top = -3
	_crosshair.offset_right = 3
	_crosshair.offset_bottom = 3
	_crosshair.color = Color(0.22, 0.74, 0.97, 0.85)
	_hud_layer.add_child(_crosshair)

	_prompt_label = Label.new()
	_prompt_label.anchor_left = 0.5
	_prompt_label.anchor_top = 0.5
	_prompt_label.anchor_right = 0.5
	_prompt_label.anchor_bottom = 0.5
	_prompt_label.offset_left = -220
	_prompt_label.offset_top = 18
	_prompt_label.offset_right = 220
	_prompt_label.offset_bottom = 52
	_prompt_label.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	_prompt_label.add_theme_font_override("font", I18nScript.get_cjk_font())
	_prompt_label.add_theme_font_size_override("font_size", 16)
	_prompt_label.add_theme_color_override("font_color", Color(0.98, 0.86, 0.35, 1.0))
	_hud_layer.add_child(_prompt_label)

func set_locale(loc: String) -> void:
	_locale = I18nScript.normalize_locale(loc)

func set_lobby_visible(show_lobby: bool) -> void:
	if _pedestal_root != null:
		_pedestal_root.visible = show_lobby

func update_status(device_id: String, mode: String, risk: String, session_id: String, prompt: String, extra_hud: String = "") -> void:
	var mode_label: String = I18nScript.label_enum(_locale, mode)
	var risk_label: String = I18nScript.label_enum(_locale, risk)
	if _status_label3d != null:
		_status_label3d.text = I18nScript.t(_locale, "lobby_pedestal", [device_id, mode_label, risk_label])
	if _hud_label != null:
		var lines: PackedStringArray = PackedStringArray([
			I18nScript.t(_locale, "lobby_hud", [device_id, mode_label, session_id if session_id != "" else "-", risk_label]),
			I18nScript.t(_locale, "lobby_controls"),
		])
		if extra_hud != "":
			lines.append(extra_hud)
		_hud_label.text = "\n".join(lines)
	if _prompt_label != null:
		_prompt_label.text = prompt
