extends Node

const I18nScript := preload("res://scripts/i18n.gd")

const CLEAN_RECYCLE_EXIT_CODE := 42
const POLL_INTERVAL_SEC := 0.25

class RoomClient extends RefCounted:
	var _cas
	var _session_id: String
	var _seat_index: int

	func _init(cas_store, session_id: String, seat_index: int) -> void:
		_cas = cas_store
		_session_id = session_id
		_seat_index = seat_index

	func claim_entity(entity_id: String, expected_version: int) -> Dictionary:
		var url: String = _cas.edge_url + "/api/v1/sessions/" + _session_id + "/room/cas"
		var payload := JSON.stringify({
			"entityId": entity_id,
			"expectedVersion": expected_version,
			"seatIndex": _seat_index,
		})
		var res: Dictionary = await _cas.http_call(HTTPClient.METHOD_POST, url, payload)
		if res["code"] >= 200 and res["code"] < 300:
			var parsed = JSON.parse_string(res["body"].get_string_from_utf8())
			if parsed is Dictionary:
				return parsed
		return {"ok": false, "status": res["code"]}

	func set_kv(key: String, value: String) -> Dictionary:
		var url: String = _cas.edge_url + "/api/v1/sessions/" + _session_id + "/room/kv"
		var payload := JSON.stringify({"key": key, "value": value})
		var res: Dictionary = await _cas.http_call(HTTPClient.METHOD_POST, url, payload)
		if res["code"] >= 200 and res["code"] < 300:
			var parsed = JSON.parse_string(res["body"].get_string_from_utf8())
			if parsed is Dictionary:
				return parsed
		return {"ok": false, "status": res["code"]}

	func get_snapshot() -> Dictionary:
		var url: String = _cas.edge_url + "/api/v1/sessions/" + _session_id + "/room"
		var res: Dictionary = await _cas.http_call(HTTPClient.METHOD_GET, url)
		if res["code"] >= 200 and res["code"] < 300:
			var parsed = JSON.parse_string(res["body"].get_string_from_utf8())
			if parsed is Dictionary:
				return parsed
		return {}

var edge_url: String = ""
var device_id: String = ""
var runtime_kind: String = "godot-openxr"
var runtime_version: String = "abi-1"
var tracking_map_id: String = ""
var default_locale: String = "en"
var active_locale: String = "en"
var auto_play: bool = false
var auto_exit_after_complete: bool = false

var cas_store: Node = null
var rig: Node = null
var safety_hud: Node = null
var lobby_ui: Node = null
var cartridge_rt: Node = null

# Cold boot ALWAYS starts in idle with zero epoch/generation.
var boot_id: String = ""
var applied_host_epoch: int = 0
var applied_generation: int = 0
var mode: String = "idle"
var active_session_id: String = ""
var active_manifest_hash: String = ""
var loaded_manifest_hash: String = ""
var completed_session_id: String = ""
var error_code: String = ""
var error_detail: String = ""
var lease_deadline_msec: int = 0
var last_proximity_risk: String = "none"

var _poll_accum: float = 0.0
var _polling: bool = false
var _staging_inflight: bool = false
var _last_renewal_msec: int = 0

func configure(opts: Dictionary, p_cas: Node, p_rig: Node, p_safety: Node, p_lobby: Node, p_cartridge_rt: Node) -> void:
	edge_url = str(opts.get("edge_url", "")).trim_suffix("/")
	device_id = str(opts.get("device_id", ""))
	runtime_kind = str(opts.get("runtime_kind", "godot-openxr"))
	runtime_version = str(opts.get("runtime_version", "abi-1"))
	tracking_map_id = str(opts.get("tracking_map_id", "")) if str(opts.get("anchor_mode", "local_stage")) == "shared_venue_origin" else ""
	default_locale = I18nScript.normalize_locale(str(opts.get("default_locale", "")))
	active_locale = default_locale
	auto_play = bool(opts.get("auto_play", false))
	auto_exit_after_complete = bool(opts.get("auto_exit_after_complete", false))

	cas_store = p_cas
	rig = p_rig
	safety_hud = p_safety
	lobby_ui = p_lobby
	cartridge_rt = p_cartridge_rt

	var rng := RandomNumberGenerator.new()
	rng.randomize()
	boot_id = "boot_%d_%d" % [int(Time.get_unix_time_from_system()), rng.randi()]
	applied_host_epoch = 0
	applied_generation = 0
	mode = "idle"
	print("[agent] cold boot idle epoch=0 gen=0 bootId=%s device=%s locale=%s lru=%d autoPlay=%s" % [
		boot_id, device_id, active_locale, cas_store.completed_lru.size(), str(auto_play),
	])

