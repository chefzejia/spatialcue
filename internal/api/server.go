package api

import (
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/chefzejia/spatialcue/internal/core"
	"github.com/chefzejia/spatialcue/internal/ledger"
	"github.com/chefzejia/spatialcue/internal/orchestrator"
	"github.com/chefzejia/spatialcue/internal/rtplane"
)

//go:embed web/index.html
var webIndexHTML []byte

var hex64RE = regexp.MustCompile(`^[a-f0-9]{64}$`)

const opCookieName = "sc_op_token"

type Config struct {
	OperatorToken     string
	CASDir            string
	MaxPackageBytes   int64
	MaxCASConcurrency int
	Ledger            *ledger.Ledger
	Orchestrator      *orchestrator.Orchestrator
	Rooms             *rtplane.RoomManager
}

type Server struct {
	cfg    Config
	mux    *http.ServeMux
	casSem chan struct{}
}

func NewServer(cfg Config) (*Server, error) {
	if cfg.OperatorToken == "" {
		return nil, errors.New("operator token is required (fail-closed)")
	}
	if cfg.Ledger == nil || cfg.Orchestrator == nil || cfg.Rooms == nil {
		return nil, errors.New("ledger, orchestrator, and rooms are required")
	}
	if cfg.MaxCASConcurrency <= 0 {
		cfg.MaxCASConcurrency = 8
	}
	if cfg.MaxPackageBytes <= 0 {
		cfg.MaxPackageBytes = 512 * 1024 * 1024
	}
	s := &Server{
		cfg:    cfg,
		mux:    http.NewServeMux(),
		casSem: make(chan struct{}, cfg.MaxCASConcurrency),
	}
	s.routes()
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /", s.handleIndex)
	s.mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)

	// Operator API
	s.mux.HandleFunc("GET /api/v1/overview", s.requireOperator(s.handleOverview))
	s.mux.HandleFunc("POST /api/v1/zones", s.requireOperator(s.handleUpsertZone))
	s.mux.HandleFunc("POST /api/v1/cartridges/register", s.requireOperator(s.handleRegisterCartridge))
	s.mux.HandleFunc("GET /api/v1/cartridges/{hash}", s.requireOperatorOrDevice(s.handleGetCartridge))
	s.mux.HandleFunc("POST /api/v1/headsets/enroll", s.requireOperator(s.handleEnrollHeadset))
	s.mux.HandleFunc("POST /api/v1/headsets/{id}/revoke", s.requireOperator(s.handleRevokeHeadset))
	s.mux.HandleFunc("POST /api/v1/grants", s.requireOperator(s.handleIssueGrant))
	s.mux.HandleFunc("POST /api/v1/sessions", s.requireOperator(s.handleLaunchSession))
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/start", s.requireOperator(s.handleStartSession))
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/pause", s.requireOperator(s.handlePauseSession))
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/resume", s.requireOperator(s.handleResumeSession))
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/swap", s.requireOperator(s.handleSwapSeat))
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/abort", s.requireOperator(s.handleAbortSession))
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/close", s.requireOperator(s.handleCloseSession))
	s.mux.HandleFunc("POST /api/v1/latches", s.requireOperator(s.handleUpsertLatch))

	// Tier 1 Session Room (accessible to operator or active device)
	s.mux.HandleFunc("GET /api/v1/sessions/{id}/room", s.requireOperatorOrDevice(s.handleRoomSnapshot))
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/room/cas", s.requireOperatorOrDevice(s.handleRoomCAS))
	s.mux.HandleFunc("POST /api/v1/sessions/{id}/room/kv", s.requireOperatorOrDevice(s.handleRoomKV))

	// Device API
	s.mux.HandleFunc("POST /api/v1/device/telemetry", s.requireDevice(s.handleDeviceTelemetry))
	s.mux.HandleFunc("POST /api/v1/device/observed", s.requireDevice(s.handleDeviceObserved))
	s.mux.HandleFunc("GET /api/v1/device/desired", s.requireDevice(s.handleDeviceDesired))
	s.mux.HandleFunc("GET /api/v1/device/renewal", s.requireDevice(s.handleDeviceRenewal))

	// Concurrency-bounded HTTP Range CAS blob server
	s.mux.HandleFunc("GET /cas/sha256/{hex}", s.requireOperatorOrDevice(s.handleCASBlob))
}

func (s *Server) tokenMatch(got string) bool {
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.OperatorToken)) == 1
}

