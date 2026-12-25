extends Node3D

const XRHostScript := preload("res://scripts/xr_host.gd")
const CartridgeRuntimeScript := preload("res://scripts/cartridge_runtime.gd")
const AgentScript := preload("res://scripts/agent.gd")

func _ready() -> void:
	var opts := _parse_args(OS.get_cmdline_user_args())
	var xr_host := XRHostScript.new()
	xr_host.name = "XRHost"
	xr_host.safety_overlay = $SafetyOverlay
	add_child(xr_host)
	xr_host.init_xr()

	var cartridge_rt := CartridgeRuntimeScript.new()
	cartridge_rt.name = "CartridgeRuntime"
	cartridge_rt.sandbox = $CartridgeSandbox
	add_child(cartridge_rt)

	var agent := AgentScript.new()
	agent.name = "Agent"
	add_child(agent)
	agent.configure(opts, xr_host, cartridge_rt)

func _parse_args(args: PackedStringArray) -> Dictionary:
	var opts: Dictionary = {
		"edge_url": "",
		"device_id": "",
		"fingerprint": "",
		"cache_dir": ProjectSettings.globalize_path("user://spatialcue_cache"),
		"runtime_kind": "godot-openxr",
		"runtime_version": "abi-1",
		"auto_exit_after_complete": false,
	}
	for arg in args:
		if arg.begins_with("--edge-url="):
			opts["edge_url"] = arg.substr(11)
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
		elif arg == "--auto-exit-after-complete":
			opts["auto_exit_after_complete"] = true
	return opts
