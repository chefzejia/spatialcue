package core

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	MaxUDPPacketBytes = 1200
	PoseMagic         = uint32(0x53435031) // "SCP1"
	ProximityMagic    = uint32(0x53435331) // "SCS1"
	MACSize           = 16
	MaxNearbyPeers    = 8
)

var (
	ErrPacketMalformed = errors.New("udp packet malformed")
	ErrPacketTooLarge  = errors.New("udp packet exceeds MTU limit")
	ErrPacketAuth      = errors.New("udp packet authentication failed")
)

func computeMAC(key, payload []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	sum := mac.Sum(nil)
	return sum[:MACSize]
}

func writeShortString(buf *bytes.Buffer, s string) error {
	if len(s) > 255 {
		return fmt.Errorf("wire string exceeds 255 bytes: %q", s)
	}
	buf.WriteByte(byte(len(s)))
	buf.WriteString(s)
	return nil
}

func readShortString(b []byte, off *int) (string, error) {
	if *off >= len(b) {
		return "", ErrPacketMalformed
	}
	n := int(b[*off])
	*off++
	if *off+n > len(b) {
		return "", ErrPacketMalformed
	}
	s := string(b[*off : *off+n])
	*off += n
	return s, nil
}

func writeFloat32(buf *bytes.Buffer, v float64) error {
	if !isFinite(v) {
		return errors.New("non-finite float in wire packet")
	}
	var tmp [4]byte
	binary.BigEndian.PutUint32(tmp[:], math.Float32bits(float32(v)))
	buf.Write(tmp[:])
	return nil
}

func readFloat32(b []byte, off *int) (float64, error) {
	if *off+4 > len(b) {
		return 0, ErrPacketMalformed
	}
	v := float64(math.Float32frombits(binary.BigEndian.Uint32(b[*off : *off+4])))
	*off += 4
	if !isFinite(v) {
		return 0, ErrPacketMalformed
	}
	return v, nil
}

func encodeAnchorMode(m string) (byte, error) {
	switch m {
	case "local_stage":
		return 0, nil
	case "shared_venue_origin":
		return 1, nil
	default:
		return 0, fmt.Errorf("invalid anchorMode %q", m)
	}
}

func decodeAnchorMode(b byte) (string, error) {
	switch b {
	case 0:
		return "local_stage", nil
	case 1:
		return "shared_venue_origin", nil
	default:
		return "", ErrPacketMalformed
	}
}

func encodeTrackingState(s string) (byte, error) {
	switch s {
	case "ready":
		return 0, nil
	case "degraded":
		return 1, nil
	case "lost":
		return 2, nil
	case "stale":
		return 3, nil
	default:
		return 0, fmt.Errorf("invalid trackingState %q", s)
	}
}

func decodeTrackingState(b byte, allowStale bool) (string, error) {
	switch b {
	case 0:
		return "ready", nil
	case 1:
		return "degraded", nil
	case 2:
		return "lost", nil
	case 3:
		if allowStale {
			return "stale", nil
		}
		return "", ErrPacketMalformed
	default:
		return "", ErrPacketMalformed
	}
}

func encodeBoundaryStatus(s string) (byte, error) {
	switch s {
	case "ok":
		return 0, nil
	case "near_wall":
		return 1, nil
	case "out_of_bounds":
		return 2, nil
	default:
		return 0, fmt.Errorf("invalid boundaryStatus %q", s)
	}
}

func decodeBoundaryStatus(b byte) (string, error) {
	switch b {
	case 0:
		return "ok", nil
	case 1:
		return "near_wall", nil
	case 2:
		return "out_of_bounds", nil
	default:
		return "", ErrPacketMalformed
	}
}

func encodeProximityRisk(s string) (byte, error) {
	switch s {
	case "none":
		return 0, nil
	case "warning":
		return 1, nil
	case "critical":
		return 2, nil
	default:
		return 0, fmt.Errorf("invalid proximityRisk %q", s)
	}
}

func decodeProximityRisk(b byte) (string, error) {
	switch b {
	case 0:
		return "none", nil
	case 1:
		return "warning", nil
	case 2:
		return "critical", nil
	default:
		return "", ErrPacketMalformed
	}
}

