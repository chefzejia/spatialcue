extends Node3D

const CASStoreScript := preload("res://scripts/cas_store.gd")
const UDPSafetyScript := preload("res://scripts/udp_safety.gd")
const XRRigScript := preload("res://scripts/xr_rig.gd")
const SafetyHUDScript := preload("res://scripts/safety_hud.gd")
const LobbyUIScript := preload("res://scripts/lobby_ui.gd")
const CartridgeRuntimeScript := preload("res://scripts/cartridge_runtime.gd")
const AgentScript := preload("res://scripts/agent.gd")
const I18nScript := preload("res://scripts/i18n.gd")

func _ready() -> void:
	var opts := _parse_args(OS.get_cmdline_user_args())
	var def_locale: String = I18nScript.normalize_locale(str(opts["locale"]))
	opts["default_locale"] = def_locale
	if DisplayServer.get_name() != "headless":
		if str(opts["window_title"]) != "":
			DisplayServer.window_set_title(str(opts["window_title"]))
		if opts.has("window_pos"):
			DisplayServer.window_set_position(opts["window_pos"])

	var lobby_ui := LobbyUIScript.new()
	lobby_ui.name = "LobbyUI"
	add_child(lobby_ui)
	lobby_ui.configure_zone(float(opts["zone_w"]), float(opts["zone_d"]))
	lobby_ui.set_locale(def_locale)

	var rig := XRRigScript.new()
	rig.name = "XRRig"
	add_child(rig)
	rig.configure(opts["start_pos"], float(opts["zone_w"]), float(opts["zone_d"]))

	var safety_hud := SafetyHUDScript.new()
	safety_hud.name = "SafetyHUD"
	$SafetyOverlay.add_child(safety_hud)
	safety_hud.configure_zone(float(opts["zone_w"]), float(opts["zone_d"]))
	safety_hud.set_locale(def_locale)

	var cas_store := CASStoreScript.new()
	cas_store.name = "CASStore"
	add_child(cas_store)
	cas_store.configure(str(opts["edge_url"]), str(opts["device_id"]), str(opts["fingerprint"]), str(opts["cache_dir"]))

	var cartridge_rt := CartridgeRuntimeScript.new()
	cartridge_rt.name = "CartridgeRuntime"
	cartridge_rt.sandbox = $CartridgeSandbox
	add_child(cartridge_rt)

	var agent := AgentScript.new()
	agent.name = "Agent"
	add_child(agent)
	agent.configure(opts, cas_store, rig, safety_hud, lobby_ui, cartridge_rt)

	var udp_safety := UDPSafetyScript.new()
	udp_safety.name = "UDPSafety"
	add_child(udp_safety)
	udp_safety.proximity_updated.connect(agent.on_proximity_updated)
	udp_safety.configure(
		str(opts["udp_host"]),
		int(opts["udp_port"]),
		str(opts["udp_key_hex"]),
		str(opts["device_id"]),
		str(opts["anchor_mode"]),
		str(opts["tracking_map_id"]),
		rig,
		cas_store.next_stream_epoch(),
	)

func _parse_args(args: PackedStringArray) -> Dictionary:
	var opts: Dictionary = {
		"edge_url": "",
		"udp_host": "",
		"udp_port": 0,
		"udp_key_hex": "",
		"device_id": "",
		"fingerprint": "",
		"cache_dir": ProjectSettings.globalize_path("user://spatialcue_cache"),
		"runtime_kind": "godot-openxr",
		"runtime_version": "abi-1",
		"anchor_mode": "local_stage",
		"tracking_map_id": "",
		"start_pos": Vector2(0.0, 2.2),
		"zone_w": 8.0,
		"zone_d": 8.0,
		"window_title": "",
		"locale": "",
		"auto_play": false,
		"auto_exit_after_complete": false,
	}
	for arg in args:
		if arg.begins_with("--edge-url="):
			opts["edge_url"] = arg.substr(11)
		elif arg.begins_with("--udp-host="):
			opts["udp_host"] = arg.substr(11)
		elif arg.begins_with("--udp-port="):
			opts["udp_port"] = int(arg.substr(11))
		elif arg.begins_with("--udp-key-hex="):
			opts["udp_key_hex"] = arg.substr(14)
		elif arg.begins_with("--device-id="):
			opts["device_id"] = arg.substr(12)
		elif arg.begins_with("--fingerprint="):
			opts["fingerprint"] = arg.substr(14)
		elif arg.begins_with("--cache-dir="):
			opts["cache_dir"] = arg.substr(12)
		elif arg.begins_with("--runtime-kind="):
			opts["runtime_kind"] = arg.substr(15)
		elif arg.begins_with("--runtime-version="):
			opts["runtime_version"] = arg.substr(18)
		elif arg.begins_with("--anchor-mode="):
			opts["anchor_mode"] = arg.substr(14)
		elif arg.begins_with("--tracking-map-id="):
			opts["tracking_map_id"] = arg.substr(18)
		elif arg.begins_with("--start-pos="):
			var parts := arg.substr(12).split(",")
			if parts.size() == 2:
				opts["start_pos"] = Vector2(float(parts[0]), float(parts[1]))
		elif arg.begins_with("--zone-size="):
			var zparts := arg.substr(12).split(",")
			if zparts.size() == 2:
				opts["zone_w"] = float(zparts[0])
				opts["zone_d"] = float(zparts[1])
		elif arg.begins_with("--window-title="):
			opts["window_title"] = arg.substr(15)
		elif arg.begins_with("--locale="):
			opts["locale"] = arg.substr(9)
		elif arg.begins_with("--window-pos="):
			var wparts := arg.substr(13).split(",")
			if wparts.size() == 2:
				opts["window_pos"] = Vector2i(int(wparts[0]), int(wparts[1]))
		elif arg == "--auto-play":
			opts["auto_play"] = true
		elif arg == "--auto-exit-after-complete":
			opts["auto_exit_after_complete"] = true
	return opts
