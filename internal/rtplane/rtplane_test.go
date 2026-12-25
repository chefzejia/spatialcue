package rtplane

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/chefzejia/spatialcue/internal/core"
)

func TestSafetyGridMapIsolationStreamEpochStaleAndRevocation(t *testing.T) {
	srv, err := NewSafetyServer("127.0.0.1:0")
	if err != nil {
		t.Fatalf("NewSafetyServer: %v", err)
	}
	defer srv.Close()

	clock := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	kA := []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	kB := []byte("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	kC := []byte("cccccccccccccccccccccccccccccccc")
	srv.SetDeviceKey("hd_a", kA)
	srv.SetDeviceKey("hd_b", kB)
	srv.SetDeviceKey("hd_c", kC)

	send := func(f core.DevicePoseFrame, key []byte) (core.SafetyProximityFrame, bool) {
		pkt, err := core.EncodePoseFrame(f, key)
		if err != nil {
			t.Fatalf("EncodePoseFrame: %v", err)
		}
		reply, _, ok := srv.HandlePacket(pkt, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9999})
		if !ok {
			return core.SafetyProximityFrame{}, false
		}
		out, err := core.DecodeProximityFrame(reply, key)
		if err != nil {
			t.Fatalf("DecodeProximityFrame: %v", err)
		}
		return out, true
	}

	// Device C on a DIFFERENT trackingMapId must never show up in A's proximity frame.
	if _, ok := send(core.DevicePoseFrame{
		DeviceID: "hd_c", StreamEpoch: 1, AnchorMode: "shared_venue_origin", TrackingMapID: "map_other",
		Seq: 1, UptimeMs: 100, PositionM: core.Position3M{X: 0, Y: 1.6, Z: 0}, HeadingDeg: 0,
		TrackingState: "ready", BoundaryStatus: "ok",
	}, kC); !ok {
		t.Fatal("hd_c frame dropped")
	}

	// Device B at (0.8, 1.6, 0) on map_hall.
	if _, ok := send(core.DevicePoseFrame{
		DeviceID: "hd_b", StreamEpoch: 1, AnchorMode: "shared_venue_origin", TrackingMapID: "map_hall",
		Seq: 10, UptimeMs: 100, PositionM: core.Position3M{X: 0.8, Y: 1.6, Z: 0}, HeadingDeg: 0,
		TrackingState: "ready", BoundaryStatus: "ok",
	}, kB); !ok {
		t.Fatal("hd_b frame dropped")
	}

	// Device A at origin on map_hall sees B (0.8m -> critical) and NOT C.
	prox, ok := send(core.DevicePoseFrame{
		DeviceID: "hd_a", StreamEpoch: 1, AnchorMode: "shared_venue_origin", TrackingMapID: "map_hall",
		Seq: 1, UptimeMs: 100, PositionM: core.Position3M{X: 0, Y: 1.6, Z: 0}, HeadingDeg: 0,
		TrackingState: "ready", BoundaryStatus: "ok",
	}, kA)
	if !ok || prox.ProximityRisk != "critical" || len(prox.NearbyPeers) != 1 || prox.NearbyPeers[0].PeerDeviceID != "hd_b" {
		t.Fatalf("unexpected proximity frame: ok=%v frame=%+v", ok, prox)
	}

	// Same streamEpoch with stale seq is dropped.
	if _, ok := send(core.DevicePoseFrame{
		DeviceID: "hd_b", StreamEpoch: 1, AnchorMode: "shared_venue_origin", TrackingMapID: "map_hall",
		Seq: 5, UptimeMs: 120, PositionM: core.Position3M{X: 5, Y: 1.6, Z: 0}, HeadingDeg: 0,
		TrackingState: "ready", BoundaryStatus: "ok",
	}, kB); ok {
		t.Fatal("stale seq frame was unexpectedly accepted")
	}

	// Higher streamEpoch with seq=0 (after reboot) IS accepted!
	if _, ok := send(core.DevicePoseFrame{
		DeviceID: "hd_b", StreamEpoch: 2, AnchorMode: "shared_venue_origin", TrackingMapID: "map_hall",
		Seq: 0, UptimeMs: 50, PositionM: core.Position3M{X: 2.0, Y: 1.6, Z: 0}, HeadingDeg: 0,
		TrackingState: "ready", BoundaryStatus: "ok",
	}, kB); !ok {
		t.Fatal("higher streamEpoch with seq=0 was dropped")
	}

	// Advance clock > 1000ms without B sending updates -> B marked stale -> warning for A.
	clock = clock.Add(1500 * time.Millisecond)
	live := srv.LivePoses()
	foundStaleB := false
	for _, lv := range live {
		if lv.DeviceID == "hd_b" && lv.Stale && lv.AgeMs >= 1500 {
			foundStaleB = true
		}
	}
	if !foundStaleB {
		t.Fatalf("expected hd_b marked stale in LivePoses(), got %+v", live)
	}
	prox2, ok := send(core.DevicePoseFrame{
		DeviceID: "hd_a", StreamEpoch: 1, AnchorMode: "shared_venue_origin", TrackingMapID: "map_hall",
		Seq: 2, UptimeMs: 1600, PositionM: core.Position3M{X: 0, Y: 1.6, Z: 0}, HeadingDeg: 0,
		TrackingState: "ready", BoundaryStatus: "ok",
	}, kA)
	if !ok || len(prox2.NearbyPeers) != 1 || prox2.NearbyPeers[0].PeerTrackingState != "stale" || prox2.ProximityRisk != "warning" {
		t.Fatalf("expected stale peer warning, got %+v", prox2)
	}

	// Revoke hd_b -> frames immediately rejected and removed from grid.
	srv.RevokeDeviceKey("hd_b")
	if _, ok := send(core.DevicePoseFrame{
		DeviceID: "hd_b", StreamEpoch: 2, AnchorMode: "shared_venue_origin", TrackingMapID: "map_hall",
		Seq: 1, UptimeMs: 1700, PositionM: core.Position3M{X: 0.2, Y: 1.6, Z: 0}, HeadingDeg: 0,
		TrackingState: "ready", BoundaryStatus: "ok",
	}, kB); ok {
		t.Fatal("revoked device frame was accepted")
	}
	prox3, ok := send(core.DevicePoseFrame{
		DeviceID: "hd_a", StreamEpoch: 1, AnchorMode: "shared_venue_origin", TrackingMapID: "map_hall",
		Seq: 3, UptimeMs: 1800, PositionM: core.Position3M{X: 0, Y: 1.6, Z: 0}, HeadingDeg: 0,
		TrackingState: "ready", BoundaryStatus: "ok",
	}, kA)
	if !ok || len(prox3.NearbyPeers) != 0 || prox3.ProximityRisk != "none" {
		t.Fatalf("expected revoked peer removed from grid, got %+v", prox3)
	}

	// Real UDP loopback socket round-trip test.
	srv.Start()
	conn, err := net.Dial("udp", srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	pkt, _ := core.EncodePoseFrame(core.DevicePoseFrame{
		DeviceID: "hd_a", StreamEpoch: 1, AnchorMode: "shared_venue_origin", TrackingMapID: "map_hall",
		Seq: 4, UptimeMs: 1900, PositionM: core.Position3M{X: 0, Y: 1.6, Z: 0}, HeadingDeg: 0,
		TrackingState: "ready", BoundaryStatus: "ok",
	}, kA)
	if _, err := conn.Write(pkt); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, core.MaxUDPPacketBytes)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("UDP loopback read: %v", err)
	}
	got, err := core.DecodeProximityFrame(buf[:n], kA)
	if err != nil || got.Seq != 4 {
		t.Fatalf("unexpected loopback frame: %+v err %v", got, err)
	}
}