func (s *Server) isOperator(r *http.Request) bool {
	if s.tokenMatch(r.Header.Get("X-Operator-Token")) {
		return true
	}
	if c, err := r.Cookie(opCookieName); err == nil && s.tokenMatch(c.Value) {
		return true
	}
	return false
}

func (s *Server) deviceFromRequest(r *http.Request) (string, bool) {
	id := r.Header.Get("X-Device-Id")
	fp := r.Header.Get("X-Device-Fingerprint")
	if id == "" || fp == "" {
		return "", false
	}
	if !s.cfg.Orchestrator.VerifyDeviceCredential(id, fp) {
		return "", false
	}
	return id, true
}

func (s *Server) requireOperator(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isOperator(r) {
			writeErr(w, http.StatusUnauthorized, "operator authentication required")
			return
		}
		next(w, r)
	}
}

func (s *Server) requireDevice(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.deviceFromRequest(r)
		if !ok {
			writeErr(w, http.StatusUnauthorized, "device authentication failed")
			return
		}
		next(w, r, id)
	}
}

func (s *Server) requireOperatorOrDevice(next func(http.ResponseWriter, *http.Request, bool, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.isOperator(r) {
			next(w, r, true, "")
			return
		}
		if id, ok := s.deviceFromRequest(r); ok {
			next(w, r, false, id)
			return
		}
		writeErr(w, http.StatusUnauthorized, "authentication required")
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeMappedErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, orchestrator.ErrUnauthorized):
		writeErr(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, orchestrator.ErrForbidden):
		writeErr(w, http.StatusForbidden, err.Error())
	case errors.Is(err, ledger.ErrNotFound), errors.Is(err, rtplane.ErrRoomNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ledger.ErrLedgerCircuitOpen):
		writeErr(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, ledger.ErrConflict), errors.Is(err, orchestrator.ErrPrecondition):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, rtplane.ErrKVQuota):
		writeErr(w, http.StatusRequestEntityTooLarge, err.Error())
	default:
		writeErr(w, http.StatusBadRequest, err.Error())
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("invalid json: %v", err))
		return false
	}
	return true
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(webIndexHTML)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !s.tokenMatch(body.Token) {
		writeErr(w, http.StatusUnauthorized, "invalid operator token")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     opCookieName,
		Value:    body.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleOverview(w http.ResponseWriter, _ *http.Request) {
	ov, err := s.cfg.Orchestrator.BuildOverview()
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleUpsertZone(w http.ResponseWriter, r *http.Request) {
	var z core.SpaceZone
	if !decodeJSON(w, r, &z) {
		return
	}
	if err := s.cfg.Ledger.UpsertZone(z); err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, z)
}

func (s *Server) verifyCartridgeCAS(c core.ExperienceCartridge) error {
	var total int64
	for _, a := range c.Assets {
		blobHex := strings.TrimPrefix(a.SHA256, "sha256:")
		if !hex64RE.MatchString(blobHex) {
			return fmt.Errorf("invalid asset sha256 %q", a.SHA256)
		}
		p := filepath.Join(s.cfg.CASDir, "blobs", "sha256", blobHex)
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() {
			return fmt.Errorf("missing CAS blob %s (%s)", a.Path, a.SHA256)
		}
		if fi.Size() != a.Bytes {
			return fmt.Errorf("CAS blob size mismatch for %s: declared %d != actual %d", a.Path, a.Bytes, fi.Size())
		}
		total += fi.Size()
		if total > s.cfg.MaxPackageBytes {
			return fmt.Errorf("%w: package size %d exceeds maxPackageBytes policy %d", orchestrator.ErrPrecondition, total, s.cfg.MaxPackageBytes)
		}
	}
	return nil
}

func (s *Server) handleRegisterCartridge(w http.ResponseWriter, r *http.Request) {
	var c core.ExperienceCartridge
	if !decodeJSON(w, r, &c) {
		return
	}
	if err := core.ValidateCartridge(c, s.cfg.MaxPackageBytes); err != nil {
		writeMappedErr(w, err)
		return
	}
	if err := s.verifyCartridgeCAS(c); err != nil {
		writeMappedErr(w, err)
		return
	}
	if err := s.cfg.Ledger.RegisterCartridge(c, s.cfg.MaxPackageBytes); err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) handleGetCartridge(w http.ResponseWriter, r *http.Request, _ bool, _ string) {
	raw := strings.TrimSpace(r.PathValue("hash"))
	if hex64RE.MatchString(raw) {
		raw = "sha256:" + raw
	}
	if !core.IsSHA256(raw) {
		writeErr(w, http.StatusBadRequest, "invalid cartridge manifestHash")
		return
	}
	c, err := s.cfg.Ledger.GetCartridge(raw)
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleEnrollHeadset(w http.ResponseWriter, r *http.Request) {
	var reg core.HeadsetRegistration
	if !decodeJSON(w, r, &reg) {
		return
	}
	key, err := s.cfg.Orchestrator.EnrollHeadset(reg)
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	stored, _, _ := s.cfg.Ledger.GetHeadset(reg.DeviceID)
	writeJSON(w, http.StatusCreated, map[string]any{
		"registration": stored,
		"udpKeyHex":    hex.EncodeToString(key),
	})
}

func (s *Server) handleRevokeHeadset(w http.ResponseWriter, r *http.Request) {
	reg, err := s.cfg.Orchestrator.RevokeHeadset(r.PathValue("id"))
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reg)
}

func (s *Server) handleIssueGrant(w http.ResponseWriter, r *http.Request) {
	var g core.AccessGrant
	if !decodeJSON(w, r, &g) {
		return
	}
	if g.ExpiresAt == "" {
		g.ExpiresAt = time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	}
	stored, created, err := s.cfg.Ledger.IssueGrant(g)
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	code := http.StatusCreated
	if !created {
		code = http.StatusOK
	}
	writeJSON(w, code, map[string]any{"grant": stored, "created": created})
}

func (s *Server) handleLaunchSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID    string                `json:"sessionId"`
		GrantIDs     []string              `json:"grantIds"`
		ZoneID       string                `json:"zoneId"`
		ExperienceID string                `json:"experienceId"`
		ReleaseID    string                `json:"releaseId"`
		ManifestHash string                `json:"manifestHash"`
		Locale       string                `json:"locale"`
		Seats        []core.SeatAssignment `json:"seats"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if cart, err := s.cfg.Ledger.GetCartridge(body.ManifestHash); err == nil {
		var total int64
		for _, a := range cart.Assets {
			total += a.Bytes
		}
		if total > s.cfg.MaxPackageBytes {
			writeMappedErr(w, fmt.Errorf("%w: package size %d exceeds maxPackageBytes policy %d", orchestrator.ErrPrecondition, total, s.cfg.MaxPackageBytes))
			return
		}
	}
	ses, err := s.cfg.Orchestrator.LaunchSession(ledger.SessionCreateRequest{
		SessionID:    body.SessionID,
		GrantIDs:     body.GrantIDs,
		ZoneID:       body.ZoneID,
		ExperienceID: body.ExperienceID,
		ReleaseID:    body.ReleaseID,
		ManifestHash: body.ManifestHash,
		Locale:       body.Locale,
		Seats:        body.Seats,
	})
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ses)
}

func (s *Server) handleStartSession(w http.ResponseWriter, r *http.Request) {
	ses, err := s.cfg.Orchestrator.StartSession(r.PathValue("id"))
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ses)
}

func (s *Server) handlePauseSession(w http.ResponseWriter, r *http.Request) {
	ses, err := s.cfg.Orchestrator.PauseSession(r.PathValue("id"))
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ses)
}

func (s *Server) handleResumeSession(w http.ResponseWriter, r *http.Request) {
	ses, err := s.cfg.Orchestrator.ResumeSession(r.PathValue("id"))
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ses)
}

func (s *Server) handleSwapSeat(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SeatIndex    int    `json:"seatIndex"`
		FromDeviceID string `json:"fromDeviceId"`
		ToDeviceID   string `json:"toDeviceId"`
		Reason       string `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ses, err := s.cfg.Orchestrator.HotSwapSeat(r.PathValue("id"), body.SeatIndex, body.FromDeviceID, body.ToDeviceID, body.Reason)
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ses)
}

