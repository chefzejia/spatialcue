extends Node

const CLEAN_RECYCLE_EXIT_CODE := 42
const COMPLETED_LRU_CAP := 64
const POLL_INTERVAL_SEC := 0.25

class RoomClient extends RefCounted:
	var _agent
	var _session_id: String
	var _seat_index: int

	func _init(agent, session_id: String, seat_index: int) -> void:
		_agent = agent
		_session_id = session_id
		_seat_index = seat_index

	func claim_entity(entity_id: String, expected_version: int) -> Dictionary:
		var url: String = _agent.edge_url + "/api/v1/sessions/" + _session_id + "/room/cas"
		var payload := JSON.stringify({
			"entityId": entity_id,
			"expectedVersion": expected_version,
			"seatIndex": _seat_index,
		})
		var res: Dictionary = await _agent.http_call(HTTPClient.METHOD_POST, url, payload)
		if res["code"] >= 200 and res["code"] < 300:
			var parsed = JSON.parse_string(res["body"].get_string_from_utf8())
			if parsed is Dictionary:
				return parsed
		return {"ok": false, "status": res["code"]}

	func set_kv(key: String, value: String) -> Dictionary:
		var url: String = _agent.edge_url + "/api/v1/sessions/" + _session_id + "/room/kv"
		var payload := JSON.stringify({"key": key, "value": value})
		var res: Dictionary = await _agent.http_call(HTTPClient.METHOD_POST, url, payload)
		if res["code"] >= 200 and res["code"] < 300:
			var parsed = JSON.parse_string(res["body"].get_string_from_utf8())
			if parsed is Dictionary:
				return parsed
		return {"ok": false, "status": res["code"]}

var edge_url: String = ""
var device_id: String = ""
var fingerprint: String = ""
var cache_dir: String = ""
var runtime_kind: String = "godot-openxr"
var runtime_version: String = "abi-1"
var auto_exit_after_complete: bool = false

var xr_host: Node = null
var cartridge_rt: Node = null

# Cold boot ALWAYS starts in idle with zero epoch/generation (never replays cached running).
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
var cached_hashes: Array[String] = []
var completed_lru: Array[String] = []

var _poll_accum: float = 0.0
var _polling: bool = false
var _last_renewal_msec: int = 0

func configure(opts: Dictionary, p_xr_host: Node, p_cartridge_rt: Node) -> void:
	edge_url = str(opts.get("edge_url", "")).trim_suffix("/")
	device_id = str(opts.get("device_id", ""))
	fingerprint = str(opts.get("fingerprint", ""))
	cache_dir = str(opts.get("cache_dir", ""))
	runtime_kind = str(opts.get("runtime_kind", "godot-openxr"))
	runtime_version = str(opts.get("runtime_version", "abi-1"))
	auto_exit_after_complete = bool(opts.get("auto_exit_after_complete", false))
	xr_host = p_xr_host
	cartridge_rt = p_cartridge_rt

	var rng := RandomNumberGenerator.new()
	rng.randomize()
	boot_id = "boot_%d_%d" % [int(Time.get_unix_time_from_system()), rng.randi()]
	applied_host_epoch = 0
	applied_generation = 0
	mode = "idle"

	DirAccess.make_dir_recursive_absolute(cache_dir.path_join("blobs"))
	_load_completed_lru()
	print("[agent] cold boot idle epoch=0 gen=0 bootId=%s device=%s lru=%d" % [boot_id, device_id, completed_lru.size()])

func _process(delta: float) -> void:
	if mode == "running" and cartridge_rt != null:
		cartridge_rt.tick(delta)
	if edge_url == "" or device_id == "" or fingerprint == "":
		return
	if lease_deadline_msec > 0 and mode in ["staging", "ready", "running", "paused"]:
		if Time.get_ticks_msec() > lease_deadline_msec:
			print("[agent] monotonic lease expired -> stopping cartridge and reverting to idle")
			if cartridge_rt != null:
				cartridge_rt.stop_and_clear()
			active_session_id = ""
			active_manifest_hash = ""
			lease_deadline_msec = 0
			mode = "idle"
			_report_observed_async()
	_poll_accum += delta
	if not _polling and _poll_accum >= POLL_INTERVAL_SEC:
		_poll_accum = 0.0
		_poll_once()

func _device_headers(has_json: bool = false) -> PackedStringArray:
	var h := PackedStringArray([
		"X-Device-Id: " + device_id,
		"X-Device-Fingerprint: " + fingerprint,
	])
	if has_json:
		h.append("Content-Type: application/json")
	return h

