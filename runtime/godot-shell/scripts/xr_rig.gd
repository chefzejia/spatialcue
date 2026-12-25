extends XROrigin3D

signal interact_triggered(interact_id: String)

const MOVE_SPEED := 2.4
const TURN_SPEED_DEG := 90.0
const MOUSE_SENS := 0.16
const WALL_WARN_MARGIN := 0.45

var xr_active: bool = false
var is_headless: bool = false
var zone_width_m: float = 8.0
var zone_depth_m: float = 8.0
var current_prompt: String = ""
var _pitch_deg: float = -4.0
var _mouse_captured: bool = false

var _cam: XRCamera3D
var _aim_ray: RayCast3D
var _left_ctrl: XRController3D
var _right_ctrl: XRController3D
var _left_ray: RayCast3D
var _right_ray: RayCast3D
var _hovered_body: StaticBody3D = null

func _ready() -> void:
	is_headless = (DisplayServer.get_name() == "headless")
	_build_nodes()
	_init_xr()

func _build_nodes() -> void:
	_cam = XRCamera3D.new()
	_cam.name = "XRCamera3D"
	_cam.position = Vector3(0.0, 1.6, 0.0)
	_cam.current = true
	add_child(_cam)

	_aim_ray = RayCast3D.new()
	_aim_ray.name = "DesktopAimRay"
	_aim_ray.target_position = Vector3(0.0, 0.0, -6.0)
	_aim_ray.collide_with_areas = false
	_aim_ray.collide_with_bodies = true
	_cam.add_child(_aim_ray)

	_left_ctrl = XRController3D.new()
	_left_ctrl.name = "LeftController"
	_left_ctrl.tracker = &"left_hand"
	add_child(_left_ctrl)
	_left_ray = _add_controller_ray(_left_ctrl)

	_right_ctrl = XRController3D.new()
	_right_ctrl.name = "RightController"
	_right_ctrl.tracker = &"right_hand"
	add_child(_right_ctrl)
	_right_ray = _add_controller_ray(_right_ctrl)
	_right_ctrl.button_pressed.connect(_on_xr_button_pressed)
	_left_ctrl.button_pressed.connect(_on_xr_button_pressed)

func _add_controller_ray(ctrl: XRController3D) -> RayCast3D:
	var ray := RayCast3D.new()
	ray.target_position = Vector3(0.0, 0.0, -6.0)
	ctrl.add_child(ray)
	return ray

func _init_xr() -> void:
	var iface := XRServer.find_interface("OpenXR")
	if iface == null:
		print("[xr_rig] OpenXR unavailable; desktop simulation controls active (WASD/Arrows + Q/E or click-look + Click/F/Space)")
		return
	if iface.is_initialized() or iface.initialize():
		xr_active = true
		get_viewport().use_xr = true
		print("[xr_rig] OpenXR initialized")
	else:
		print("[xr_rig] OpenXR init skipped (no HMD attached); desktop simulation controls active")

func configure(start_pos: Vector2, p_zone_w: float, p_zone_d: float) -> void:
	zone_width_m = maxf(2.0, p_zone_w)
	zone_depth_m = maxf(2.0, p_zone_d)
	position = Vector3(start_pos.x, 0.0, start_pos.y)
	rotation_degrees = Vector3.ZERO
	if _cam != null:
		_cam.rotation_degrees = Vector3(_pitch_deg, 0.0, 0.0)

func _unhandled_input(event: InputEvent) -> void:
	if is_headless or xr_active:
		return
	if event is InputEventMouseButton and event.pressed:
		if event.button_index == MOUSE_BUTTON_LEFT:
			if not _mouse_captured:
				Input.set_mouse_mode(Input.MOUSE_MODE_CAPTURED)
				_mouse_captured = true
			trigger_primary_interact()
	elif event is InputEventMouseMotion and _mouse_captured:
		rotate_y(deg_to_rad(-event.relative.x * MOUSE_SENS))
		_pitch_deg = clampf(_pitch_deg - event.relative.y * MOUSE_SENS, -75.0, 75.0)
		_cam.rotation_degrees.x = _pitch_deg
	elif event is InputEventKey and event.pressed and not event.echo:
		if event.keycode == KEY_ESCAPE and _mouse_captured:
			Input.set_mouse_mode(Input.MOUSE_MODE_VISIBLE)
			_mouse_captured = false
		elif event.keycode == KEY_F or event.keycode == KEY_SPACE:
			trigger_primary_interact()

