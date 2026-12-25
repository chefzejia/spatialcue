extends Node

@export var safety_overlay: Node3D
var xr_active: bool = false
var emergency_stop_active: bool = false

func init_xr() -> void:
	var iface := XRServer.find_interface("OpenXR")
	if iface == null:
		print("[xr_host] OpenXR interface unavailable; running in desktop/headless simulation mode")
		return
	if iface.is_initialized() or iface.initialize():
		xr_active = true
		print("[xr_host] OpenXR initialized")
	else:
		print("[xr_host] OpenXR init skipped (no headset attached); running in simulation mode")

func set_emergency_stop(active: bool, reason: String = "") -> void:
	if emergency_stop_active == active:
		return
	emergency_stop_active = active
	if safety_overlay != null:
		safety_overlay.visible = active
	print("[xr_host] safety_overlay=%s reason=%s" % [str(active), reason])