func http_call(method: int, url: String, body: String = "") -> Dictionary:
	var req := HTTPRequest.new()
	add_child(req)
	var err := req.request(url, _device_headers(body != ""), method, body)
	if err != OK:
		req.queue_free()
		return {"result": HTTPRequest.RESULT_CANT_CONNECT, "code": 0, "body": PackedByteArray()}
	var sig: Array = await req.request_completed
	req.queue_free()
	return {"result": sig[0], "code": sig[1], "headers": sig[2], "body": sig[3]}

func _lru_path() -> String:
	return cache_dir.path_join("completed_sessions.json")

func _load_completed_lru() -> void:
	completed_lru.clear()
	var p := _lru_path()
	if not FileAccess.file_exists(p):
		return
	var parsed = JSON.parse_string(FileAccess.get_file_as_string(p))
	if parsed is Array:
		for item in parsed:
			var s := str(item)
			if s != "" and not completed_lru.has(s):
				completed_lru.append(s)

func _record_completed_lru(session_id: String) -> void:
	if session_id == "":
		return
	completed_lru.erase(session_id)
	completed_lru.append(session_id)
	while completed_lru.size() > COMPLETED_LRU_CAP:
		completed_lru.pop_front()
	var tmp := _lru_path() + ".tmp"
	var f := FileAccess.open(tmp, FileAccess.WRITE)
	if f != null:
		f.store_string(JSON.stringify(completed_lru))
		f.close()
		DirAccess.rename_absolute(tmp, _lru_path())

func _report_telemetry() -> void:
	var payload := JSON.stringify({
		"deviceId": device_id,
		"bootId": boot_id,
		"uptimeMs": Time.get_ticks_msec(),
		"installedRuntimes": [{"runtimeKind": runtime_kind, "runtimeVersion": runtime_version}],
		"batteryPercent": 100,
		"freeStorageBytes": 16106127360,
		"trackingHealth": "ready",
		"networkHealth": "ok",
		"cachedManifestHashes": cached_hashes,
	})
	await http_call(HTTPClient.METHOD_POST, edge_url + "/api/v1/device/telemetry", payload)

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
	await http_call(HTTPClient.METHOD_POST, edge_url + "/api/v1/device/observed", JSON.stringify(obs))

func _report_observed_async() -> void:
	_report_observed()

func _poll_once() -> void:
	_polling = true
	await _report_telemetry()

	var dres: Dictionary = await http_call(HTTPClient.METHOD_GET, edge_url + "/api/v1/device/desired")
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
	var rres: Dictionary = await http_call(HTTPClient.METHOD_GET, edge_url + "/api/v1/device/renewal")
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
		if xr_host != null:
			xr_host.set_emergency_stop(true, "emergency_stop")
		applied_host_epoch = d_epoch
		applied_generation = d_gen
		active_session_id = ""
		active_manifest_hash = ""
		lease_deadline_msec = 0
		mode = "emergency_stop"
		await _report_observed()
		return

	if d_mode == "idle":
		if xr_host != null:
			xr_host.set_emergency_stop(false, "")
		if cartridge_rt != null:
			cartridge_rt.stop_and_clear()
		applied_host_epoch = d_epoch
		applied_generation = d_gen
		active_session_id = ""
		active_manifest_hash = ""
		lease_deadline_msec = 0
		mode = "idle"
		await _report_observed()
		return

	var sid := str(d.get("sessionId", ""))
	var mh := str(d.get("manifestHash", ""))
	var ttl_ms := int(d.get("leaseDurationMs", 30000))
	var seat_index := int(d.get("seatIndex", 0))

	if completed_lru.has(sid):
		print("[agent] ignoring already-completed session %s" % sid)
		applied_host_epoch = d_epoch
		applied_generation = d_gen
		mode = "idle"
		await _report_observed()
		return

	# Clean OS process recycle on cross-cartridge switch to avoid Godot res:// collisions & VRAM leaks.
	if loaded_manifest_hash != "" and loaded_manifest_hash != mh:
		print("[agent] recycling process (exit %d) to switch cartridge %s -> %s" % [CLEAN_RECYCLE_EXIT_CODE, loaded_manifest_hash, mh])
		get_tree().quit(CLEAN_RECYCLE_EXIT_CODE)
		return

	if xr_host != null:
		xr_host.set_emergency_stop(false, "")

	if d_mode == "stage":
		applied_host_epoch = d_epoch
		applied_generation = d_gen
		active_session_id = sid
		active_manifest_hash = mh
		lease_deadline_msec = Time.get_ticks_msec() + ttl_ms
		mode = "staging"
		await _report_observed()
		var ok := await _ensure_cartridge_staged(sid, mh, seat_index)
		if not ok:
			await _report_observed()
			return
		mode = "ready"
		await _report_observed()
		return

	if d_mode == "running":
		if active_session_id != sid or loaded_manifest_hash != mh:
			active_session_id = sid
			active_manifest_hash = mh
			var ok := await _ensure_cartridge_staged(sid, mh, seat_index)
			if not ok:
				applied_host_epoch = d_epoch
				applied_generation = d_gen
				await _report_observed()
				return
		applied_host_epoch = d_epoch
		applied_generation = d_gen
		lease_deadline_msec = Time.get_ticks_msec() + ttl_ms
		mode = "running"
		await _report_observed()
		var room_client := RoomClient.new(self, sid, seat_index)
		if cartridge_rt != null:
			cartridge_rt.start(room_client)
		return

	if d_mode == "paused":
		applied_host_epoch = d_epoch
		applied_generation = d_gen
		lease_deadline_msec = Time.get_ticks_msec() + ttl_ms
		mode = "paused"
		await _report_observed()

