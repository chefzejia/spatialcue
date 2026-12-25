package core

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func sampleCartridge(t *testing.T) ExperienceCartridge {
	t.Helper()
	c := ExperienceCartridge{
		ExperienceID:           "exp_demo",
		ReleaseID:              "rel_001",
		Title:                  "Demo <Interactive>",
		Runtime:                RuntimeTarget{RuntimeKind: "sample_rt", RuntimeVersion: "abi-1"},
		Entrypoint:             "scenes/scene..v2.glb",
		InteractionModel:       "interactive",
		NominalDurationSeconds: 180,
		SpaceRequirement: SpaceRequirement{
			MinWidthM:         2.5,
			MinDepthM:         2.5,
			AnchorRequirement: "shared_venue_origin",
			MinPlayers:        1,
			MaxPlayers:        4,
		},
		Assets: []ContentBlob{
			{Path: "scenes/scene..v2.glb", SHA256: "sha256:" + strings.Repeat("a", 64), Bytes: 2048},
			{Path: ".meta/config.json", SHA256: "sha256:" + strings.Repeat("b", 64), Bytes: 128},
		},
	}
	h, err := ComputeManifestHash(c)
	if err != nil {
		t.Fatalf("ComputeManifestHash: %v", err)
	}
	c.ManifestHash = h
	return c
}

func TestManifestHashDeterministicAndTamperProof(t *testing.T) {
	c1 := sampleCartridge(t)
	if err := ValidateCartridge(c1, 4096); err != nil {
		t.Fatalf("valid cartridge rejected: %v", err)
	}

	// Reordering assets must yield identical canonical manifestHash.
	c2 := c1
	c2.Assets = []ContentBlob{c1.Assets[1], c1.Assets[0]}
	h2, err := ComputeManifestHash(c2)
	if err != nil {
		t.Fatalf("ComputeManifestHash reordered: %v", err)
	}
	if h2 != c1.ManifestHash {
		t.Fatalf("asset order changed hash: %s != %s", h2, c1.ManifestHash)
	}

	// Tampering metadata must break ValidateCartridge.
	tampered := c1
	tampered.SpaceRequirement.MinWidthM = 1.0
	if err := ValidateCartridge(tampered, 4096); err == nil {
		t.Fatal("expected tampered minWidthM to fail manifestHash verification")
	}

	tamperedEntry := c1
	tamperedEntry.Entrypoint = ".meta/config.json"
	if err := ValidateCartridge(tamperedEntry, 4096); err == nil {
		t.Fatal("expected tampered entrypoint to fail manifestHash verification")
	}
}

func TestValidateCartridgeNegatives(t *testing.T) {
	base := sampleCartridge(t)

	badPaths := []string{
		"../a", "a/../b", "./a", "/a", "a//b", `\etc\passwd`, `C:\win`, `foo\bar`, "a\x00b", "   ", "scenes/main.glb\n",
	}
	for _, p := range badPaths {
		c := base
		c.Entrypoint = p
		if err := ValidateCartridge(c, 0); err == nil {
			t.Errorf("unsafe entrypoint %q unexpectedly accepted", p)
		}
	}

	// Duplicate asset path.
	dup := base
	dup.Assets = []ContentBlob{base.Assets[0], base.Assets[0]}
	if err := ValidateCartridge(dup, 0); err == nil {
		t.Fatal("duplicate asset path accepted")
	}

	// Entrypoint missing from assets[].
	miss := base
	miss.Entrypoint = "scenes/other.glb"
	if err := ValidateCartridge(miss, 0); err == nil {
		t.Fatal("missing entrypoint asset accepted")
	}

	// minPlayers > maxPlayers.
	badPlayers := base
	badPlayers.SpaceRequirement.MinPlayers = 4
	badPlayers.SpaceRequirement.MaxPlayers = 2
	if err := ValidateCartridge(badPlayers, 0); err == nil {
		t.Fatal("minPlayers > maxPlayers accepted")
	}

	// External maxPackageBytes exceeded.
	if err := ValidateCartridge(base, 100); err == nil {
		t.Fatal("package exceeding external maxPackageBytes accepted")
	}
}

