extends Node

const COMPLETED_LRU_CAP := 64

var edge_url: String = ""
var device_id: String = ""
var fingerprint: String = ""
var cache_dir: String = ""
var max_package_bytes: int = 536870912
var cached_hashes: Array[String] = []
var completed_lru: Array[String] = []

func configure(p_edge_url: String, p_device_id: String, p_fingerprint: String, p_cache_dir: String) -> void:
	edge_url = p_edge_url.trim_suffix("/")
	device_id = p_device_id
	fingerprint = p_fingerprint
	cache_dir = p_cache_dir
	DirAccess.make_dir_recursive_absolute(cache_dir.path_join("blobs"))
	load_completed_lru()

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
	req.timeout = 15.0
	add_child(req)
	var err := req.request(url, _device_headers(body != ""), method, body)
	if err != OK:
		req.queue_free()
		return {"result": HTTPRequest.RESULT_CANT_CONNECT, "code": 0, "body": PackedByteArray()}
	var sig: Array = await req.request_completed
	req.queue_free()
	return {"result": sig[0], "code": sig[1], "headers": sig[2], "body": sig[3]}

func download_blob_to_file(url: String, dst_tmp: String) -> Dictionary:
	var req := HTTPRequest.new()
	req.timeout = 60.0
	req.download_file = dst_tmp
	add_child(req)
	var err := req.request(url, _device_headers(false), HTTPClient.METHOD_GET, "")
	if err != OK:
		req.queue_free()
		return {"result": HTTPRequest.RESULT_CANT_CONNECT, "code": 0}
	var sig: Array = await req.request_completed
	req.queue_free()
	return {"result": sig[0], "code": sig[1]}

func _stream_epoch_path() -> String:
	return cache_dir.path_join("stream_epoch.txt")

func next_stream_epoch() -> int:
	var cur: int = 0
	var p: String = _stream_epoch_path()
	if FileAccess.file_exists(p):
		cur = int(FileAccess.get_file_as_string(p).strip_edges())
	var next_val: int = 1 if (cur <= 0 or cur >= 0x7FFFFFFE) else (cur + 1)
	var tmp: String = p + ".tmp"
	var f := FileAccess.open(tmp, FileAccess.WRITE)
	if f != null:
		f.store_string(str(next_val))
		f.close()
		DirAccess.rename_absolute(tmp, p)
	return next_val

func is_hex64(s: String) -> bool:
	if s.length() != 64:
		return false
	for i in range(64):
		var c: int = s.unicode_at(i)
		var is_digit: bool = c >= 48 and c <= 57
		var is_lower_hex: bool = c >= 97 and c <= 102
		if not is_digit and not is_lower_hex:
			return false
	return true

func is_safe_id(s: String) -> bool:
	if s == "" or s == "." or s == "..":
		return false
	for i in range(s.length()):
		var c: int = s.unicode_at(i)
		var ok: bool = (c >= 48 and c <= 57) or (c >= 65 and c <= 90) or (c >= 97 and c <= 122) or c == 45 or c == 95 or c == 46
		if not ok:
			return false
	return true

func _lru_path() -> String:
	return cache_dir.path_join("completed_sessions.json")

func load_completed_lru() -> void:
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

func has_completed(session_id: String) -> bool:
	return completed_lru.has(session_id)

func record_completed(session_id: String) -> void:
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

func sha256_file_hex(path: String) -> String:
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

func _file_size(path: String) -> int:
	var f := FileAccess.open(path, FileAccess.READ)
	if f == null:
		return -1
	var sz: int = int(f.get_length())
	f.close()
	return sz

func download_and_verify_cartridge(manifest_hash: String) -> Dictionary:
	if not manifest_hash.begins_with("sha256:") or not is_hex64(manifest_hash.substr(7)):
		push_error("[cas_store] invalid manifestHash format: " + manifest_hash)
		return {}
	var mres: Dictionary = await http_call(HTTPClient.METHOD_GET, edge_url + "/api/v1/cartridges/" + manifest_hash)
	if mres["code"] != 200:
		push_error("[cas_store] manifest fetch failed code=%d hash=%s" % [mres["code"], manifest_hash])
		return {}
	var manifest = JSON.parse_string(mres["body"].get_string_from_utf8())
	if not (manifest is Dictionary) or str(manifest.get("manifestHash", "")) != manifest_hash:
		push_error("[cas_store] manifestHash mismatch on fetch")
		return {}
	var exp_id: String = str(manifest.get("experienceId", ""))
	var rel_id: String = str(manifest.get("releaseId", ""))
	if not is_safe_id(exp_id) or not is_safe_id(rel_id):
		push_error("[cas_store] unsafe experienceId or releaseId")
		return {}
	var entry_rel: String = str(manifest.get("entrypoint", ""))
	var entry_local: String = ""
	var assets: Array = manifest.get("assets", [])
	var total_bytes: int = 0
	for asset in assets:
		var sha: String = str(asset.get("sha256", ""))
		if not sha.begins_with("sha256:") or not is_hex64(sha.substr(7)):
			push_error("[cas_store] invalid asset sha256: " + sha)
			return {}
		var abytes: int = int(asset.get("bytes", -1))
		if abytes < 0:
			push_error("[cas_store] invalid asset bytes")
			return {}
		total_bytes += abytes
		if total_bytes > max_package_bytes:
			push_error("[cas_store] package exceeds max_package_bytes=%d" % max_package_bytes)
			return {}
	for asset in assets:
		var sha: String = str(asset.get("sha256", ""))
		var blob_hex: String = sha.substr(7)
		var expected_bytes: int = int(asset.get("bytes", 0))
		var local_path: String = cache_dir.path_join("blobs").path_join(blob_hex)
		var ok: bool = FileAccess.file_exists(local_path) and _file_size(local_path) == expected_bytes and sha256_file_hex(local_path) == blob_hex
		if not ok:
			var tmp_path: String = local_path + ".tmp"
			var bres: Dictionary = await download_blob_to_file(edge_url + "/cas/sha256/" + blob_hex, tmp_path)
			if bres["code"] != 200 or bres["result"] != HTTPRequest.RESULT_SUCCESS:
				if FileAccess.file_exists(tmp_path):
					DirAccess.remove_absolute(tmp_path)
				push_error("[cas_store] blob fetch failed code=%d result=%d hex=%s" % [bres["code"], bres["result"], blob_hex])
				return {}
			var actual_bytes: int = _file_size(tmp_path)
			var actual_hex: String = sha256_file_hex(tmp_path)
			if actual_bytes != expected_bytes or actual_hex != blob_hex:
				DirAccess.remove_absolute(tmp_path)
				push_error("[cas_store] blob integrity mismatch expected=(%d,%s) actual=(%d,%s)" % [expected_bytes, blob_hex, actual_bytes, actual_hex])
				return {}
			DirAccess.rename_absolute(tmp_path, local_path)
		if str(asset.get("path", "")) == entry_rel:
			entry_local = local_path
	if entry_local == "":
		return {}
	if not cached_hashes.has(manifest_hash):
		cached_hashes.append(manifest_hash)
	return {"manifest": manifest, "entrypoint_path": entry_local}