func _ensure_cartridge_staged(sid: String, mh: String, seat_index: int) -> bool:
	var fetched := await _download_and_verify_cartridge(mh)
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
	_record_completed_lru(sid)
	completed_session_id = sid
	active_session_id = ""
	active_manifest_hash = ""
	lease_deadline_msec = 0
	mode = "completed"
	print("[agent] completed session=%s recorded in LRU" % sid)
	await _report_observed()
	if auto_exit_after_complete:
		get_tree().quit(0)

func _sha256_file_hex(path: String) -> String:
	var f := FileAccess.open(path, FileAccess.READ)
	if f == null:
		return ""
	var hc := HashingContext.new()
	if hc.start(HashingContext.HASH_SHA256) != OK:
		f.close()
		return ""
	while f.get_position() < f.get_length():
		var chunk := f.get_buffer(65536)
		if chunk.is_empty():
			break
		hc.update(chunk)
	f.close()
	return hc.finish().hex_encode()

func _download_and_verify_cartridge(manifest_hash: String) -> Dictionary:
	var mres: Dictionary = await http_call(HTTPClient.METHOD_GET, edge_url + "/api/v1/cartridges/" + manifest_hash)
	if mres["code"] != 200:
		push_error("[agent] manifest fetch failed code=%d hash=%s" % [mres["code"], manifest_hash])
		return {}
	var manifest = JSON.parse_string(mres["body"].get_string_from_utf8())
	if not (manifest is Dictionary) or str(manifest.get("manifestHash", "")) != manifest_hash:
		push_error("[agent] manifestHash mismatch on fetch")
		return {}
	var entry_rel := str(manifest.get("entrypoint", ""))
	var entry_local := ""
	var assets: Array = manifest.get("assets", [])
	for asset in assets:
		var sha: String = str(asset.get("sha256", ""))
		if not sha.begins_with("sha256:"):
			return {}
		var blob_hex := sha.substr(7)
		var local_path := cache_dir.path_join("blobs").path_join(blob_hex)
		var ok := FileAccess.file_exists(local_path) and _sha256_file_hex(local_path) == blob_hex
		if not ok:
			var bres: Dictionary = await http_call(HTTPClient.METHOD_GET, edge_url + "/cas/sha256/" + blob_hex)
			if bres["code"] != 200:
				push_error("[agent] blob fetch failed code=%d hex=%s" % [bres["code"], blob_hex])
				return {}
			var tmp_path := local_path + ".tmp"
			var f := FileAccess.open(tmp_path, FileAccess.WRITE)
			if f == null:
				return {}
			f.store_buffer(bres["body"])
			f.close()
			var actual_hex := _sha256_file_hex(tmp_path)
			if actual_hex != blob_hex:
				DirAccess.remove_absolute(tmp_path)
				push_error("[agent] CAS blob sha256 mismatch expected=%s actual=%s" % [blob_hex, actual_hex])
				return {}
			DirAccess.rename_absolute(tmp_path, local_path)
		if str(asset.get("path", "")) == entry_rel:
			entry_local = local_path
	if entry_local == "":
		return {}
	if not cached_hashes.has(manifest_hash):
		cached_hashes.append(manifest_hash)
	return {"manifest": manifest, "entrypoint_path": entry_local}
