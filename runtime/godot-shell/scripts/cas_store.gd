extends Node

const COMPLETED_LRU_CAP := 64

var edge_url: String = ""
var device_id: String = ""
var fingerprint: String = ""
var cache_dir: String = ""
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

func download_and_verify_cartridge(manifest_hash: String) -> Dictionary:
	var mres: Dictionary = await http_call(HTTPClient.METHOD_GET, edge_url + "/api/v1/cartridges/" + manifest_hash)
	if mres["code"] != 200:
		push_error("[cas_store] manifest fetch failed code=%d hash=%s" % [mres["code"], manifest_hash])
		return {}
	var manifest = JSON.parse_string(mres["body"].get_string_from_utf8())
	if not (manifest is Dictionary) or str(manifest.get("manifestHash", "")) != manifest_hash:
		push_error("[cas_store] manifestHash mismatch on fetch")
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
		var ok := FileAccess.file_exists(local_path) and sha256_file_hex(local_path) == blob_hex
		if not ok:
			var bres: Dictionary = await http_call(HTTPClient.METHOD_GET, edge_url + "/cas/sha256/" + blob_hex)
			if bres["code"] != 200:
				push_error("[cas_store] blob fetch failed code=%d hex=%s" % [bres["code"], blob_hex])
				return {}
			var tmp_path := local_path + ".tmp"
			var f := FileAccess.open(tmp_path, FileAccess.WRITE)
			if f == null:
				return {}
			f.store_buffer(bres["body"])
			f.close()
			var actual_hex := sha256_file_hex(tmp_path)
			if actual_hex != blob_hex:
				DirAccess.remove_absolute(tmp_path)
				push_error("[cas_store] blob sha256 mismatch expected=%s actual=%s" % [blob_hex, actual_hex])
				return {}
			DirAccess.rename_absolute(tmp_path, local_path)
		if str(asset.get("path", "")) == entry_rel:
			entry_local = local_path
	if entry_local == "":
		return {}
	if not cached_hashes.has(manifest_hash):
		cached_hashes.append(manifest_hash)
	return {"manifest": manifest, "entrypoint_path": entry_local}
