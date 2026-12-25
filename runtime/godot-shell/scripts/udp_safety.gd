extends Node

signal proximity_updated(risk: String, peers: Array)

const POSE_MAGIC := 0x53435031 # "SCP1"
const PROXIMITY_MAGIC := 0x53435331 # "SCS1"
const MAC_SIZE := 16
const SEND_INTERVAL_SEC := 0.05 # 20 Hz

var _udp := PacketPeerUDP.new()
var _crypto := Crypto.new()
var _key: PackedByteArray = PackedByteArray()
var _device_id: String = ""
var _anchor_mode: String = "local_stage"
var _tracking_map_id: String = ""
var _stream_epoch: int = 1
var _seq: int = 0
var _last_rx_seq: int = -1
var _last_rx_msec: int = 0
var _downlink_timed_out: bool = false
var _enabled: bool = false
var _send_accum: float = 0.0
var _last_logged_risk: String = ""
var _last_logged_peers: int = -1

var rig: Node = null

func configure(udp_host: String, udp_port: int, key_hex: String, device_id: String, anchor_mode: String, tracking_map_id: String, p_rig: Node, stream_epoch: int = 1) -> void:
	_device_id = device_id
	_anchor_mode = anchor_mode
	_tracking_map_id = tracking_map_id if anchor_mode == "shared_venue_origin" else ""
	rig = p_rig
	if udp_host == "" or udp_port <= 0 or key_hex.length() != 64:
		_enabled = false
		return
	_key = key_hex.hex_decode()
	if _key.size() != 32:
		_enabled = false
		return
	_stream_epoch = maxi(1, stream_epoch)
	_seq = 0
	_last_rx_seq = -1
	_last_rx_msec = 0
	_downlink_timed_out = false
	var err := _udp.set_dest_address(udp_host, udp_port)
	if err != OK:
		push_error("[udp_safety] set_dest_address failed: %d" % err)
		_enabled = false
		return
	_enabled = true
	print("[udp_safety] active target=%s:%d anchor=%s map=%s epoch=%d" % [udp_host, udp_port, _anchor_mode, _tracking_map_id, _stream_epoch])

func _process(delta: float) -> void:
	if not _enabled:
		return
	_drain_incoming()
	if _anchor_mode == "shared_venue_origin" and _last_rx_msec > 0 and not _downlink_timed_out:
		if Time.get_ticks_msec() - _last_rx_msec > 2000:
			_downlink_timed_out = true
			print("[udp_safety] downlink timeout -> warning")
			proximity_updated.emit("warning", [])
	_send_accum += delta
	if _send_accum >= SEND_INTERVAL_SEC:
		_send_accum = 0.0
		_send_pose()

func _mac16(payload: PackedByteArray) -> PackedByteArray:
	return _crypto.hmac_digest(HashingContext.HASH_SHA256, _key, payload).slice(0, MAC_SIZE)

func _mac_equal(a: PackedByteArray, b: PackedByteArray) -> bool:
	if a.size() != b.size():
		return false
	var diff := 0
	for i in range(a.size()):
		diff |= (a[i] ^ b[i])
	return diff == 0

