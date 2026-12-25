package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chefzejia/spatialcue/internal/core"
	"github.com/chefzejia/spatialcue/internal/ledger"
	"github.com/chefzejia/spatialcue/internal/orchestrator"
	"github.com/chefzejia/spatialcue/internal/rtplane"
)

func setupTestAPI(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()
	tmp := t.TempDir()
	casDir := filepath.Join(tmp, "cas")
	blobBytes := []byte("0123456789abcdef-cas-blob-payload")
	sum := sha256.Sum256(blobBytes)
	blobHex := hex.EncodeToString(sum[:])
	blobDir := filepath.Join(casDir, "blobs", "sha256")
	if err := os.MkdirAll(blobDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blobDir, blobHex), blobBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	l, err := ledger.Open(filepath.Join(tmp, "venue.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	safety, err := rtplane.NewSafetyServer("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = safety.Close() })
	rooms := rtplane.NewRoomManager()
	orch, err := orchestrator.New(l, safety, rooms, 10*time.Second, 30000)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(Config{
		OperatorToken:     "secret-op-token",
		CASDir:            casDir,
		MaxPackageBytes:   1 << 20,
		MaxCASConcurrency: 2,
		Ledger:            l,
		Orchestrator:      orch,
		Rooms:             rooms,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return ts, blobHex, "secret-op-token"
}

func TestServerRefusesEmptyOperatorToken(t *testing.T) {
	if _, err := NewServer(Config{}); err == nil {
		t.Fatal("expected NewServer to fail closed without operator token")
	}
}

func TestAPIEndToEndAuthCASRangeAndRoom(t *testing.T) {
	ts, blobHex, opTok := setupTestAPI(t)

	doJSON := func(method, path string, body any, headers map[string]string) *http.Response {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return res
	}

	opHdr := map[string]string{"X-Operator-Token": opTok}

	// Unauthenticated overview fails closed (401).
	res := doJSON("GET", "/api/v1/overview", nil, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauth overview, got %d", res.StatusCode)
	}

	// Embedded offline Web Ops UI serves cleanly without external CDNs.
	res = doJSON("GET", "/", nil, nil)
	htmlBytes, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(htmlBytes), "SpatialCue Edge Host") || strings.Contains(string(htmlBytes), "https://") {
		t.Fatalf("unexpected index html status=%d len=%d", res.StatusCode, len(htmlBytes))
	}

	// Setup zone, cartridge, headset, grant.
	res = doJSON("POST", "/api/v1/zones", core.SpaceZone{
		ZoneID: "z1", Label: "Bay 1", WidthM: 4, DepthM: 4, AnchorCapability: "local_stage", MaxConcurrentHeadsets: 2,
	}, opHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("upsert zone status=%d", res.StatusCode)
	}

	cart := core.ExperienceCartridge{
		ExperienceID: "exp1", ReleaseID: "rel1", Title: "Demo",
		Runtime: core.RuntimeTarget{RuntimeKind: "rt", RuntimeVersion: "abi-1"},
		Entrypoint: "main.pck", InteractionModel: "interactive", NominalDurationSeconds: 120,
		SpaceRequirement: core.SpaceRequirement{MinWidthM: 2, MinDepthM: 2, AnchorRequirement: "local_stage", MinPlayers: 1, MaxPlayers: 2},
		Assets: []core.ContentBlob{{Path: "main.pck", SHA256: "sha256:" + blobHex, Bytes: 33}},
	}
	cart.ManifestHash, _ = core.ComputeManifestHash(cart)
	res = doJSON("POST", "/api/v1/cartridges/register", cart, opHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("register cartridge status=%d", res.StatusCode)
	}

	fp := "sha256:" + strings.Repeat("f", 64)
	res = doJSON("POST", "/api/v1/headsets/enroll", core.HeadsetRegistration{
		DeviceID: "hd1", HardwareProfile: "gen1", CredentialFingerprint: fp,
	}, opHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("enroll headset status=%d", res.StatusCode)
	}

	devHdr := map[string]string{"X-Device-Id": "hd1", "X-Device-Fingerprint": fp}

	// Cartridge manifest endpoint: unauthenticated 401, active device 200 (full and raw hex).
	res = doJSON("GET", "/api/v1/cartridges/"+cart.ManifestHash, nil, nil)
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauth cartridge get, got %d", res.StatusCode)
	}
	rawCartHex := strings.TrimPrefix(cart.ManifestHash, "sha256:")
	for _, id := range []string{cart.ManifestHash, rawCartHex} {
		res = doJSON("GET", "/api/v1/cartridges/"+id, nil, devHdr)
		var got core.ExperienceCartridge
		err := json.NewDecoder(res.Body).Decode(&got)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || err != nil || got.ManifestHash != cart.ManifestHash {
			t.Fatalf("device get cartridge %s failed: status=%d err=%v got=%+v", id, res.StatusCode, err, got)
		}
	}

	// CAS Range request returns 206 Partial Content.
	req, _ := http.NewRequest("GET", ts.URL+"/cas/sha256/"+blobHex, nil)
	req.Header.Set("X-Device-Id", "hd1")
	req.Header.Set("X-Device-Fingerprint", fp)
	req.Header.Set("Range", "bytes=0-9")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	partial, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusPartialContent || string(partial) != "0123456789" {
		t.Fatalf("expected 206 '0123456789', got %d %q", res.StatusCode, string(partial))
	}

	// Invalid CAS digest rejected cleanly.
	res = doJSON("GET", "/cas/sha256/not-a-digest", nil, devHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 bad cas digest, got %d", res.StatusCode)
	}

	// Telemetry -> Grant -> Launch -> Room CAS/KV -> Close.
	res = doJSON("POST", "/api/v1/device/telemetry", core.DeviceTelemetry{
		DeviceID: "hd1", BootID: "b1", UptimeMs: 100,
		InstalledRuntimes: []core.InstalledRuntime{{RuntimeKind: "rt", RuntimeVersion: "abi-1"}},
		BatteryPercent: 90, FreeStorageBytes: 1000000, TrackingHealth: "ready", NetworkHealth: "ok", CachedManifestHashes: []string{cart.ManifestHash},
	}, devHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("telemetry status=%d", res.StatusCode)
	}

	res = doJSON("POST", "/api/v1/grants", map[string]any{
		"grantId": "gr1", "issuer": "pos", "experienceId": "exp1", "seatCount": 1,
	}, opHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("grant status=%d", res.StatusCode)
	}

	res = doJSON("POST", "/api/v1/sessions", map[string]any{
		"sessionId": "ses1", "grantIds": []string{"gr1"}, "zoneId": "z1", "manifestHash": cart.ManifestHash,
		"seats": []core.SeatAssignment{{SeatIndex: 0, DeviceID: "hd1"}},
	}, opHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("launch status=%d", res.StatusCode)
	}

	res = doJSON("POST", "/api/v1/sessions/ses1/start", nil, opHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("start status=%d", res.StatusCode)
	}

	res = doJSON("POST", "/api/v1/sessions/ses1/room/cas", map[string]any{"entityId": "orb", "expectedVersion": 0, "seatIndex": 0}, devHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("room cas status=%d", res.StatusCode)
	}

	// Revoke hd1 -> device endpoints immediately return 401!
	res = doJSON("POST", "/api/v1/headsets/hd1/revoke", nil, opHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("revoke status=%d", res.StatusCode)
	}
	res = doJSON("GET", "/api/v1/device/desired", nil, devHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after revoke, got %d", res.StatusCode)
	}
	res = doJSON("GET", "/api/v1/cartridges/"+cart.ManifestHash, nil, devHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 cartridge get after revoke, got %d", res.StatusCode)
	}

	// Close session and confirm overview returns closure record.
	res = doJSON("POST", "/api/v1/sessions/ses1/close", map[string]any{"outcome": "completed"}, opHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("close status=%d", res.StatusCode)
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r2 := doJSON("GET", "/api/v1/overview", nil, opHdr)
		defer r2.Body.Close()
		var ov orchestrator.Overview
		if err := json.NewDecoder(r2.Body).Decode(&ov); err != nil {
			t.Errorf("decode overview: %v", err)
			return
		}
		if len(ov.Closures) != 1 || ov.Closures[0].SessionID != "ses1" {
			t.Errorf("expected 1 closure for ses1, got %+v", ov.Closures)
		}
	}()
	wg.Wait()

	// Locale launch validation: bad BCP 47 rejected with 400; valid session + seat override propagates.
	res = doJSON("POST", "/api/v1/grants", map[string]any{
		"grantId": "gr2", "issuer": "pos", "experienceId": "exp1", "seatCount": 1,
	}, opHdr)
	res.Body.Close()
	fp2 := "sha256:" + strings.Repeat("e", 64)
	res = doJSON("POST", "/api/v1/headsets/enroll", core.HeadsetRegistration{
		DeviceID: "hd2", HardwareProfile: "gen1", CredentialFingerprint: fp2,
	}, opHdr)
	res.Body.Close()
	devHdr2 := map[string]string{"X-Device-Id": "hd2", "X-Device-Fingerprint": fp2}
	res = doJSON("POST", "/api/v1/device/telemetry", core.DeviceTelemetry{
		DeviceID: "hd2", BootID: "b2", UptimeMs: 100,
		InstalledRuntimes: []core.InstalledRuntime{{RuntimeKind: "rt", RuntimeVersion: "abi-1"}},
		BatteryPercent: 90, FreeStorageBytes: 1000000, TrackingHealth: "ready", NetworkHealth: "ok", CachedManifestHashes: []string{cart.ManifestHash},
	}, devHdr2)
	res.Body.Close()

	res = doJSON("POST", "/api/v1/sessions", map[string]any{
		"sessionId": "ses_bad_loc", "grantIds": []string{"gr2"}, "zoneId": "z1", "manifestHash": cart.ManifestHash,
		"locale": "zh_CN",
		"seats":  []core.SeatAssignment{{SeatIndex: 0, DeviceID: "hd2"}},
	}, opHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed BCP 47 locale, got %d", res.StatusCode)
	}

	res = doJSON("POST", "/api/v1/sessions", map[string]any{
		"sessionId": "ses_good_loc", "grantIds": []string{"gr2"}, "zoneId": "z1", "manifestHash": cart.ManifestHash,
		"locale": "en",
		"seats":  []core.SeatAssignment{{SeatIndex: 0, DeviceID: "hd2", Locale: "zh-CN"}},
	}, opHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for valid locale session, got %d", res.StatusCode)
	}
	res = doJSON("GET", "/api/v1/device/desired", nil, devHdr2)
	var d2 core.DeviceDesiredState
	err = json.NewDecoder(res.Body).Decode(&d2)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || err != nil || d2.Locale != "zh-CN" {
		t.Fatalf("expected desired locale zh-CN, got status=%d err=%v d=%+v", res.StatusCode, err, d2)
	}

	// Missing CAS blob on register rejected.
	missingCart := core.ExperienceCartridge{
		ExperienceID: "exp_miss", ReleaseID: "rel1", Title: "Missing",
		Runtime: core.RuntimeTarget{RuntimeKind: "rt", RuntimeVersion: "abi-1"},
		Entrypoint: "main.pck", InteractionModel: "interactive", NominalDurationSeconds: 60,
		SpaceRequirement: core.SpaceRequirement{MinWidthM: 2, MinDepthM: 2, AnchorRequirement: "local_stage", MinPlayers: 1, MaxPlayers: 1},
		Assets: []core.ContentBlob{{Path: "main.pck", SHA256: "sha256:" + strings.Repeat("9", 64), Bytes: 12}},
	}
	missingCart.ManifestHash, _ = core.ComputeManifestHash(missingCart)
	res = doJSON("POST", "/api/v1/cartridges/register", missingCart, opHdr)
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 registering cartridge with missing CAS blob, got %d", res.StatusCode)
	}

	// UpsertLatch returns populated updatedAt.
	res = doJSON("POST", "/api/v1/latches", map[string]any{
		"latchId": "lat_api", "scope": "venue", "active": false, "reason": "check",
	}, opHdr)
	var latResp core.SafetyLatch
	err = json.NewDecoder(res.Body).Decode(&latResp)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || err != nil || !core.IsRFC3339(latResp.UpdatedAt) {
		t.Fatalf("expected populated updatedAt from latch upsert, status=%d err=%v got=%+v", res.StatusCode, err, latResp)
	}

	// Room write returns 409 while staging; cross-session access returns 403; spoofed seatIndex ignored.
	res = doJSON("POST", "/api/v1/sessions/ses_good_loc/room/cas", map[string]any{"entityId": "e1", "expectedVersion": 0, "seatIndex": 99}, devHdr2)
	res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 writing room while staging, got %d", res.StatusCode)
	}
	if res = doJSON("POST", "/api/v1/sessions/ses_good_loc/start", nil, opHdr); res.StatusCode != http.StatusOK {
		t.Fatalf("start ses_good_loc failed: %d", res.StatusCode)
	}
	res.Body.Close()
	res = doJSON("POST", "/api/v1/sessions/ses_good_loc/room/cas", map[string]any{"entityId": "e1", "expectedVersion": 0, "seatIndex": 99}, devHdr2)
	var casResp struct {
		OwnerSeat int  `json:"ownerSeat"`
		OK        bool `json:"ok"`
	}
	err = json.NewDecoder(res.Body).Decode(&casResp)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || err != nil || !casResp.OK || casResp.OwnerSeat != 0 {
		t.Fatalf("expected server-derived ownerSeat=0 ignoring spoofed 99, status=%d err=%v got=%+v", res.StatusCode, err, casResp)
	}
	// hd3 is active & enrolled, NOT seated in ses_good_loc -> 403 on read/CAS/KV.
	fp3 := "sha256:" + strings.Repeat("c", 64)
	res = doJSON("POST", "/api/v1/headsets/enroll", core.HeadsetRegistration{
		DeviceID: "hd3", HardwareProfile: "gen1", CredentialFingerprint: fp3,
	}, opHdr)
	res.Body.Close()
	devHdr3 := map[string]string{"X-Device-Id": "hd3", "X-Device-Fingerprint": fp3}
	for _, tc := range []struct {
		m, p string
		b    any
	}{
		{"GET", "/api/v1/sessions/ses_good_loc/room", nil},
		{"POST", "/api/v1/sessions/ses_good_loc/room/cas", map[string]any{"entityId": "e2", "expectedVersion": 0, "seatIndex": 0}},
		{"POST", "/api/v1/sessions/ses_good_loc/room/kv", map[string]any{"key": "k", "value": "v"}},
	} {
		r3 := doJSON(tc.m, tc.p, tc.b, devHdr3)
		r3.Body.Close()
		if r3.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for unseated hd3 %s %s, got %d", tc.m, tc.p, r3.StatusCode)
		}
	}

	// Operator login cookie flow.
	res = doJSON("POST", "/api/v1/auth/login", map[string]string{"token": opTok}, nil)
	cookies := res.Cookies()
	res.Body.Close()
	if res.StatusCode != http.StatusOK || len(cookies) == 0 {
		t.Fatalf("expected login cookie, status=%d cookies=%d", res.StatusCode, len(cookies))
	}
	reqC, _ := http.NewRequest("GET", ts.URL+"/api/v1/overview", nil)
	reqC.AddCookie(cookies[0])
	resC, err := http.DefaultClient.Do(reqC)
	if err != nil {
		t.Fatal(err)
	}
	resC.Body.Close()
	if resC.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with login cookie, got %d", resC.StatusCode)
	}

	// CAS concurrency limit (MaxCASConcurrency: 2) returns 429 when saturated.
	srvRaw := ts.Config.Handler.(*Server)
	srvRaw.casSem <- struct{}{}
	srvRaw.casSem <- struct{}{}
	res429 := doJSON("GET", "/cas/sha256/"+blobHex, nil, devHdr2)
	res429.Body.Close()
	<-srvRaw.casSem
	<-srvRaw.casSem
	if res429.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when CAS semaphore full, got %d", res429.StatusCode)
	}
}