func _apply_locale(loc: String) -> void:
	var norm: String = I18nScript.normalize_locale(loc)
	active_locale = norm
	if lobby_ui != null:
		lobby_ui.set_locale(norm)
	if safety_hud != null:
		safety_hud.set_locale(norm)

func on_proximity_updated(risk: String, peers: Array) -> void:
	last_proximity_risk = risk
	if safety_hud != null:
		safety_hud.update_proximity(risk, peers)

func _process(delta: float) -> void:
	if rig != null and safety_hud != null:
		var pose: Dictionary = rig.get_head_pose()
		safety_hud.update_boundary(str(pose["boundary_status"]))
	if lobby_ui != null:
		var prompt: String = str(rig.current_prompt) if rig != null else ""
		var extra: String = str(cartridge_rt.get_hud_status()) if cartridge_rt != null else ""
		lobby_ui.update_status(device_id, mode, last_proximity_risk, active_session_id, prompt, extra)

	if mode == "running" and cartridge_rt != null:
		cartridge_rt.tick(delta)
	if edge_url == "" or device_id == "":
		return
	if lease_deadline_msec > 0 and mode in ["staging", "ready", "running", "paused"]:
		if Time.get_ticks_msec() > lease_deadline_msec:
			print("[agent] monotonic lease expired -> stopping cartridge and reverting to idle")
			if cartridge_rt != null:
				cartridge_rt.stop_and_clear()
			if lobby_ui != null:
				lobby_ui.set_lobby_visible(true)
			active_session_id = ""
			active_manifest_hash = ""
			lease_deadline_msec = 0
			mode = "idle"
			_report_observed_async()
	_poll_accum += delta
	if not _polling and _poll_accum >= POLL_INTERVAL_SEC:
		_poll_accum = 0.0
		_poll_once()

func _report_telemetry() -> void:
	var tel: Dictionary = {
		"deviceId": device_id,
		"bootId": boot_id,
		"uptimeMs": Time.get_ticks_msec(),
		"installedRuntimes": [{"runtimeKind": runtime_kind, "runtimeVersion": runtime_version}],
		"batteryPercent": 100,
		"freeStorageBytes": 16106127360,
		"trackingHealth": "ready",
		"networkHealth": "ok",
		"cachedManifestHashes": cas_store.cached_hashes,
	}
	if tracking_map_id != "":
		tel["trackingMapId"] = tracking_map_id
	await cas_store.http_call(HTTPClient.METHOD_POST, edge_url + "/api/v1/device/telemetry", JSON.stringify(tel))

func _report_observed() -> void:
	var obs: Dictionary = {
		"deviceId": device_id,
		"bootId": boot_id,
		"uptimeMs": Time.get_ticks_msec(),
		"appliedHostEpoch": applied_host_epoch,
		"appliedGeneration": applied_generation,
		"mode": mode,
	}
	if mode in ["staging", "ready", "running", "paused"]:
		obs["activeSessionId"] = active_session_id
		obs["activeManifestHash"] = active_manifest_hash
	elif mode == "completed":
		obs["completedSessionId"] = completed_session_id
	elif mode == "fault":
		obs["errorCode"] = error_code if error_code != "" else "RUNTIME_FAULT"
		if error_detail != "":
			obs["errorDetail"] = error_detail
	await cas_store.http_call(HTTPClient.METHOD_POST, edge_url + "/api/v1/device/observed", JSON.stringify(obs))

func _report_observed_async() -> void:
	_report_observed()

func _poll_once() -> void:
	_polling = true
	await _report_telemetry()

	var dres: Dictionary = await cas_store.http_call(HTTPClient.METHOD_GET, edge_url + "/api/v1/device/desired")
	if dres["code"] == 200:
		var parsed = JSON.parse_string(dres["body"].get_string_from_utf8())
		if parsed is Dictionary:
			var d_epoch := int(parsed.get("hostEpoch", 0))
			var d_gen := int(parsed.get("generation", 0))
			if d_epoch > applied_host_epoch or (d_epoch == applied_host_epoch and d_gen > applied_generation):
				await _apply_desired(parsed)
			elif d_epoch == applied_host_epoch and d_gen == applied_generation and mode in ["staging", "ready", "running", "paused"]:
				await _poll_renewal()
			elif applied_host_epoch == 0 and applied_generation == 0:
				await _report_observed()
	_polling = false

