package ledger

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chefzejia/spatialcue/internal/core"
)

func openTestLedger(t *testing.T) (*Ledger, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "venue.db")
	l, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l, path
}

func TestHostEpochGenerationAndLatchPersistAcrossReopen(t *testing.T) {
	l, path := openTestLedger(t)
	if l.HostEpoch() != 1 {
		t.Fatalf("expected epoch 1, got %d", l.HostEpoch())
	}
	fp := "sha256:" + strings.Repeat("a", 64)
	if _, err := l.EnrollHeadset(core.HeadsetRegistration{
		DeviceID:              "hd_1",
		HardwareProfile:       "xr_gen1",
		CredentialFingerprint: fp,
		Status:                "active",
	}); err != nil {
		t.Fatalf("EnrollHeadset: %v", err)
	}
	g, err := l.BumpDeviceGeneration("hd_1")
	if err != nil || g != 2 {
		t.Fatalf("BumpDeviceGeneration got %d err %v", g, err)
	}
	if err := l.UpsertSafetyLatch(core.SafetyLatch{
		LatchID: "lat_venue",
		Scope:   "venue",
		Active:  true,
		Reason:  "operator_estop",
	}); err != nil {
		t.Fatalf("UpsertSafetyLatch: %v", err)
	}
	gAfterLatch, err := l.GetDeviceGeneration("hd_1")
	if err != nil || gAfterLatch != 3 {
		t.Fatalf("expected generation 3 after venue latch, got %d err %v", gAfterLatch, err)
	}
	_ = l.Close()

	l2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer l2.Close()
	if l2.HostEpoch() != 2 {
		t.Fatalf("expected epoch 2 on reopen, got %d", l2.HostEpoch())
	}
	g2, err := l2.GetDeviceGeneration("hd_1")
	if err != nil || g2 != 3 {
		t.Fatalf("expected persisted generation 3, got %d err %v", g2, err)
	}
	latches, err := l2.ListSafetyLatches()
	if err != nil || len(latches) != 1 || !latches[0].Active {
		t.Fatalf("expected persisted active latch, got %+v err %v", latches, err)
	}
}