func TestWirePoseRoundTripAndAuthFailures(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	wrongKey := []byte("fedcba9876543210fedcba9876543210")

	in := DevicePoseFrame{
		DeviceID:       "hd_001",
		StreamEpoch:    3,
		AnchorMode:     "shared_venue_origin",
		TrackingMapID:  "map_hall_a",
		Seq:            42,
		UptimeMs:       123456,
		PositionM:      Position3M{X: 1.25, Y: 1.65, Z: -2.5},
		HeadingDeg:     270.5,
		TrackingState:  "ready",
		BoundaryStatus: "near_wall",
	}
	pkt, err := EncodePoseFrame(in, key)
	if err != nil {
		t.Fatalf("EncodePoseFrame: %v", err)
	}
	if len(pkt) >= MaxUDPPacketBytes {
		t.Fatalf("packet too large: %d", len(pkt))
	}

	lookup := func(id string) ([]byte, bool) {
		if id == "hd_001" {
			return key, true
		}
		return nil, false
	}
	out, err := DecodePoseFrame(pkt, lookup)
	if err != nil {
		t.Fatalf("DecodePoseFrame: %v", err)
	}
	if out.DeviceID != in.DeviceID || out.StreamEpoch != in.StreamEpoch || out.Seq != in.Seq || out.TrackingMapID != in.TrackingMapID {
		t.Fatalf("round-trip mismatch: got %+v want %+v", out, in)
	}
	if math.Abs(out.PositionM.X-in.PositionM.X) > 1e-4 || math.Abs(out.HeadingDeg-in.HeadingDeg) > 1e-4 {
		t.Fatalf("float mismatch: got %+v want %+v", out, in)
	}

	// Tampered byte rejected.
	tampered := append([]byte(nil), pkt...)
	tampered[10] ^= 0xFF
	if _, err := DecodePoseFrame(tampered, lookup); !errors.Is(err, ErrPacketAuth) {
		t.Fatalf("expected ErrPacketAuth on tampered byte, got %v", err)
	}

	// Wrong key rejected.
	if _, err := DecodePoseFrame(pkt, func(string) ([]byte, bool) { return wrongKey, true }); !errors.Is(err, ErrPacketAuth) {
		t.Fatalf("expected ErrPacketAuth on wrong key, got %v", err)
	}

	// Unknown device rejected.
	if _, err := DecodePoseFrame(pkt, func(string) ([]byte, bool) { return nil, false }); !errors.Is(err, ErrPacketAuth) {
		t.Fatalf("expected ErrPacketAuth on unknown device, got %v", err)
	}
}

func TestWireProximityRoundTripAndAuthFailures(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	in := SafetyProximityFrame{
		DeviceID:      "hd_001",
		TrackingMapID: "map_hall_a",
		Seq:           7,
		TimestampMs:   99999,
		ProximityRisk: "warning",
		NearbyPeers: []NearbyPeerPose{
			{PeerDeviceID: "hd_002", PositionM: Position3M{X: 2.0, Y: 1.6, Z: -1.0}, PeerTrackingState: "ready"},
			{PeerDeviceID: "hd_003", PositionM: Position3M{X: 0.5, Y: 1.6, Z: -1.5}, PeerTrackingState: "stale"},
		},
	}
	pkt, err := EncodeProximityFrame(in, key)
	if err != nil {
		t.Fatalf("EncodeProximityFrame: %v", err)
	}
	if len(pkt) >= MaxUDPPacketBytes {
		t.Fatalf("packet too large: %d", len(pkt))
	}
	out, err := DecodeProximityFrame(pkt, key)
	if err != nil {
		t.Fatalf("DecodeProximityFrame: %v", err)
	}
	if len(out.NearbyPeers) != 2 || out.NearbyPeers[1].PeerTrackingState != "stale" || out.ProximityRisk != "warning" {
		t.Fatalf("round-trip mismatch: %+v", out)
	}
	tampered := append([]byte(nil), pkt...)
	tampered[len(tampered)-1] ^= 0x01
	if _, err := DecodeProximityFrame(tampered, key); !errors.Is(err, ErrPacketAuth) {
		t.Fatalf("expected ErrPacketAuth on tampered MAC, got %v", err)
	}
}