func _poll_renewal() -> void:
	var now_msec := Time.get_ticks_msec()
	if now_msec - _last_renewal_msec < 500:
		return
	_last_renewal_msec = now_msec
	var rres: Dictionary = await cas_store.http_call(HTTPClient.METHOD_GET, edge_url + "/api/v1/device/renewal")
	if rres["code"] == 200:
		var ren = JSON.parse_string(rres["body"].get_string_from_utf8())
		if ren is Dictionary:
			if int(ren.get("hostEpoch", -1)) == applied_host_epoch and int(ren.get("generation", -1)) == applied_generation:
				lease_deadline_msec = Time.get_ticks_msec() + int(ren.get("leaseDurationMs", 0))
				print("[agent] lease renewed epoch=%d gen=%d ttlMs=%d" % [applied_host_epoch, applied_generation, int(ren.get("leaseDurationMs", 0))])

func _apply_desired(d: Dictionary) -> void:
	var d_epoch := int(d.get("hostEpoch", 0))
	var d_gen := int(d.get("generation", 0))
	var d_mode := str(d.get("mode", "idle"))

	if d_mode == "emergency_stop":
		if cartridge_rt != null:
			cartridge_rt.stop_and_clear()
		if lobby_ui != null:
			lobby_ui.set_lobby_visible(true)
		if safety_hud != null:
			safety_hud.set_emergency_stop(true, "emergency_stop")
		applied_host_epoch = d_epoch
		applied_generation = d_gen
		active_session_id = ""
		active_manifest_hash = ""
		lease_deadline_msec = 0
		mode = "emergency_stop"
		await _report_observed()
		return

	if d_mode == "idle":
		if safety_hud != null:
			safety_hud.set_emergency_stop(false, "")
		if cartridge_rt != null:
			cartridge_rt.stop_and_clear()
		if lobby_ui != null:
			lobby_ui.set_lobby_visible(true)
		_apply_locale(default_locale)
		applied_host_epoch = d_epoch
		applied_generation = d_gen
		active_session_id = ""
		active_manifest_hash = ""
		lease_deadline_msec = 0
		mode = "idle"
		await _report_observed()
		return

	var sid: String = str(d.get("sessionId", ""))
	var mh: String = str(d.get("manifestHash", ""))
	var ttl_ms: int = int(d.get("leaseDurationMs", 30000))
	var seat_index: int = int(d.get("seatIndex", 0))
	var d_loc: String = str(d.get("locale", ""))
	var target_loc: String = d_loc if d_loc != "" else default_locale
	if target_loc != active_locale:
		_apply_locale(target_loc)
	print("[agent] apply locale=%s session=%s seat=%d" % [active_locale, sid, seat_index])

	if cas_store.has_completed(sid):
		print("[agent] ignoring already-completed session %s" % sid)
		applied_host_epoch = d_epoch
		applied_generation = d_gen
		mode = "idle"
		await _report_observed()
		return

	if loaded_manifest_hash != "" and loaded_manifest_hash != mh:
		print("[agent] recycling process (exit %d) to switch cartridge %s -> %s" % [CLEAN_RECYCLE_EXIT_CODE, loaded_manifest_hash, mh])
		get_tree().quit(CLEAN_RECYCLE_EXIT_CODE)
		return

	if safety_hud != null:
		safety_hud.set_emergency_stop(false, "")

	if d_mode == "stage":
		applied_host_epoch = d_epoch
		applied_generation = d_gen
		active_session_id = sid
		active_manifest_hash = mh
		lease_deadline_msec = Time.get_ticks_msec() + ttl_ms
		mode = "staging"
		await _report_observed()
		if loaded_manifest_hash == mh:
			if lobby_ui != null:
				lobby_ui.set_lobby_visible(false)
			mode = "ready"
			await _report_observed()
		elif not _staging_inflight:
			_stage_async(d_epoch, d_gen, sid, mh, seat_index, "stage")
		return

	if d_mode == "running":
		var was_paused: bool = (mode == "paused" and active_session_id == sid and loaded_manifest_hash == mh)
		applied_host_epoch = d_epoch
		applied_generation = d_gen
		active_session_id = sid
		active_manifest_hash = mh
		lease_deadline_msec = Time.get_ticks_msec() + ttl_ms
		if loaded_manifest_hash != mh:
			mode = "staging"
			await _report_observed()
			if not _staging_inflight:
				_stage_async(d_epoch, d_gen, sid, mh, seat_index, "running")
			return
		if lobby_ui != null:
			lobby_ui.set_lobby_visible(false)
		mode = "running"
		await _report_observed()
		var room_client := RoomClient.new(cas_store, sid, seat_index)
		if cartridge_rt != null:
			if was_paused:
				cartridge_rt.resume(room_client)
			else:
				cartridge_rt.start(room_client)
		return

	if d_mode == "paused":
		applied_host_epoch = d_epoch
		applied_generation = d_gen
		active_session_id = sid
		active_manifest_hash = mh
		lease_deadline_msec = Time.get_ticks_msec() + ttl_ms
		if loaded_manifest_hash != mh:
			mode = "staging"
			await _report_observed()
			if not _staging_inflight:
				_stage_async(d_epoch, d_gen, sid, mh, seat_index, "paused")
			return
		if cartridge_rt != null:
			cartridge_rt.pause()
		mode = "paused"
		await _report_observed()

