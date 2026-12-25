extends Node3D

const I18nScript := preload("res://scripts/i18n.gd")

var _boundary_mesh: MeshInstance3D
var _boundary_mat: StandardMaterial3D
var _peers_root: Node3D
var _canvas: CanvasLayer
var _banner: ColorRect
var _banner_label: Label
var _estop_overlay: ColorRect
var _estop_label: Label

var _locale: String = "en"
var _estop_active: bool = false
var _estop_reason: String = ""
var _proximity_risk: String = "none"
var _boundary_status: String = "ok"

func _ready() -> void:
	_build_boundary_cage(8.0, 8.0)
	_peers_root = Node3D.new()
	_peers_root.name = "PeerGhosts"
	add_child(_peers_root)
	_build_canvas_overlay()

func configure_zone(width_m: float, depth_m: float) -> void:
	if _boundary_mesh != null:
		_boundary_mesh.queue_free()
	_build_boundary_cage(maxf(2.0, width_m), maxf(2.0, depth_m))

func _build_boundary_cage(w: float, d: float) -> void:
	_boundary_mat = StandardMaterial3D.new()
	_boundary_mat.shading_mode = BaseMaterial3D.SHADING_MODE_UNSHADED
	_boundary_mat.transparency = BaseMaterial3D.TRANSPARENCY_ALPHA
	_boundary_mat.cull_mode = BaseMaterial3D.CULL_DISABLED
	_boundary_mat.albedo_color = Color(0.96, 0.62, 0.08, 0.22)

	var im := ImmediateMesh.new()
	var hw := w * 0.5
	var hd := d * 0.5
	var h := 2.4
	im.surface_begin(Mesh.PRIMITIVE_TRIANGLES, _boundary_mat)
	_add_wall(im, Vector3(-hw, 0, -hd), Vector3(hw, 0, -hd), h)
	_add_wall(im, Vector3(hw, 0, -hd), Vector3(hw, 0, hd), h)
	_add_wall(im, Vector3(hw, 0, hd), Vector3(-hw, 0, hd), h)
	_add_wall(im, Vector3(-hw, 0, hd), Vector3(-hw, 0, -hd), h)
	im.surface_end()

	_boundary_mesh = MeshInstance3D.new()
	_boundary_mesh.mesh = im
	_boundary_mesh.visible = false
	add_child(_boundary_mesh)

func _add_wall(im: ImmediateMesh, a: Vector3, b: Vector3, h: float) -> void:
	var a2 := a + Vector3(0, h, 0)
	var b2 := b + Vector3(0, h, 0)
	im.surface_add_vertex(a)
	im.surface_add_vertex(b)
	im.surface_add_vertex(b2)
	im.surface_add_vertex(a)
	im.surface_add_vertex(b2)
	im.surface_add_vertex(a2)

func _build_canvas_overlay() -> void:
	_canvas = CanvasLayer.new()
	_canvas.layer = 100
	add_child(_canvas)

	_banner = ColorRect.new()
	_banner.anchor_left = 0.0
	_banner.anchor_right = 1.0
	_banner.anchor_top = 0.0
	_banner.offset_bottom = 44.0
	_banner.visible = false
	_canvas.add_child(_banner)

	_banner_label = Label.new()
	_banner_label.anchor_right = 1.0
	_banner_label.anchor_bottom = 1.0
	_banner_label.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	_banner_label.vertical_alignment = VERTICAL_ALIGNMENT_CENTER
	_banner_label.add_theme_font_override("font", I18nScript.get_cjk_font())
	_banner_label.add_theme_font_size_override("font_size", 18)
	_banner.add_child(_banner_label)

	_estop_overlay = ColorRect.new()
	_estop_overlay.anchor_right = 1.0
	_estop_overlay.anchor_bottom = 1.0
	_estop_overlay.color = Color(0.55, 0.04, 0.04, 0.88)
	_estop_overlay.visible = false
	_canvas.add_child(_estop_overlay)

	_estop_label = Label.new()
	_estop_label.anchor_right = 1.0
	_estop_label.anchor_bottom = 1.0
	_estop_label.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	_estop_label.vertical_alignment = VERTICAL_ALIGNMENT_CENTER
	_estop_label.add_theme_font_override("font", I18nScript.get_cjk_font())
	_estop_label.add_theme_font_size_override("font_size", 32)
	_estop_label.text = I18nScript.t(_locale, "estop_banner")
	_estop_overlay.add_child(_estop_label)

func set_locale(loc: String) -> void:
	_locale = I18nScript.normalize_locale(loc)
	if _estop_label != null and _estop_active:
		_refresh_estop_text()
	_refresh_banner()
	print("[safety_hud] locale=%s" % _locale)