func _on_xr_button_pressed(btn_name: String) -> void:
	if btn_name == "trigger_click" or btn_name == "ax_button" or btn_name == "by_button":
		trigger_primary_interact()

func _process(delta: float) -> void:
	if not xr_active and not is_headless:
		var move := Vector2.ZERO
		if Input.is_key_pressed(KEY_W) or Input.is_key_pressed(KEY_UP):
			move.y -= 1.0
		if Input.is_key_pressed(KEY_S) or Input.is_key_pressed(KEY_DOWN):
			move.y += 1.0
		if Input.is_key_pressed(KEY_A) or Input.is_key_pressed(KEY_LEFT):
			move.x -= 1.0
		if Input.is_key_pressed(KEY_D) or Input.is_key_pressed(KEY_RIGHT):
			move.x += 1.0
		if move.length() > 0.0:
			move = move.normalized()
			var local_dir := Vector3(move.x, 0.0, move.y)
			var world_dir := (global_basis * local_dir).normalized()
			position.x += world_dir.x * MOVE_SPEED * delta
			position.z += world_dir.z * MOVE_SPEED * delta
			var bound_x := zone_width_m * 0.5 + 1.0
			var bound_z := zone_depth_m * 0.5 + 1.0
			position.x = clampf(position.x, -bound_x, bound_x)
			position.z = clampf(position.z, -bound_z, bound_z)
		if Input.is_key_pressed(KEY_Q):
			rotate_y(deg_to_rad(TURN_SPEED_DEG * delta))
		if Input.is_key_pressed(KEY_E):
			rotate_y(deg_to_rad(-TURN_SPEED_DEG * delta))
	_update_hover()

func _active_ray_hit() -> StaticBody3D:
	var rays := [_right_ray, _left_ray, _aim_ray] if xr_active else [_aim_ray]
	for ray in rays:
		if ray != null and ray.is_colliding():
			var col = ray.get_collider()
			if col is StaticBody3D and col.has_meta("sc_callback"):
				return col
	return null

func _update_hover() -> void:
	var hit := _active_ray_hit()
	_hovered_body = hit
	if hit != null:
		current_prompt = str(hit.get_meta("sc_prompt", "Interact"))
	else:
		current_prompt = ""

func trigger_primary_interact() -> bool:
	var target := _hovered_body
	if target == null:
		target = _active_ray_hit()
	if target == null and _cam != null:
		# Generous cone fallback within 3.5m for easy desktop testing.
		var forward := -_cam.global_basis.z
		var best_dot := 0.90
		for node in get_tree().get_nodes_in_group("sc_interactable"):
			if not (node is StaticBody3D) or not node.has_meta("sc_callback"):
				continue
			var to_obj: Vector3 = node.global_position - _cam.global_position
			if to_obj.length() > 3.5:
				continue
			var dot := forward.dot(to_obj.normalized())
			if dot > best_dot:
				best_dot = dot
				target = node
	if target != null and target.has_meta("sc_callback"):
		var cb = target.get_meta("sc_callback")
		var iid := str(target.get_meta("sc_interact_id", ""))
		if cb is Callable:
			cb.call()
			interact_triggered.emit(iid)
			return true
	return false

func get_head_pose() -> Dictionary:
	var pos := _cam.global_position if _cam != null else global_position + Vector3(0.0, 1.6, 0.0)
	var yaw := _cam.global_rotation_degrees.y if _cam != null else global_rotation_degrees.y
	var heading := fposmod(-yaw, 360.0)
	if heading >= 360.0 or heading < 0.0:
		heading = 0.0
	var hw := zone_width_m * 0.5
	var hd := zone_depth_m * 0.5
	var bstatus := "ok"
	if absf(pos.x) > hw or absf(pos.z) > hd:
		bstatus = "out_of_bounds"
	elif absf(pos.x) > hw - WALL_WARN_MARGIN or absf(pos.z) > hd - WALL_WARN_MARGIN:
		bstatus = "near_wall"
	return {
		"position": pos,
		"heading_deg": heading,
		"boundary_status": bstatus,
		"tracking_state": "ready",
	}