func _send_pose() -> void:
	if rig == null or not rig.has_method("get_head_pose"):
		return
	var pose: Dictionary = rig.get_head_pose()
	var pos: Vector3 = pose["position"]
	var heading: float = fposmod(float(pose["heading_deg"]), 360.0)
	if heading >= 360.0 or heading < 0.0:
		heading = 0.0
	var bound_str: String = str(pose["boundary_status"])
	var track_str: String = str(pose.get("tracking_state", "ready"))

	var anchor_code := 1 if _anchor_mode == "shared_venue_origin" else 0
	var track_code := 0
	if track_str == "degraded":
		track_code = 1
	elif track_str == "lost":
		track_code = 2
	var bound_code := 0
	if bound_str == "near_wall":
		bound_code = 1
	elif bound_str == "out_of_bounds":
		bound_code = 2
	var flags := (anchor_code & 0x03) | ((track_code & 0x03) << 2) | ((bound_code & 0x03) << 4)

	var spb := StreamPeerBuffer.new()
	spb.big_endian = true
	spb.put_u32(POSE_MAGIC)
	spb.put_u32(_stream_epoch)
	spb.put_u32(_seq)
	spb.put_u64(Time.get_ticks_msec())
	spb.put_u8(flags)
	spb.put_float(pos.x)
	spb.put_float(pos.y)
	spb.put_float(pos.z)
	spb.put_float(heading)

	var dev_bytes := _device_id.to_utf8_buffer()
	spb.put_u8(dev_bytes.size())
	spb.put_data(dev_bytes)
	var map_bytes := _tracking_map_id.to_utf8_buffer()
	spb.put_u8(map_bytes.size())
	spb.put_data(map_bytes)

	var payload := spb.data_array
	var mac := _mac16(payload)
	var pkt := PackedByteArray()
	pkt.append_array(payload)
	pkt.append_array(mac)
	if pkt.size() <= 1200:
		_udp.put_packet(pkt)
	_seq += 1

func _drain_incoming() -> void:
	while _udp.get_available_packet_count() > 0:
		var pkt := _udp.get_packet()
		if pkt.size() < 36 or pkt.size() > 1200:
			continue
		var payload := pkt.slice(0, pkt.size() - MAC_SIZE)
		var got_mac := pkt.slice(pkt.size() - MAC_SIZE, pkt.size())
		if not _mac_equal(got_mac, _mac16(payload)):
			continue
		var spb := StreamPeerBuffer.new()
		spb.big_endian = true
		spb.data_array = payload
		if spb.get_u32() != PROXIMITY_MAGIC:
			continue
		var seq_in: int = int(spb.get_u32())
		var _ts_in := spb.get_u64()
		var risk_code := spb.get_u8()
		var risk := "none"
		if risk_code == 1:
			risk = "warning"
		elif risk_code == 2:
			risk = "critical"

		var dev_len := spb.get_u8()
		if spb.get_available_bytes() < dev_len:
			continue
		var dev_id: String = spb.get_data(dev_len)[1].get_string_from_utf8()
		if dev_id != _device_id:
			continue

		var map_len := spb.get_u8()
		if spb.get_available_bytes() < map_len:
			continue
		var map_id: String = spb.get_data(map_len)[1].get_string_from_utf8()
		if _tracking_map_id != "" and map_id != _tracking_map_id:
			continue
		if seq_in <= _last_rx_seq:
			continue

		if spb.get_available_bytes() < 1:
			continue
		var peer_count := spb.get_u8()
		var peers: Array = []
		var valid := true
		for _i in range(peer_count):
			if spb.get_available_bytes() < 1:
				valid = false
				break
			var pid_len := spb.get_u8()
			if spb.get_available_bytes() < pid_len + 13:
				valid = false
				break
			var pid: String = spb.get_data(pid_len)[1].get_string_from_utf8()
			var px := spb.get_float()
			var py := spb.get_float()
			var pz := spb.get_float()
			var st_code := spb.get_u8()
			var st := "ready"
			if st_code == 1:
				st = "degraded"
			elif st_code == 2:
				st = "lost"
			elif st_code == 3:
				st = "stale"
			peers.append({
				"peerDeviceId": pid,
				"positionM": Vector3(px, py, pz),
				"peerTrackingState": st,
			})
		if valid:
			_last_rx_seq = seq_in
			_last_rx_msec = Time.get_ticks_msec()
			_downlink_timed_out = false
			if risk != _last_logged_risk or peers.size() != _last_logged_peers:
				_last_logged_risk = risk
				_last_logged_peers = peers.size()
				print("[udp_safety] proximity risk=%s peers=%d" % [risk, peers.size()])
			proximity_updated.emit(risk, peers)