func TestGrantsSessionsSwapClosureAndTriggers(t *testing.T) {
	l, _ := openTestLedger(t)
	h := "sha256:" + strings.Repeat("c", 64)
	exp := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)

	g1, created, err := l.IssueGrant(core.AccessGrant{
		GrantID:          "gr_1",
		Issuer:           "pos_a",
		ExperienceID:     "exp_1",
		SeatCount:        1,
		ExternalOrderRef: "ORD-1",
		ExpiresAt:        exp,
	})
	if err != nil || !created {
		t.Fatalf("IssueGrant g1: created=%v err=%v", created, err)
	}
	// Idempotent replay with same (issuer, externalOrderRef).
	g1Dup, created2, err := l.IssueGrant(core.AccessGrant{
		GrantID:          "gr_1_dup",
		Issuer:           "pos_a",
		ExperienceID:     "exp_1",
		SeatCount:        1,
		ExternalOrderRef: "ORD-1",
		ExpiresAt:        exp,
	})
	if err != nil || created2 || g1Dup.GrantID != g1.GrantID {
		t.Fatalf("expected idempotent hit %s, got %s created=%v err=%v", g1.GrantID, g1Dup.GrantID, created2, err)
	}
	_, _, err = l.IssueGrant(core.AccessGrant{
		GrantID:          "gr_2",
		Issuer:           "pos_a",
		ExperienceID:     "exp_1",
		SeatCount:        1,
		ExternalOrderRef: "ORD-2",
		ExpiresAt:        exp,
	})
	if err != nil {
		t.Fatalf("IssueGrant g2: %v", err)
	}

	// Pre-launch reserve & abort releases grants back to issued.
	sesAbort, err := l.ReserveAndCreateSession(SessionCreateRequest{
		SessionID:    "ses_abort",
		GrantIDs:     []string{"gr_1", "gr_2"},
		ZoneID:       "z1",
		ExperienceID: "exp_1",
		ReleaseID:    "rel_1",
		ManifestHash: h,
		Seats:        []core.SeatAssignment{{SeatIndex: 0, DeviceID: "hd_1"}, {SeatIndex: 1, DeviceID: "hd_2"}},
	})
	if err != nil {
		t.Fatalf("ReserveAndCreateSession abort case: %v", err)
	}
	if sesAbort.Status != "staging" {
		t.Fatalf("expected staging, got %s", sesAbort.Status)
	}
	gotG1, _ := l.GetGrant("gr_1")
	if gotG1.Status != "reserved" {
		t.Fatalf("expected reserved, got %s", gotG1.Status)
	}
	if _, err := l.AbortPrelaunchSession("ses_abort"); err != nil {
		t.Fatalf("AbortPrelaunchSession: %v", err)
	}
	gotG1, _ = l.GetGrant("gr_1")
	if gotG1.Status != "issued" {
		t.Fatalf("expected released back to issued, got %s", gotG1.Status)
	}

	// Real session: start -> hot swap hd_2 -> hd_88 -> close.
	if _, err := l.ReserveAndCreateSession(SessionCreateRequest{
		SessionID:    "ses_run",
		GrantIDs:     []string{"gr_1", "gr_2"},
		ZoneID:       "z1",
		ExperienceID: "exp_1",
		ReleaseID:    "rel_1",
		ManifestHash: h,
		Seats:        []core.SeatAssignment{{SeatIndex: 0, DeviceID: "hd_1"}, {SeatIndex: 1, DeviceID: "hd_2"}},
	}); err != nil {
		t.Fatalf("ReserveAndCreateSession run case: %v", err)
	}
	if _, err := l.StartSession("ses_run"); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	gotG1, _ = l.GetGrant("gr_1")
	if gotG1.Status != "redeemed" {
		t.Fatalf("expected redeemed, got %s", gotG1.Status)
	}
	if _, err := l.AbortPrelaunchSession("ses_run"); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict aborting running session, got %v", err)
	}
	if _, err := l.HotSwapSeat("ses_run", 1, "hd_2", "hd_88", "low_battery"); err != nil {
		t.Fatalf("HotSwapSeat: %v", err)
	}
	rec, err := l.CloseSession("ses_run", "rec_1", "completed", "", nil)
	if err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	wantPart := []string{"hd_1", "hd_2", "hd_88"}
	if !reflect.DeepEqual(rec.ParticipatingDeviceIDs, wantPart) {
		t.Fatalf("participants got %v want %v", rec.ParticipatingDeviceIDs, wantPart)
	}
	if len(rec.SeatSwaps) != 1 || rec.SeatSwaps[0].ToDeviceID != "hd_88" {
		t.Fatalf("unexpected seatSwaps: %+v", rec.SeatSwaps)
	}

	// SQLite triggers MUST reject UPDATE and DELETE on closure_ledger.
	if _, err := l.db.Exec(`UPDATE closure_ledger SET ended_at = '2099-01-01T00:00:00Z' WHERE record_id = 'rec_1'`); err == nil {
		t.Fatal("closure_ledger UPDATE unexpectedly succeeded")
	}
	if _, err := l.db.Exec(`DELETE FROM closure_ledger WHERE record_id = 'rec_1'`); err == nil {
		t.Fatal("closure_ledger DELETE unexpectedly succeeded")
	}
}