func TestBCP47LocaleValidationAndManifestHashCompat(t *testing.T) {
	base := sampleCartridge(t)
	// Without localized fields, omitting them must preserve hash identically.
	withEmpty := base
	withEmpty.SupportedLocales = nil
	withEmpty.LocalizedTitles = nil
	hEmpty, err := ComputeManifestHash(withEmpty)
	if err != nil || hEmpty != base.ManifestHash {
		t.Fatalf("expected unchanged hash without locale fields, got %s err=%v", hEmpty, err)
	}

	// Adding supportedLocales / localizedTitles changes canonical manifestHash and validates cleanly.
	loc := base
	loc.SupportedLocales = []string{"zh-CN", "en"}
	loc.LocalizedTitles = map[string]string{"zh-CN": "示例", "en": "Demo"}
	loc.ManifestHash, err = ComputeManifestHash(loc)
	if err != nil {
		t.Fatalf("ComputeManifestHash localized: %v", err)
	}
	if loc.ManifestHash == base.ManifestHash {
		t.Fatal("localized metadata must participate in manifestHash")
	}
	if err := ValidateCartridge(loc, 4096); err != nil {
		t.Fatalf("valid localized cartridge rejected: %v", err)
	}

	// Tampering localizedTitles breaks manifestHash verification.
	tampered := loc
	tampered.LocalizedTitles = map[string]string{"zh-CN": "篡改", "en": "Demo"}
	if err := ValidateCartridge(tampered, 4096); err == nil {
		t.Fatal("expected tampered localizedTitles to fail validation")
	}

	for _, bad := range []string{"zh_CN", "123", "en\n", "english", ""} {
		if IsLocale(bad) {
			t.Errorf("IsLocale(%q) unexpectedly returned true", bad)
		}
	}
	for _, good := range []string{"en", "zh-CN", "ja", "zh-Hans-CN"} {
		if !IsLocale(good) {
			t.Errorf("IsLocale(%q) unexpectedly returned false", good)
		}
	}

	// DeviceDesiredState forbids locale in idle / emergency_stop.
	for _, mode := range []string{"idle", "emergency_stop"} {
		d := DeviceDesiredState{
			DeviceID:   "hd_1",
			HostEpoch:  1,
			Generation: 1,
			Mode:       mode,
			Locale:     "en",
			UpdatedAt:  "2026-12-25T12:00:00Z",
		}
		if err := ValidateDeviceDesiredState(d); err == nil {
			t.Fatalf("desired mode %q with locale unexpectedly passed", mode)
		}
	}

	// Empty non-nil supportedLocales / localizedTitles rejected.
	emptyArr := loc
	emptyArr.SupportedLocales = []string{}
	if err := ValidateCartridge(emptyArr, 4096); err == nil {
		t.Fatal("empty non-nil supportedLocales unexpectedly passed")
	}
	emptyMap := loc
	emptyMap.LocalizedTitles = map[string]string{}
	if err := ValidateCartridge(emptyMap, 4096); err == nil {
		t.Fatal("empty non-nil localizedTitles unexpectedly passed")
	}

	// Duplicate preloadManifestHashes rejected.
	h := "sha256:" + strings.Repeat("a", 64)
	dupPreload := DeviceDesiredState{
		DeviceID: "hd_1", HostEpoch: 1, Generation: 1, Mode: "idle",
		PreloadManifestHashes: []string{h, h}, UpdatedAt: "2026-12-25T12:00:00Z",
	}
	if err := ValidateDeviceDesiredState(dupPreload); err == nil {
		t.Fatal("duplicate preloadManifestHashes unexpectedly passed")
	}

	// ClosureRecord duplicate grantIds, participatingDeviceIds, and invalid seatSwaps rejected.
	validClosure := ClosureRecord{
		RecordID: "rec_1", SessionID: "ses_1", GrantIDs: []string{"gr_1"}, ZoneID: "z1",
		ExperienceID: "exp_1", ReleaseID: "rel_1", ManifestHash: h,
		ParticipatingDeviceIDs: []string{"hd_1"}, Outcome: "completed",
		StartedAt: "2026-12-25T12:00:00Z", EndedAt: "2026-12-25T12:05:00Z",
	}
	dupGrant := validClosure
	dupGrant.GrantIDs = []string{"gr_1", "gr_1"}
	if err := ValidateClosureRecord(dupGrant); err == nil {
		t.Fatal("duplicate closure grantIds unexpectedly passed")
	}
	dupPart := validClosure
	dupPart.ParticipatingDeviceIDs = []string{"hd_1", "hd_1"}
	if err := ValidateClosureRecord(dupPart); err == nil {
		t.Fatal("duplicate closure participatingDeviceIds unexpectedly passed")
	}
	badSwap := validClosure
	badSwap.SeatSwaps = []SeatSwapAudit{{SeatIndex: 0, FromDeviceID: "hd_1", ToDeviceID: "hd_1", SwappedAt: "2026-12-25T12:01:00Z", Reason: "bad"}}
	if err := ValidateClosureRecord(badSwap); err == nil {
		t.Fatal("self-swap closure record unexpectedly passed")
	}
}