// EncodePoseFrame encodes and HMAC-authenticates a DevicePoseFrame strictly under MaxUDPPacketBytes.
func EncodePoseFrame(f DevicePoseFrame, key []byte) ([]byte, error) {
	if len(key) == 0 {
		return nil, errors.New("empty UDP signing key")
	}
	if err := ValidateDevicePoseFrame(f); err != nil {
		return nil, err
	}
	anchor, err := encodeAnchorMode(f.AnchorMode)
	if err != nil {
		return nil, err
	}
	track, err := encodeTrackingState(f.TrackingState)
	if err != nil || track == 3 {
		return nil, fmt.Errorf("invalid uplink trackingState %q", f.TrackingState)
	}
	bound, err := encodeBoundaryStatus(f.BoundaryStatus)
	if err != nil {
		return nil, err
	}
	flags := (anchor & 0x03) | ((track & 0x03) << 2) | ((bound & 0x03) << 4)

	var buf bytes.Buffer
	var hdr [21]byte
	binary.BigEndian.PutUint32(hdr[0:4], PoseMagic)
	binary.BigEndian.PutUint32(hdr[4:8], f.StreamEpoch)
	binary.BigEndian.PutUint32(hdr[8:12], f.Seq)
	binary.BigEndian.PutUint64(hdr[12:20], f.UptimeMs)
	hdr[20] = flags
	buf.Write(hdr[:])

	for _, val := range []float64{f.PositionM.X, f.PositionM.Y, f.PositionM.Z, f.HeadingDeg} {
		if err := writeFloat32(&buf, val); err != nil {
			return nil, err
		}
	}
	if err := writeShortString(&buf, f.DeviceID); err != nil {
		return nil, err
	}
	if err := writeShortString(&buf, f.TrackingMapID); err != nil {
		return nil, err
	}
	mac := computeMAC(key, buf.Bytes())
	buf.Write(mac)
	if buf.Len() > MaxUDPPacketBytes {
		return nil, ErrPacketTooLarge
	}
	return buf.Bytes(), nil
}

// DecodePoseFrame parses and authenticates a DevicePoseFrame packet using keyLookup(deviceID).
func DecodePoseFrame(pkt []byte, keyLookup func(deviceID string) ([]byte, bool)) (DevicePoseFrame, error) {
	if len(pkt) > MaxUDPPacketBytes {
		return DevicePoseFrame{}, ErrPacketTooLarge
	}
	if len(pkt) < 21+16+2+MACSize {
		return DevicePoseFrame{}, ErrPacketMalformed
	}
	payload := pkt[:len(pkt)-MACSize]
	gotMAC := pkt[len(pkt)-MACSize:]

	if binary.BigEndian.Uint32(payload[0:4]) != PoseMagic {
		return DevicePoseFrame{}, ErrPacketMalformed
	}
	streamEpoch := binary.BigEndian.Uint32(payload[4:8])
	seq := binary.BigEndian.Uint32(payload[8:12])
	uptimeMs := binary.BigEndian.Uint64(payload[12:20])
	flags := payload[20]
	if flags&0xC0 != 0 {
		return DevicePoseFrame{}, ErrPacketMalformed
	}
	anchor, err := decodeAnchorMode(flags & 0x03)
	if err != nil {
		return DevicePoseFrame{}, err
	}
	track, err := decodeTrackingState((flags>>2)&0x03, false)
	if err != nil {
		return DevicePoseFrame{}, err
	}
	bound, err := decodeBoundaryStatus((flags >> 4) & 0x03)
	if err != nil {
		return DevicePoseFrame{}, err
	}

	off := 21
	x, err := readFloat32(payload, &off)
	if err != nil {
		return DevicePoseFrame{}, err
	}
	y, err := readFloat32(payload, &off)
	if err != nil {
		return DevicePoseFrame{}, err
	}
	z, err := readFloat32(payload, &off)
	if err != nil {
		return DevicePoseFrame{}, err
	}
	heading, err := readFloat32(payload, &off)
	if err != nil {
		return DevicePoseFrame{}, err
	}
	deviceID, err := readShortString(payload, &off)
	if err != nil {
		return DevicePoseFrame{}, err
	}
	mapID, err := readShortString(payload, &off)
	if err != nil {
		return DevicePoseFrame{}, err
	}
	if off != len(payload) {
		return DevicePoseFrame{}, ErrPacketMalformed
	}

	key, ok := keyLookup(deviceID)
	if !ok || len(key) == 0 {
		return DevicePoseFrame{}, ErrPacketAuth
	}
	if !hmac.Equal(gotMAC, computeMAC(key, payload)) {
		return DevicePoseFrame{}, ErrPacketAuth
	}

	frame := DevicePoseFrame{
		DeviceID:       deviceID,
		StreamEpoch:    streamEpoch,
		AnchorMode:     anchor,
		TrackingMapID:  mapID,
		Seq:            seq,
		UptimeMs:       uptimeMs,
		PositionM:      Position3M{X: x, Y: y, Z: z},
		HeadingDeg:     heading,
		TrackingState:  track,
		BoundaryStatus: bound,
	}
	if err := ValidateDevicePoseFrame(frame); err != nil {
		return DevicePoseFrame{}, fmt.Errorf("%w: %v", ErrPacketMalformed, err)
	}
	return frame, nil
}