func TestCloseSessionWriteFailureTripsCircuitBreaker(t *testing.T) {
	l, _ := openTestLedger(t)
	h := "sha256:" + strings.Repeat("d", 64)
	exp := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)

	if _, _, err := l.IssueGrant(core.AccessGrant{
		GrantID: "gr_cb", Issuer: "pos", ExperienceID: "exp_1", SeatCount: 1, ExpiresAt: exp,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.ReserveAndCreateSession(SessionCreateRequest{
		SessionID: "ses_cb", GrantIDs: []string{"gr_cb"}, ZoneID: "z1",
		ExperienceID: "exp_1", ReleaseID: "rel_1", ManifestHash: h,
		Seats: []core.SeatAssignment{{SeatIndex: 0, DeviceID: "hd_1"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.StartSession("ses_cb"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.MarkSessionEnding("ses_cb"); err != nil {
		t.Fatal(err)
	}
	// Simulate storage write failure via SQLite query_only pragma.
	if _, err := l.db.Exec(`PRAGMA query_only=ON;`); err != nil {
		t.Fatal(err)
	}
	if _, err := l.CloseSession("ses_cb", "rec_cb", "completed", "", nil); !errors.Is(err, ErrLedgerCircuitOpen) {
		t.Fatalf("expected ErrLedgerCircuitOpen, got %v", err)
	}
	open, _ := l.CircuitStatus()
	if !open {
		t.Fatal("expected circuit breaker to be open")
	}
	s, err := l.GetSession("ses_cb")
	if err != nil || s.Status != "ending" {
		t.Fatalf("expected session stuck in ending, got %+v err %v", s, err)
	}
	// Circuit breaker must block subsequent grants and sessions.
	if _, _, err := l.IssueGrant(core.AccessGrant{
		GrantID: "gr_blocked", Issuer: "pos", ExperienceID: "exp_1", SeatCount: 1, ExpiresAt: exp,
	}); !errors.Is(err, ErrLedgerCircuitOpen) {
		t.Fatalf("expected ErrLedgerCircuitOpen on IssueGrant, got %v", err)
	}
	if _, err := l.ReserveAndCreateSession(SessionCreateRequest{
		SessionID: "ses_blocked", GrantIDs: []string{"gr_cb"}, ZoneID: "z1",
		ExperienceID: "exp_1", ReleaseID: "rel_1", ManifestHash: h,
		Seats: []core.SeatAssignment{{SeatIndex: 0, DeviceID: "hd_2"}},
	}); !errors.Is(err, ErrLedgerCircuitOpen) {
		t.Fatalf("expected ErrLedgerCircuitOpen on ReserveAndCreateSession, got %v", err)
	}
}

func TestSessionAndSeatLocalePersistenceAcrossHotSwap(t *testing.T) {
	l, _ := openTestLedger(t)
	h := "sha256:" + strings.Repeat("e", 64)
	exp := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)

	if _, _, err := l.IssueGrant(core.AccessGrant{
		GrantID: "gr_loc", Issuer: "pos", ExperienceID: "exp_1", SeatCount: 2, ExpiresAt: exp,
	}); err != nil {
		t.Fatal(err)
	}
	ses, err := l.ReserveAndCreateSession(SessionCreateRequest{
		SessionID: "ses_loc", GrantIDs: []string{"gr_loc"}, ZoneID: "z1",
		ExperienceID: "exp_1", ReleaseID: "rel_1", ManifestHash: h,
		Locale: "en",
		Seats: []core.SeatAssignment{
			{SeatIndex: 0, DeviceID: "hd_1", Locale: "zh-CN"},
			{SeatIndex: 1, DeviceID: "hd_2"},
		},
	})
	if err != nil {
		t.Fatalf("ReserveAndCreateSession locale: %v", err)
	}
	if ses.Locale != "en" || ses.Seats[0].Locale != "zh-CN" || ses.Seats[1].Locale != "" {
		t.Fatalf("unexpected created locales: %+v", ses)
	}
	if _, err := l.StartSession("ses_loc"); err != nil {
		t.Fatal(err)
	}
	swapped, err := l.HotSwapSeat("ses_loc", 0, "hd_1", "hd_99", "swap")
	if err != nil {
		t.Fatal(err)
	}
	if swapped.Seats[0].DeviceID != "hd_99" || swapped.Seats[0].Locale != "zh-CN" || swapped.Locale != "en" {
		t.Fatalf("hot-swap lost locale: %+v", swapped)
	}
}
