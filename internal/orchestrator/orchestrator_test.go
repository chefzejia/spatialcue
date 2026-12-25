package orchestrator

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chefzejia/spatialcue/internal/core"
	"github.com/chefzejia/spatialcue/internal/ledger"
	"github.com/chefzejia/spatialcue/internal/rtplane"
)

func setupTestOrch(t *testing.T) (*Orchestrator, *ledger.Ledger, *rtplane.SafetyServer, *rtplane.RoomManager, *time.Time) {
	t.Helper()
	l, err := ledger.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	srv, err := rtplane.NewSafetyServer("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	rm := rtplane.NewRoomManager()
	o, err := New(l, srv, rm, 5*time.Second, 30000)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	o.SetClock(func() time.Time { return clock })
	rm.SetClock(func() time.Time { return clock })
	return o, l, srv, rm, &clock
}

func TestOrchestratorFailClosedRenewalCompletionAndRevoke(t *testing.T) {
	o, l, _, _, clock := setupTestOrch(t)

	if err := l.UpsertZone(core.SpaceZone{
		ZoneID: "z_hall", Label: "Hall", WidthM: 10, DepthM: 10,
		AnchorCapability: "shared_venue_origin", TrackingMapID: "map_1", MaxConcurrentHeadsets: 4,
	}); err != nil {
		t.Fatal(err)
	}
	c := core.ExperienceCartridge{
		ExperienceID: "exp_1", ReleaseID: "rel_1", Title: "Demo",
		Runtime: core.RuntimeTarget{RuntimeKind: "rt", RuntimeVersion: "abi-1"},
		Entrypoint: "main.pck", InteractionModel: "interactive", NominalDurationSeconds: 180,
		SpaceRequirement: core.SpaceRequirement{MinWidthM: 2, MinDepthM: 2, AnchorRequirement: "shared_venue_origin", MinPlayers: 1, MaxPlayers: 2},
		Assets: []core.ContentBlob{{Path: "main.pck", SHA256: "sha256:" + strings.Repeat("a", 64), Bytes: 10}},
	}
	mh, _ := core.ComputeManifestHash(c)
	c.ManifestHash = mh
	if err := l.RegisterCartridge(c, 1024); err != nil {
		t.Fatal(err)
	}

	fp1 := "sha256:" + strings.Repeat("1", 64)
	fp2 := "sha256:" + strings.Repeat("2", 64)
	if _, err := o.EnrollHeadset(core.HeadsetRegistration{DeviceID: "hd_1", HardwareProfile: "gen1", CredentialFingerprint: fp1}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.EnrollHeadset(core.HeadsetRegistration{DeviceID: "hd_2", HardwareProfile: "gen1", CredentialFingerprint: fp2}); err != nil {
		t.Fatal(err)
	}
	exp := clock.Add(time.Hour).Format(time.RFC3339)
	if _, _, err := l.IssueGrant(core.AccessGrant{GrantID: "gr_1", Issuer: "pos", ExperienceID: "exp_1", SeatCount: 2, ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}

	// Launch fails when telemetry is missing.
	req := ledger.SessionCreateRequest{
		SessionID: "ses_1", GrantIDs: []string{"gr_1"}, ZoneID: "z_hall", ManifestHash: mh,
		Seats: []core.SeatAssignment{{SeatIndex: 0, DeviceID: "hd_1"}},
	}
	if _, err := o.LaunchSession(req); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("expected ErrPrecondition without telemetry, got %v", err)
	}

	// Fresh telemetry with ready tracking allows launch.
	tel := core.DeviceTelemetry{
		DeviceID: "hd_1", BootID: "b1", UptimeMs: 1000,
		InstalledRuntimes: []core.InstalledRuntime{{RuntimeKind: "rt", RuntimeVersion: "abi-1"}},
		BatteryPercent: 90, FreeStorageBytes: 1000000, TrackingMapID: "map_1",
		TrackingHealth: "ready", NetworkHealth: "ok", CachedManifestHashes: []string{mh},
	}
	if err := o.RecordTelemetry(tel); err != nil {
		t.Fatal(err)
	}
	// Stale telemetry rejected!
	*clock = clock.Add(6 * time.Second)
	if _, err := o.LaunchSession(req); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("expected ErrPrecondition with stale telemetry, got %v", err)
	}
	// Refresh telemetry and launch.
	if err := o.RecordTelemetry(tel); err != nil {
		t.Fatal(err)
	}
	if _, err := o.LaunchSession(req); err != nil {
		t.Fatalf("LaunchSession failed: %v", err)
	}

	dStage, err := o.DesiredStateFor("hd_1")
	if err != nil || dStage.Mode != "stage" || dStage.LeaseDurationMs == nil {
		t.Fatalf("expected stage desired state with lease, got %+v err %v", dStage, err)
	}

	// Renewal must NOT increment generation.
	ren, ok, err := o.RenewalFor("hd_1")
	if err != nil || !ok || ren.Generation != dStage.Generation || ren.HostEpoch != dStage.HostEpoch {
		t.Fatalf("unexpected renewal: %+v ok=%v err=%v", ren, ok, err)
	}

	// Device reports ready -> auto-transitions session to running!
	if err := o.HandleObserved(core.DeviceObservedState{
		DeviceID: "hd_1", BootID: "b1", UptimeMs: 2000,
		AppliedHostEpoch: dStage.HostEpoch, AppliedGeneration: dStage.Generation,
		Mode: "ready", ActiveSessionID: "ses_1", ActiveManifestHash: mh,
	}); err != nil {
		t.Fatal(err)
	}
	sRun, _ := l.GetSession("ses_1")
	if sRun.Status != "running" {
		t.Fatalf("expected auto-start to running, got %s", sRun.Status)
	}
	dRun, _ := o.DesiredStateFor("hd_1")
	if len(dRun.PreloadManifestHashes) != 0 || dRun.Mode != "running" {
		t.Fatalf("running desired must omit preloadManifestHashes: %+v", dRun)
	}

	// Device reports completed -> auto-closes session and writes ClosureRecord.
	if err := o.HandleObserved(core.DeviceObservedState{
		DeviceID: "hd_1", BootID: "b1", UptimeMs: 182000,
		AppliedHostEpoch: dRun.HostEpoch, AppliedGeneration: dRun.Generation,
		Mode: "completed", CompletedSessionID: "ses_1",
	}); err != nil {
		t.Fatal(err)
	}
	sClosed, _ := l.GetSession("ses_1")
	if sClosed.Status != "closed" {
		t.Fatalf("expected auto-closed session, got %s", sClosed.Status)
	}
	closures, _ := l.ListClosures()
	if len(closures) != 1 || closures[0].Outcome != "completed" {
		t.Fatalf("unexpected closures: %+v", closures)
	}

	// Venue SafetyLatch overrides idle desired state -> emergency_stop without lease.
	if _, err := l.UpsertSafetyLatch(core.SafetyLatch{
		LatchID: "lat_v", Scope: "venue", Active: true, Reason: "estop",
	}); err != nil {
		t.Fatal(err)
	}
	dStop, _ := o.DesiredStateFor("hd_1")
	if dStop.Mode != "emergency_stop" || dStop.LeaseDurationMs != nil {
		t.Fatalf("expected emergency_stop without lease, got %+v", dStop)
	}

	// Revoke hd_2 -> VerifyDeviceCredential immediately returns false.
	if !o.VerifyDeviceCredential("hd_2", fp2) {
		t.Fatal("hd_2 should verify while active")
	}
	if _, err := o.RevokeHeadset("hd_2"); err != nil {
		t.Fatal(err)
	}
	if o.VerifyDeviceCredential("hd_2", fp2) {
		t.Fatal("revoked hd_2 must fail credential check immediately")
	}

	// Verify local_stage cartridge can launch inside a shared_venue_origin hall.
	localCart := core.ExperienceCartridge{
		ExperienceID: "exp_local", ReleaseID: "rel_local", Title: "Local Demo",
		Runtime: core.RuntimeTarget{RuntimeKind: "rt", RuntimeVersion: "abi-1"},
		Entrypoint: "main.pck", InteractionModel: "interactive", NominalDurationSeconds: 60,
		SpaceRequirement: core.SpaceRequirement{MinWidthM: 2, MinDepthM: 2, AnchorRequirement: "local_stage", MinPlayers: 1, MaxPlayers: 1},
		Assets: []core.ContentBlob{{Path: "main.pck", SHA256: "sha256:" + strings.Repeat("b", 64), Bytes: 10}},
	}
	localCart.ManifestHash, _ = core.ComputeManifestHash(localCart)
	if err := l.RegisterCartridge(localCart, 1024); err != nil {
		t.Fatal(err)
	}
	if _, err := l.UpsertSafetyLatch(core.SafetyLatch{LatchID: "lat_v", Scope: "venue", Active: false, Reason: "clear"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.IssueGrant(core.AccessGrant{GrantID: "gr_local", Issuer: "pos", ExperienceID: "exp_local", SeatCount: 1, ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	if err := o.RecordTelemetry(tel); err != nil {
		t.Fatal(err)
	}
	if _, err := o.LaunchSession(ledger.SessionCreateRequest{
		SessionID: "ses_local_in_shared", GrantIDs: []string{"gr_local"}, ZoneID: "z_hall",
		ManifestHash: localCart.ManifestHash, Seats: []core.SeatAssignment{{SeatIndex: 0, DeviceID: "hd_1"}},
	}); err != nil {
		t.Fatalf("expected local_stage cartridge allowed in shared_venue_origin hall, got %v", err)
	}
	ov, err := o.BuildOverview()
	if err != nil || ov.LivePoses == nil {
		t.Fatalf("expected non-nil livePoses in overview, err=%v", err)
	}
}

func TestDesiredStateLocaleInheritanceAndClear(t *testing.T) {
	o, l, _, _, clock := setupTestOrch(t)
	if err := l.UpsertZone(core.SpaceZone{
		ZoneID: "z_hall", Label: "Hall", WidthM: 10, DepthM: 10,
		AnchorCapability: "shared_venue_origin", TrackingMapID: "map_1", MaxConcurrentHeadsets: 4,
	}); err != nil {
		t.Fatal(err)
	}
	c := core.ExperienceCartridge{
		ExperienceID: "exp_l", ReleaseID: "rel_l", Title: "Demo",
		SupportedLocales: []string{"zh-CN", "en"},
		LocalizedTitles:  map[string]string{"zh-CN": "示例", "en": "Demo"},
		Runtime:          core.RuntimeTarget{RuntimeKind: "rt", RuntimeVersion: "abi-1"},
		Entrypoint:       "main.pck", InteractionModel: "interactive", NominalDurationSeconds: 180,
		SpaceRequirement: core.SpaceRequirement{MinWidthM: 2, MinDepthM: 2, AnchorRequirement: "shared_venue_origin", MinPlayers: 1, MaxPlayers: 2},
		Assets:           []core.ContentBlob{{Path: "main.pck", SHA256: "sha256:" + strings.Repeat("a", 64), Bytes: 10}},
	}
	c.ManifestHash, _ = core.ComputeManifestHash(c)
	if err := l.RegisterCartridge(c, 1024); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"hd_1", "1"}, {"hd_2", "2"}} {
		if _, err := o.EnrollHeadset(core.HeadsetRegistration{
			DeviceID: pair[0], HardwareProfile: "gen1", CredentialFingerprint: "sha256:" + strings.Repeat(pair[1], 64),
		}); err != nil {
			t.Fatal(err)
		}
		if err := o.RecordTelemetry(core.DeviceTelemetry{
			DeviceID: pair[0], BootID: "b1", UptimeMs: 1000,
			InstalledRuntimes: []core.InstalledRuntime{{RuntimeKind: "rt", RuntimeVersion: "abi-1"}},
			BatteryPercent: 90, FreeStorageBytes: 1000000, TrackingMapID: "map_1",
			TrackingHealth: "ready", NetworkHealth: "ok", CachedManifestHashes: []string{c.ManifestHash},
		}); err != nil {
			t.Fatal(err)
		}
	}
	exp := clock.Add(time.Hour).Format(time.RFC3339)
	if _, _, err := l.IssueGrant(core.AccessGrant{GrantID: "gr_l", Issuer: "pos", ExperienceID: "exp_l", SeatCount: 2, ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.LaunchSession(ledger.SessionCreateRequest{
		SessionID: "ses_l", GrantIDs: []string{"gr_l"}, ZoneID: "z_hall", ManifestHash: c.ManifestHash,
		Locale: "en",
		Seats: []core.SeatAssignment{
			{SeatIndex: 0, DeviceID: "hd_1", Locale: "zh-CN"},
			{SeatIndex: 1, DeviceID: "hd_2"},
		},
	}); err != nil {
		t.Fatalf("LaunchSession locale: %v", err)
	}
	d1, err := o.DesiredStateFor("hd_1")
	if err != nil || d1.Locale != "zh-CN" {
		t.Fatalf("seat 0 override failed: %+v err=%v", d1, err)
	}
	d2, err := o.DesiredStateFor("hd_2")
	if err != nil || d2.Locale != "en" {
		t.Fatalf("seat 1 inheritance failed: %+v err=%v", d2, err)
	}
	if _, err := l.UpsertSafetyLatch(core.SafetyLatch{LatchID: "lat_l", Scope: "venue", Active: true, Reason: "estop"}); err != nil {
		t.Fatal(err)
	}
	dStop, _ := o.DesiredStateFor("hd_1")
	if dStop.Mode != "emergency_stop" || dStop.Locale != "" {
		t.Fatalf("emergency_stop must clear desired locale: %+v", dStop)
	}
}

func TestHardenedOrchestratorGatesAndRoomAuth(t *testing.T) {
	o, l, _, _, clock := setupTestOrch(t)
	if err := l.UpsertZone(core.SpaceZone{
		ZoneID: "z_h", Label: "Hall", WidthM: 10, DepthM: 10,
		AnchorCapability: "shared_venue_origin", TrackingMapID: "map_1", MaxConcurrentHeadsets: 4,
	}); err != nil {
		t.Fatal(err)
	}
	c := core.ExperienceCartridge{
		ExperienceID: "exp_a", ReleaseID: "rel_1", Title: "A",
		Runtime: core.RuntimeTarget{RuntimeKind: "rt", RuntimeVersion: "abi-1"},
		Entrypoint: "main.pck", InteractionModel: "interactive", NominalDurationSeconds: 60,
		SpaceRequirement: core.SpaceRequirement{MinWidthM: 2, MinDepthM: 2, AnchorRequirement: "shared_venue_origin", MinPlayers: 1, MaxPlayers: 2},
		Assets: []core.ContentBlob{{Path: "main.pck", SHA256: "sha256:" + strings.Repeat("a", 64), Bytes: 10}},
	}
	c.ManifestHash, _ = core.ComputeManifestHash(c)
	if err := l.RegisterCartridge(c, 1024); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"hd_1", "1"}, {"hd_2", "2"}, {"hd_3", "3"}} {
		if _, err := o.EnrollHeadset(core.HeadsetRegistration{
			DeviceID: pair[0], HardwareProfile: "gen1", CredentialFingerprint: "sha256:" + strings.Repeat(pair[1], 64),
		}); err != nil {
			t.Fatal(err)
		}
	}
	tel1 := core.DeviceTelemetry{
		DeviceID: "hd_1", BootID: "b1", UptimeMs: 100,
		InstalledRuntimes: []core.InstalledRuntime{{RuntimeKind: "rt", RuntimeVersion: "abi-1"}},
		BatteryPercent: 90, FreeStorageBytes: 1000000, TrackingMapID: "map_1",
		TrackingHealth: "ready", NetworkHealth: "ok", CachedManifestHashes: []string{c.ManifestHash},
	}
	if err := o.RecordTelemetry(tel1); err != nil {
		t.Fatal(err)
	}
	exp := clock.Add(time.Hour).Format(time.RFC3339)
	if _, _, err := l.IssueGrant(core.AccessGrant{GrantID: "gr_a", Issuer: "pos", ExperienceID: "exp_a", SeatCount: 1, ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	// Mismatched experienceId rejected.
	if _, err := o.LaunchSession(ledger.SessionCreateRequest{
		SessionID: "ses_bad_exp", GrantIDs: []string{"gr_a"}, ZoneID: "z_h",
		ExperienceID: "exp_other", ManifestHash: c.ManifestHash,
		Seats: []core.SeatAssignment{{SeatIndex: 0, DeviceID: "hd_1"}},
	}); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("expected ErrPrecondition on mismatched experienceId, got %v", err)
	}
	if _, err := o.LaunchSession(ledger.SessionCreateRequest{
		SessionID: "ses_gate", GrantIDs: []string{"gr_a"}, ZoneID: "z_h", ManifestHash: c.ManifestHash,
		Seats: []core.SeatAssignment{{SeatIndex: 0, DeviceID: "hd_1"}},
	}); err != nil {
		t.Fatal(err)
	}
	// HotSwapSeat rejects unready hd_2 (no telemetry).
	if _, err := o.HotSwapSeat("ses_gate", 0, "hd_1", "hd_2", "swap"); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("expected ErrPrecondition swapping unready device, got %v", err)
	}
	// AuthorizeSessionRoom denies non-seated device and write while staging.
	if _, err := o.AuthorizeSessionRoom("ses_gate", "hd_3", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for non-seated device, got %v", err)
	}
	if _, err := o.AuthorizeSessionRoom("ses_gate", "hd_1", true); !errors.Is(err, ledger.ErrConflict) {
		t.Fatalf("expected ErrConflict for write during staging, got %v", err)
	}
	// StartSession rejects when safety latch is active or telemetry is stale.
	if _, err := l.UpsertSafetyLatch(core.SafetyLatch{LatchID: "lat_g", Scope: "venue", Active: true, Reason: "estop"}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.StartSession("ses_gate"); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("expected ErrPrecondition starting under active latch, got %v", err)
	}
	if _, err := l.UpsertSafetyLatch(core.SafetyLatch{LatchID: "lat_g", Scope: "venue", Active: false, Reason: "clear"}); err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(6 * time.Second)
	if _, err := o.StartSession("ses_gate"); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("expected ErrPrecondition starting with stale telemetry, got %v", err)
	}
	if err := o.RecordTelemetry(tel1); err != nil {
		t.Fatal(err)
	}
	if _, err := o.StartSession("ses_gate"); err != nil {
		t.Fatalf("StartSession failed after recovery: %v", err)
	}
	if _, err := o.PauseSession("ses_gate"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.UpsertSafetyLatch(core.SafetyLatch{LatchID: "lat_g", Scope: "zone", TargetID: "z_h", Active: true, Reason: "zone_stop"}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.ResumeSession("ses_gate"); !errors.Is(err, ErrPrecondition) {
		t.Fatalf("expected ErrPrecondition resuming under zone latch, got %v", err)
	}
	if _, err := l.UpsertSafetyLatch(core.SafetyLatch{LatchID: "lat_g", Scope: "zone", TargetID: "z_h", Active: false, Reason: "clear"}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.ResumeSession("ses_gate"); err != nil {
		t.Fatalf("ResumeSession failed after clear: %v", err)
	}
	if seatIdx, err := o.AuthorizeSessionRoom("ses_gate", "hd_1", true); err != nil || seatIdx != 0 {
		t.Fatalf("expected authorized seat 0, got seat=%d err=%v", seatIdx, err)
	}
}