// EncodeProximityFrame encodes and HMAC-authenticates a SafetyProximityFrame (without derived distanceM).
func EncodeProximityFrame(f SafetyProximityFrame, key []byte) ([]byte, error) {
	if len(key) == 0 {
		return nil, errors.New("empty UDP signing key")
	}
	if f.DeviceID == "" || f.TrackingMapID == "" {
		return nil, errors.New("proximity frame requires deviceId and trackingMapId")
	}
	if len(f.NearbyPeers) > MaxNearbyPeers {
		return nil, fmt.Errorf("nearbyPeers %d exceeds cap %d", len(f.NearbyPeers), MaxNearbyPeers)
	}
	risk, err := encodeProximityRisk(f.ProximityRisk)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	var hdr [17]byte
	binary.BigEndian.PutUint32(hdr[0:4], ProximityMagic)
	binary.BigEndian.PutUint32(hdr[4:8], f.Seq)
	binary.BigEndian.PutUint64(hdr[8:16], f.TimestampMs)
	hdr[16] = risk
	buf.Write(hdr[:])

	if err := writeShortString(&buf, f.DeviceID); err != nil {
		return nil, err
	}
	if err := writeShortString(&buf, f.TrackingMapID); err != nil {
		return nil, err
	}
	buf.WriteByte(byte(len(f.NearbyPeers)))
	for _, peer := range f.NearbyPeers {
		if peer.PeerDeviceID == "" {
			return nil, errors.New("nearbyPeer requires peerDeviceId")
		}
		if err := writeShortString(&buf, peer.PeerDeviceID); err != nil {
			return nil, err
		}
		for _, val := range []float64{peer.PositionM.X, peer.PositionM.Y, peer.PositionM.Z} {
			if err := writeFloat32(&buf, val); err != nil {
				return nil, err
			}
		}
		st, err := encodeTrackingState(peer.PeerTrackingState)
		if err != nil {
			return nil, err
		}
		buf.WriteByte(st)
	}
	mac := computeMAC(key, buf.Bytes())
	buf.Write(mac)
	if buf.Len() > MaxUDPPacketBytes {
		return nil, ErrPacketTooLarge
	}
	return buf.Bytes(), nil
}

// DecodeProximityFrame parses and authenticates a SafetyProximityFrame packet.
func DecodeProximityFrame(pkt []byte, key []byte) (SafetyProximityFrame, error) {
	if len(key) == 0 {
		return SafetyProximityFrame{}, ErrPacketAuth
	}
	if len(pkt) > MaxUDPPacketBytes {
		return SafetyProximityFrame{}, ErrPacketTooLarge
	}
	if len(pkt) < 17+3+MACSize {
		return SafetyProximityFrame{}, ErrPacketMalformed
	}
	payload := pkt[:len(pkt)-MACSize]
	gotMAC := pkt[len(pkt)-MACSize:]
	if binary.BigEndian.Uint32(payload[0:4]) != ProximityMagic {
		return SafetyProximityFrame{}, ErrPacketMalformed
	}
	if !hmac.Equal(gotMAC, computeMAC(key, payload)) {
		return SafetyProximityFrame{}, ErrPacketAuth
	}

	seq := binary.BigEndian.Uint32(payload[4:8])
	ts := binary.BigEndian.Uint64(payload[8:16])
	risk, err := decodeProximityRisk(payload[16])
	if err != nil {
		return SafetyProximityFrame{}, err
	}
	off := 17
	deviceID, err := readShortString(payload, &off)
	if err != nil || deviceID == "" {
		return SafetyProximityFrame{}, ErrPacketMalformed
	}
	mapID, err := readShortString(payload, &off)
	if err != nil || mapID == "" {
		return SafetyProximityFrame{}, ErrPacketMalformed
	}
	if off >= len(payload) {
		return SafetyProximityFrame{}, ErrPacketMalformed
	}
	count := int(payload[off])
	off++
	if count > MaxNearbyPeers {
		return SafetyProximityFrame{}, ErrPacketMalformed
	}
	peers := make([]NearbyPeerPose, 0, count)
	for range count {
		pid, err := readShortString(payload, &off)
		if err != nil || pid == "" {
			return SafetyProximityFrame{}, ErrPacketMalformed
		}
		x, err := readFloat32(payload, &off)
		if err != nil {
			return SafetyProximityFrame{}, err
		}
		y, err := readFloat32(payload, &off)
		if err != nil {
			return SafetyProximityFrame{}, err
		}
		z, err := readFloat32(payload, &off)
		if err != nil {
			return SafetyProximityFrame{}, err
		}
		if off >= len(payload) {
			return SafetyProximityFrame{}, ErrPacketMalformed
		}
		st, err := decodeTrackingState(payload[off], true)
		off++
		if err != nil {
			return SafetyProximityFrame{}, err
		}
		peers = append(peers, NearbyPeerPose{
			PeerDeviceID:      pid,
			PositionM:         Position3M{X: x, Y: y, Z: z},
			PeerTrackingState: st,
		})
	}
	if off != len(payload) {
		return SafetyProximityFrame{}, ErrPacketMalformed
	}
	return SafetyProximityFrame{
		DeviceID:      deviceID,
		TrackingMapID: mapID,
		Seq:           seq,
		TimestampMs:   ts,
		ProximityRisk: risk,
		NearbyPeers:   peers,
	}, nil
}