func (s *Server) handleAbortSession(w http.ResponseWriter, r *http.Request) {
	ses, err := s.cfg.Orchestrator.AbortPrelaunchSession(r.PathValue("id"))
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ses)
}

func (s *Server) handleCloseSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RecordID      string            `json:"recordId"`
		Outcome       string            `json:"outcome"`
		FaultSummary  string            `json:"faultSummary"`
		SettledAmount *core.MoneyAmount `json:"settledAmount"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Outcome == "" {
		body.Outcome = "completed"
	}
	if body.RecordID == "" {
		body.RecordID = fmt.Sprintf("rec_%s_%d", r.PathValue("id"), time.Now().UnixNano())
	}
	rec, err := s.cfg.Orchestrator.CloseSession(r.PathValue("id"), body.RecordID, body.Outcome, body.FaultSummary, body.SettledAmount)
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleUpsertLatch(w http.ResponseWriter, r *http.Request) {
	var lat core.SafetyLatch
	if !decodeJSON(w, r, &lat) {
		return
	}
	saved, err := s.cfg.Ledger.UpsertSafetyLatch(lat)
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleRoomSnapshot(w http.ResponseWriter, r *http.Request, isOperator bool, deviceID string) {
	sid := r.PathValue("id")
	if !isOperator {
		if _, err := s.cfg.Orchestrator.AuthorizeSessionRoom(sid, deviceID, false); err != nil {
			writeMappedErr(w, err)
			return
		}
	}
	snap, err := s.cfg.Rooms.Snapshot(sid)
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleRoomCAS(w http.ResponseWriter, r *http.Request, isOperator bool, deviceID string) {
	var body struct {
		EntityID        string `json:"entityId"`
		ExpectedVersion uint64 `json:"expectedVersion"`
		SeatIndex       int    `json:"seatIndex"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	sid := r.PathValue("id")
	seatIdx := body.SeatIndex
	if !isOperator {
		var err error
		seatIdx, err = s.cfg.Orchestrator.AuthorizeSessionRoom(sid, deviceID, true)
		if err != nil {
			writeMappedErr(w, err)
			return
		}
	} else if seatIdx < 0 {
		writeErr(w, http.StatusBadRequest, "seatIndex must be >= 0")
		return
	}
	ver, owner, ok, err := s.cfg.Rooms.ClaimEntity(sid, body.EntityID, body.ExpectedVersion, seatIdx)
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": ver, "ownerSeat": owner, "ok": ok})
}