func _refresh_estop_text() -> void:
	if _estop_reason != "":
		_estop_label.text = I18nScript.t(_locale, "estop_banner_reason", [_estop_reason])
	else:
		_estop_label.text = I18nScript.t(_locale, "estop_banner")

func set_emergency_stop(active: bool, reason: String = "") -> void:
	if _estop_active == active and _estop_reason == reason:
		return
	_estop_active = active
	_estop_reason = reason if active else ""
	_estop_overlay.visible = active
	if active:
		_refresh_estop_text()
	print("[safety_hud] safety_overlay=%s reason=%s" % [str(active), reason])
	_refresh_banner()

func update_boundary(status: String) -> void:
	_boundary_status = status
	if _boundary_mesh == null:
		return
	if status == "out_of_bounds":
		_boundary_mesh.visible = true
		_boundary_mat.albedo_color = Color(0.94, 0.27, 0.27, 0.34)
	elif status == "near_wall":
		_boundary_mesh.visible = true
		_boundary_mat.albedo_color = Color(0.96, 0.62, 0.08, 0.20)
	else:
		_boundary_mesh.visible = false
	_refresh_banner()

func update_proximity(risk: String, peers: Array) -> void:
	_proximity_risk = risk
	if _peers_root != null:
		for c in _peers_root.get_children():
			c.queue_free()
		for p in peers:
			var pos: Vector3 = p["positionM"]
			var pid: String = str(p["peerDeviceId"])
			var st: String = str(p["peerTrackingState"])
			_peers_root.add_child(_make_ghost_avatar(pid, st, pos))
	_refresh_banner()

func _make_ghost_avatar(pid: String, st: String, head_pos: Vector3) -> Node3D:
	var root := Node3D.new()
	root.position = Vector3(head_pos.x, 0.0, head_pos.z)

	var col := Color(0.22, 0.74, 0.97, 0.45)
	if _proximity_risk == "critical":
		col = Color(0.94, 0.27, 0.27, 0.58)
	elif _proximity_risk == "warning" or st == "lost" or st == "stale":
		col = Color(0.96, 0.62, 0.08, 0.52)

	var mat := StandardMaterial3D.new()
	mat.shading_mode = BaseMaterial3D.SHADING_MODE_UNSHADED
	mat.transparency = BaseMaterial3D.TRANSPARENCY_ALPHA
	mat.albedo_color = col

	var head := MeshInstance3D.new()
	var sph := SphereMesh.new()
	sph.radius = 0.16
	sph.height = 0.32
	head.mesh = sph
	head.material_override = mat
	head.position = Vector3(0.0, maxf(1.2, head_pos.y), 0.0)
	root.add_child(head)

	var body := MeshInstance3D.new()
	var cap := CapsuleMesh.new()
	cap.radius = 0.22
	cap.height = 1.15
	body.mesh = cap
	body.material_override = mat
	body.position = Vector3(0.0, 0.78, 0.0)
	root.add_child(body)

	var lbl := Label3D.new()
	lbl.font = I18nScript.get_cjk_font()
	lbl.text = "%s (%s)" % [pid, I18nScript.label_enum(_locale, st)]
	lbl.billboard = BaseMaterial3D.BILLBOARD_ENABLED
	lbl.font_size = 32
	lbl.modulate = Color(1, 1, 1, 0.95)
	lbl.position = Vector3(0.0, maxf(1.65, head_pos.y + 0.35), 0.0)
	root.add_child(lbl)
	return root

func _refresh_banner() -> void:
	if _banner == null or _banner_label == null:
		return
	if _estop_active:
		_banner.visible = false
		return
	if _proximity_risk == "critical":
		_banner.visible = true
		_banner.color = Color(0.75, 0.12, 0.12, 0.90)
		_banner_label.text = I18nScript.t(_locale, "banner_critical")
	elif _boundary_status == "out_of_bounds":
		_banner.visible = true
		_banner.color = Color(0.75, 0.12, 0.12, 0.90)
		_banner_label.text = I18nScript.t(_locale, "banner_oob")
	elif _proximity_risk == "warning":
		_banner.visible = true
		_banner.color = Color(0.78, 0.45, 0.05, 0.88)
		_banner_label.text = I18nScript.t(_locale, "banner_warning")
	elif _boundary_status == "near_wall":
		_banner.visible = true
		_banner.color = Color(0.78, 0.45, 0.05, 0.88)
		_banner_label.text = I18nScript.t(_locale, "banner_near_wall")
	else:
		_banner.visible = false