func TestSafetyGridCrossCellRadiusAndGhostEviction(t *testing.T) {
	srv, err := NewSafetyServer("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	clock := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	srv.SetClock(func() time.Time { return clock })

	kA := []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	kB := []byte("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	srv.SetDeviceKey("hd_a", kA)
	srv.SetDeviceKey("hd_b", kB)

	send := func(f core.DevicePoseFrame, key []byte) (core.SafetyProximityFrame, bool) {
		pkt, err := core.EncodePoseFrame(f, key)
		if err != nil {
			t.Fatal(err)
		}
		reply, _, ok := srv.HandlePacket(pkt, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9999})
		if !ok {
			return core.SafetyProximityFrame{}, false
		}
		out, err := core.DecodeProximityFrame(reply, key)
		if err != nil {
			t.Fatal(err)
		}
		return out, true
	}

	// hd_b at x=2.5 (cell 0), hd_a at x=0.0 (cell 0); hd_b moves to x=3.1 (cell 1), distance 2.5m from hd_a at x=0.6 (cell 0).
	if _, ok := send(core.DevicePoseFrame{
		DeviceID: "hd_b", StreamEpoch: 1, AnchorMode: "shared_venue_origin", TrackingMapID: "map_1",
		Seq: 1, UptimeMs: 100, PositionM: core.Position3M{X: 3.1, Y: 1.6, Z: 0}, HeadingDeg: 0,
		TrackingState: "ready", BoundaryStatus: "ok",
	}, kB); !ok {
		t.Fatal("hd_b send failed")
	}
	prox, ok := send(core.DevicePoseFrame{
		DeviceID: "hd_a", StreamEpoch: 1, AnchorMode: "shared_venue_origin", TrackingMapID: "map_1",
		Seq: 1, UptimeMs: 100, PositionM: core.Position3M{X: 0.6, Y: 1.6, Z: 0}, HeadingDeg: 0,
		TrackingState: "ready", BoundaryStatus: "ok",
	}, kA)
	if !ok || len(prox.NearbyPeers) != 1 || prox.NearbyPeers[0].PeerDeviceID != "hd_b" {
		t.Fatalf("expected 2.5m cross-cell peer hd_b detected, got %+v", prox)
	}

	// After 11s without packets, hd_b is evicted from both LivePoses() and the proximity grid.
	clock = clock.Add(11 * time.Second)
	for _, lv := range srv.LivePoses() {
		if lv.DeviceID == "hd_b" {
			t.Fatalf("expected expired hd_b filtered from LivePoses, got %+v", lv)
		}
	}
	proxAfter, ok := send(core.DevicePoseFrame{
		DeviceID: "hd_a", StreamEpoch: 1, AnchorMode: "shared_venue_origin", TrackingMapID: "map_1",
		Seq: 2, UptimeMs: 11100, PositionM: core.Position3M{X: 0.6, Y: 1.6, Z: 0}, HeadingDeg: 0,
		TrackingState: "ready", BoundaryStatus: "ok",
	}, kA)
	if !ok || len(proxAfter.NearbyPeers) != 0 || proxAfter.ProximityRisk != "none" {
		t.Fatalf("expected offline ghost hd_b evicted from grid, got %+v", proxAfter)
	}
}

func TestTier1SessionRoomClockCASKVAndQuota(t *testing.T) {
	rm := NewRoomManager()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	rm.SetClock(func() time.Time { return now })

	rm.EnsureRoom("ses_1")
	rm.Start("ses_1")
	now = now.Add(5 * time.Second)
	rm.Pause("ses_1")
	now = now.Add(60 * time.Second) // Paused duration must NOT advance elapsed clock!
	snap, err := rm.Snapshot("ses_1")
	if err != nil || snap.SessionElapsedMs != 5000 || snap.Running {
		t.Fatalf("unexpected paused snapshot: %+v err %v", snap, err)
	}
	rm.Start("ses_1")
	now = now.Add(2 * time.Second)

	// Atomic CAS entity ownership: only one seat wins expectedVersion=0.
	v, owner, ok, err := rm.ClaimEntity("ses_1", "key_gold", 0, 0)
	if err != nil || !ok || v != 1 || owner != 0 {
		t.Fatalf("first claim failed: v=%d owner=%d ok=%v err=%v", v, owner, ok, err)
	}
	v2, owner2, ok2, err := rm.ClaimEntity("ses_1", "key_gold", 0, 1)
	if err != nil || ok2 || v2 != 1 || owner2 != 0 {
		t.Fatalf("stale claim unexpectedly succeeded: v=%d owner=%d ok=%v err=%v", v2, owner2, ok2, err)
	}

	// KV set and 1 MiB quota enforcement.
	kvVer, err := rm.SetKV("ses_1", "door_a", []byte("open"))
	if err != nil || kvVer != 1 {
		t.Fatalf("SetKV: ver=%d err=%v", kvVer, err)
	}
	if _, err := rm.SetKV("ses_1", "huge", make([]byte, MaxRoomKVBytes+1)); !errors.Is(err, ErrKVQuota) {
		t.Fatalf("expected ErrKVQuota, got %v", err)
	}

	snap2, err := rm.Snapshot("ses_1")
	if err != nil || snap2.SessionElapsedMs != 7000 || snap2.Entities["key_gold"].OwnerSeat != 0 || string(snap2.KV["door_a"].Value) != "open" {
		t.Fatalf("unexpected hot-swap snapshot: %+v err %v", snap2, err)
	}
	rm.CloseRoom("ses_1")
	if _, err := rm.Snapshot("ses_1"); !errors.Is(err, ErrRoomNotFound) {
		t.Fatalf("expected ErrRoomNotFound after close, got %v", err)
	}
}