func (s *Server) handleRoomKV(w http.ResponseWriter, r *http.Request, isOperator bool, deviceID string) {
	sid := r.PathValue("id")
	if !isOperator {
		if _, err := s.cfg.Orchestrator.AuthorizeSessionRoom(sid, deviceID, true); err != nil {
			writeMappedErr(w, err)
			return
		}
	}
	var body struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ver, err := s.cfg.Rooms.SetKV(sid, body.Key, []byte(body.Value))
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": ver})
}

func (s *Server) handleDeviceTelemetry(w http.ResponseWriter, r *http.Request, deviceID string) {
	var tel core.DeviceTelemetry
	if !decodeJSON(w, r, &tel) {
		return
	}
	if tel.DeviceID != deviceID {
		writeErr(w, http.StatusUnauthorized, "deviceId header/payload mismatch")
		return
	}
	if err := s.cfg.Orchestrator.RecordTelemetry(tel); err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDeviceObserved(w http.ResponseWriter, r *http.Request, deviceID string) {
	var obs core.DeviceObservedState
	if !decodeJSON(w, r, &obs) {
		return
	}
	if obs.DeviceID != deviceID {
		writeErr(w, http.StatusUnauthorized, "deviceId header/payload mismatch")
		return
	}
	if err := s.cfg.Orchestrator.HandleObserved(obs); err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDeviceDesired(w http.ResponseWriter, _ *http.Request, deviceID string) {
	desired, err := s.cfg.Orchestrator.DesiredStateFor(deviceID)
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, desired)
}

func (s *Server) handleDeviceRenewal(w http.ResponseWriter, _ *http.Request, deviceID string) {
	ren, ok, err := s.cfg.Orchestrator.RenewalFor(deviceID)
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, ren)
}

func (s *Server) handleCASBlob(w http.ResponseWriter, r *http.Request, _ bool, _ string) {
	h := strings.TrimSpace(r.PathValue("hex"))
	if !hex64RE.MatchString(h) {
		writeErr(w, http.StatusBadRequest, "invalid sha256 hex digest")
		return
	}
	select {
	case s.casSem <- struct{}{}:
		defer func() { <-s.casSem }()
	default:
		w.Header().Set("Retry-After", "1")
		writeErr(w, http.StatusTooManyRequests, "CAS concurrency limit reached")
		return
	}
	blobPath := filepath.Join(s.cfg.CASDir, "blobs", "sha256", h)
	f, err := os.Open(blobPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "blob not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "cannot read blob")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		writeErr(w, http.StatusNotFound, "blob not found")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("ETag", `"sha256:`+h+`"`)
	http.ServeContent(w, r, h, fi.ModTime(), f)
}