func _stage_async(d_epoch: int, d_gen: int, sid: String, mh: String, seat_index: int, target_mode: String) -> void:
	_staging_inflight = true
	var ok: bool = await _ensure_cartridge_staged(sid, mh, seat_index)
	_staging_inflight = false
	var still_same: bool = (active_session_id == sid and active_manifest_hash == mh and mode not in ["idle", "emergency_stop"])
	if not ok:
		if still_same and applied_host_epoch == d_epoch and applied_generation == d_gen:
			await _report_observed()
		return
	if not still_same:
		if cartridge_rt != null:
			cartridge_rt.stop_and_clear()
		loaded_manifest_hash = ""
		return
	if lobby_ui != null:
		lobby_ui.set_lobby_visible(false)
	var eff_mode: String = target_mode
	if mode == "running" or mode == "paused":
		eff_mode = mode
	elif mode == "staging" and applied_generation >= d_gen:
		eff_mode = target_mode
	if eff_mode == "running":
		mode = "running"
		await _report_observed()
		var rc := RoomClient.new(cas_store, sid, seat_index)
		if cartridge_rt != null:
			cartridge_rt.start(rc)
	elif eff_mode == "paused":
		if cartridge_rt != null:
			cartridge_rt.pause()
		mode = "paused"
		await _report_observed()
	else:
		mode = "ready"
		await _report_observed()

func _ensure_cartridge_staged(sid: String, mh: String, seat_index: int) -> bool:
	var fetched: Dictionary = await cas_store.download_and_verify_cartridge(mh)
	if fetched.is_empty():
		mode = "fault"
		error_code = "CAS_VERIFY_FAILED"
		error_detail = "manifest or blob verification failed"
		return false
	var manifest: Dictionary = fetched["manifest"]
	var pck_path: String = fetched["entrypoint_path"]
	var prefix := "res://cartridges/%s/%s" % [str(manifest["experienceId"]), str(manifest["releaseId"])]
	var ctx := {
		"sessionId": sid,
		"seatIndex": seat_index,
		"manifestHash": mh,
		"locale": active_locale,
		"autoPlay": auto_play,
		"deviceId": device_id,
		"complete": Callable(self, "_on_cartridge_completed").bind(sid),
	}
	if not cartridge_rt.load_and_stage(pck_path, prefix, mh, ctx):
		mode = "fault"
		error_code = "STAGE_FAILED"
		error_detail = "cartridge load_and_stage failed"
		return false
	loaded_manifest_hash = mh
	return true

func _on_cartridge_completed(sid: String) -> void:
	if sid != active_session_id or mode != "running":
		return
	if cartridge_rt != null:
		cartridge_rt.stop_and_clear()
	if lobby_ui != null:
		lobby_ui.set_lobby_visible(true)
	cas_store.record_completed(sid)
	completed_session_id = sid
	active_session_id = ""
	active_manifest_hash = ""
	lease_deadline_msec = 0
	mode = "completed"
	print("[agent] completed session=%s recorded in LRU" % sid)
	await _report_observed()
	if auto_exit_after_complete:
		get_tree().quit(0)
