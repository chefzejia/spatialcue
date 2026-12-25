package orchestrator

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/chefzejia/spatialcue/internal/core"
	"github.com/chefzejia/spatialcue/internal/ledger"
	"github.com/chefzejia/spatialcue/internal/rtplane"
)

var (
	ErrUnauthorized = errors.New("unauthorized device credential")
	ErrForbidden    = errors.New("forbidden for device")
	ErrPrecondition = errors.New("launch precondition failed")
)

type telemetryEntry struct {
	data       core.DeviceTelemetry
	receivedAt time.Time
}

// HeadsetView is the computed fleet summary (with derived online flag; never persisted).
type HeadsetView struct {
	Registration core.HeadsetRegistration  `json:"registration"`
	Online       bool                      `json:"online"`
	Telemetry    *core.DeviceTelemetry     `json:"telemetry,omitempty"`
	Observed     *core.DeviceObservedState `json:"observed,omitempty"`
	Desired      *core.DeviceDesiredState  `json:"desired,omitempty"`
}

// Overview is the pure query projection consumed by the Web Ops UI and CLI.
type Overview struct {
	HostEpoch     int64                      `json:"hostEpoch"`
	CircuitOpen   bool                       `json:"circuitOpen"`
	CircuitReason string                     `json:"circuitReason,omitempty"`
	Zones         []core.SpaceZone           `json:"zones"`
	Cartridges    []core.ExperienceCartridge `json:"cartridges"`
	Headsets      []HeadsetView              `json:"headsets"`
	Grants        []core.AccessGrant         `json:"grants"`
	Sessions      []core.ShowSession         `json:"sessions"`
	Latches       []core.SafetyLatch         `json:"latches"`
	Closures      []core.ClosureRecord       `json:"closures"`
	LivePoses     []rtplane.LivePeerView     `json:"livePoses"`
}

// Orchestrator coordinates durable Ledger truth, monotonic-clock telemetry, safety revocation,
// epoch-ordered desired states, independent lease renewals, and Tier 1 session rooms.
type Orchestrator struct {
	ledger          *ledger.Ledger
	safety          *rtplane.SafetyServer
	rooms           *rtplane.RoomManager
	telemetryTTL    time.Duration
	leaseDurationMs int64
	now             func() time.Time

	mu        sync.RWMutex
	creds     map[string]string
	telemetry map[string]telemetryEntry
	observed  map[string]core.DeviceObservedState
	ready     map[string]map[string]string
	completed map[string]map[string]struct{}
}

func New(l *ledger.Ledger, s *rtplane.SafetyServer, r *rtplane.RoomManager, telemetryTTL time.Duration, leaseDurationMs int64) (*Orchestrator, error) {
	if telemetryTTL <= 0 {
		telemetryTTL = 10 * time.Second
	}
	if leaseDurationMs < 1000 {
		leaseDurationMs = 30000
	}
	o := &Orchestrator{
		ledger:          l,
		safety:          s,
		rooms:           r,
		telemetryTTL:    telemetryTTL,
		leaseDurationMs: leaseDurationMs,
		now:             time.Now,
		creds:           map[string]string{},
		telemetry:       map[string]telemetryEntry{},
		observed:        map[string]core.DeviceObservedState{},
		ready:           map[string]map[string]string{},
		completed:       map[string]map[string]struct{}{},
	}
	if err := o.SyncFromLedger(); err != nil {
		return nil, err
	}
	return o, nil
}

func (o *Orchestrator) SetClock(fn func() time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.now = fn
}

func (o *Orchestrator) SyncFromLedger() error {
	headsets, err := o.ledger.ListHeadsets()
	if err != nil {
		return err
	}
	sessions, err := o.ledger.ListSessions()
	if err != nil {
		return err
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	o.creds = map[string]string{}
	for _, h := range headsets {
		if h.Status != "active" {
			if o.safety != nil {
				o.safety.RevokeDeviceKey(h.DeviceID)
			}
			continue
		}
		o.creds[h.DeviceID] = h.CredentialFingerprint
		if o.safety != nil {
			if _, key, err := o.ledger.GetHeadset(h.DeviceID); err == nil {
				o.safety.SetDeviceKey(h.DeviceID, key)
			}
		}
	}
	if o.rooms != nil {
		for _, s := range sessions {
			switch s.Status {
			case "staging", "ready_barrier", "paused":
				o.rooms.EnsureRoom(s.SessionID)
			case "running":
				o.rooms.Start(s.SessionID)
			}
		}
	}
	return nil
}

func (o *Orchestrator) EnrollHeadset(r core.HeadsetRegistration) ([]byte, error) {
	key, err := o.ledger.EnrollHeadset(r)
	if err != nil {
		return nil, err
	}
	o.mu.Lock()
	if r.Status == "revoked" {
		delete(o.creds, r.DeviceID)
		if o.safety != nil {
			o.safety.RevokeDeviceKey(r.DeviceID)
		}
	} else {
		o.creds[r.DeviceID] = r.CredentialFingerprint
		if o.safety != nil {
			o.safety.SetDeviceKey(r.DeviceID, key)
		}
	}
	o.mu.Unlock()
	return key, nil
}

func (o *Orchestrator) RevokeHeadset(deviceID string) (core.HeadsetRegistration, error) {
	reg, err := o.ledger.RevokeHeadset(deviceID)
	if err != nil {
		return reg, err
	}
	o.mu.Lock()
	delete(o.creds, deviceID)
	delete(o.telemetry, deviceID)
	delete(o.observed, deviceID)
	o.mu.Unlock()
	if o.safety != nil {
		o.safety.RevokeDeviceKey(deviceID)
	}
	return reg, nil
}

func (o *Orchestrator) VerifyDeviceCredential(deviceID, fingerprint string) bool {
	o.mu.RLock()
	want, ok := o.creds[deviceID]
	o.mu.RUnlock()
	if !ok || want == "" || fingerprint == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(fingerprint)) == 1
}

func (o *Orchestrator) RecordTelemetry(t core.DeviceTelemetry) error {
	if err := core.ValidateDeviceTelemetry(t); err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, ok := o.creds[t.DeviceID]; !ok {
		return ErrUnauthorized
	}
	o.telemetry[t.DeviceID] = telemetryEntry{
		data:       t,
		receivedAt: o.now(),
	}
	return nil
}

func (o *Orchestrator) AuthorizeSessionRoom(sessionID, deviceID string, write bool) (int, error) {
	ses, err := o.ledger.GetSession(sessionID)
	if err != nil {
		return -1, err
	}
	seatIdx := -1
	for _, seat := range ses.Seats {
		if seat.DeviceID == deviceID {
			seatIdx = seat.SeatIndex
			break
		}
	}
	if seatIdx < 0 {
		return -1, fmt.Errorf("%w: device %s not seated in session %s", ErrForbidden, deviceID, sessionID)
	}
	if write && ses.Status != "running" {
		return -1, fmt.Errorf("%w: session %s is %s (must be running for room writes)", ledger.ErrConflict, sessionID, ses.Status)
	}
	return seatIdx, nil
}

func (o *Orchestrator) checkDeviceReadyLocked(deviceID string, zone core.SpaceZone, cart core.ExperienceCartridge, now time.Time) error {
	if _, active := o.creds[deviceID]; !active {
		return fmt.Errorf("%w: device %s is not enrolled/active", ErrPrecondition, deviceID)
	}
	te, ok := o.telemetry[deviceID]
	if !ok || now.Sub(te.receivedAt) > o.telemetryTTL {
		return fmt.Errorf("%w: device %s telemetry missing or stale", ErrPrecondition, deviceID)
	}
	if te.data.TrackingHealth != "ready" {
		return fmt.Errorf("%w: device %s trackingHealth=%s (must be ready)", ErrPrecondition, deviceID, te.data.TrackingHealth)
	}
	if !hasRuntime(te.data.InstalledRuntimes, cart.Runtime) {
		return fmt.Errorf("%w: device %s missing runtime %s@%s", ErrPrecondition, deviceID, cart.Runtime.RuntimeKind, cart.Runtime.RuntimeVersion)
	}
	if zone.AnchorCapability == "shared_venue_origin" && te.data.TrackingMapID != zone.TrackingMapID {
		return fmt.Errorf("%w: device %s trackingMapId=%q != zone %q", ErrPrecondition, deviceID, te.data.TrackingMapID, zone.TrackingMapID)
	}
	return nil
}

func (o *Orchestrator) checkSessionReady(ses core.ShowSession) error {
	if open, reason := o.ledger.CircuitStatus(); open {
		return fmt.Errorf("%w: %s", ledger.ErrLedgerCircuitOpen, reason)
	}
	cart, err := o.ledger.GetCartridge(ses.ManifestHash)
	if err != nil {
		return fmt.Errorf("%w: cartridge %s: %v", ErrPrecondition, ses.ManifestHash, err)
	}
	zone, err := o.ledger.GetZone(ses.ZoneID)
	if err != nil {
		return fmt.Errorf("%w: zone %s: %v", ErrPrecondition, ses.ZoneID, err)
	}
	latches, err := o.ledger.ListSafetyLatches()
	if err != nil {
		return err
	}
	if latchBlocks(latches, zone.ZoneID, ses.Seats) {
		return fmt.Errorf("%w: active safety latch blocks session %s", ErrPrecondition, ses.SessionID)
	}
	o.mu.RLock()
	defer o.mu.RUnlock()
	now := o.now()
	for _, seat := range ses.Seats {
		if err := o.checkDeviceReadyLocked(seat.DeviceID, zone, cart, now); err != nil {
			return err
		}
	}
	return nil
}

func (o *Orchestrator) LaunchSession(req ledger.SessionCreateRequest) (core.ShowSession, error) {
	if open, reason := o.ledger.CircuitStatus(); open {
		return core.ShowSession{}, fmt.Errorf("%w: %s", ledger.ErrLedgerCircuitOpen, reason)
	}
	cart, err := o.ledger.GetCartridge(req.ManifestHash)
	if err != nil {
		return core.ShowSession{}, fmt.Errorf("%w: cartridge %s: %v", ErrPrecondition, req.ManifestHash, err)
	}
	if req.ExperienceID != "" && req.ExperienceID != cart.ExperienceID {
		return core.ShowSession{}, fmt.Errorf("%w: experienceId %q != cartridge %q", ErrPrecondition, req.ExperienceID, cart.ExperienceID)
	}
	if req.ReleaseID != "" && req.ReleaseID != cart.ReleaseID {
		return core.ShowSession{}, fmt.Errorf("%w: releaseId %q != cartridge %q", ErrPrecondition, req.ReleaseID, cart.ReleaseID)
	}
	zone, err := o.ledger.GetZone(req.ZoneID)
	if err != nil {
		return core.ShowSession{}, fmt.Errorf("%w: zone %s: %v", ErrPrecondition, req.ZoneID, err)
	}
	sr := cart.SpaceRequirement
	if zone.WidthM < sr.MinWidthM || zone.DepthM < sr.MinDepthM {
		return core.ShowSession{}, fmt.Errorf("%w: zone %s (%.1fx%.1fm) smaller than cartridge minimum (%.1fx%.1fm)", ErrPrecondition, zone.ZoneID, zone.WidthM, zone.DepthM, sr.MinWidthM, sr.MinDepthM)
	}
	if sr.AnchorRequirement == "shared_venue_origin" && zone.AnchorCapability != "shared_venue_origin" {
		return core.ShowSession{}, fmt.Errorf("%w: zone anchor %s != cartridge requirement %s", ErrPrecondition, zone.AnchorCapability, sr.AnchorRequirement)
	}
	if len(req.Seats) < sr.MinPlayers || len(req.Seats) > sr.MaxPlayers || len(req.Seats) > zone.MaxConcurrentHeadsets {
		return core.ShowSession{}, fmt.Errorf("%w: seat count %d out of bounds [%d..%d] / zone cap %d", ErrPrecondition, len(req.Seats), sr.MinPlayers, sr.MaxPlayers, zone.MaxConcurrentHeadsets)
	}

	latches, err := o.ledger.ListSafetyLatches()
	if err != nil {
		return core.ShowSession{}, err
	}
	if latchBlocks(latches, zone.ZoneID, req.Seats) {
		return core.ShowSession{}, fmt.Errorf("%w: active safety latch blocks launch", ErrPrecondition)
	}

	// Pre-launch Fail-Closed device checks using Host monotonic receive clock.
	o.mu.RLock()
	now := o.now()
	for _, seat := range req.Seats {
		if err := o.checkDeviceReadyLocked(seat.DeviceID, zone, cart, now); err != nil {
			o.mu.RUnlock()
			return core.ShowSession{}, err
		}
	}
	o.mu.RUnlock()

	if req.ExperienceID == "" {
		req.ExperienceID = cart.ExperienceID
	}
	if req.ReleaseID == "" {
		req.ReleaseID = cart.ReleaseID
	}
	if req.Now.IsZero() {
		req.Now = now.UTC()
	}
	ses, err := o.ledger.ReserveAndCreateSession(req)
	if err != nil {
		return core.ShowSession{}, err
	}
	if o.rooms != nil {
		o.rooms.EnsureRoom(ses.SessionID)
	}
	return ses, nil
}

func latchBlocks(latches []core.SafetyLatch, zoneID string, seats []core.SeatAssignment) bool {
	seatSet := map[string]struct{}{}
	for _, s := range seats {
		seatSet[s.DeviceID] = struct{}{}
	}
	for _, lat := range latches {
		if !lat.Active {
			continue
		}
		if lat.Scope == "venue" {
			return true
		}
		if lat.Scope == "zone" && lat.TargetID == zoneID {
			return true
		}
		if lat.Scope == "device" {
			if _, hit := seatSet[lat.TargetID]; hit {
				return true
			}
		}
	}
	return false
}

func hasRuntime(installed []core.InstalledRuntime, target core.RuntimeTarget) bool {
	for _, rt := range installed {
		if rt.RuntimeKind == target.RuntimeKind && rt.RuntimeVersion == target.RuntimeVersion {
			return true
		}
	}
	return false
}

func (o *Orchestrator) findActiveSessionForDevice(deviceID string) (*core.ShowSession, *core.SeatAssignment, error) {
	sessions, err := o.ledger.ListActiveSessions()
	if err != nil {
		return nil, nil, err
	}
	for i := range sessions {
		s := &sessions[i]
		for j := range s.Seats {
			if s.Seats[j].DeviceID == deviceID {
				return s, &s.Seats[j], nil
			}
		}
	}
	return nil, nil, nil
}

func latchActiveForDevice(latches []core.SafetyLatch, deviceID, zoneID string) bool {
	for _, lat := range latches {
		if !lat.Active {
			continue
		}
		if lat.Scope == "venue" {
			return true
		}
		if lat.Scope == "zone" && zoneID != "" && lat.TargetID == zoneID {
			return true
		}
		if lat.Scope == "device" && lat.TargetID == deviceID {
			return true
		}
	}
	return false
}

func (o *Orchestrator) materializeDesired(deviceID string, gen int64, activeSessions []core.ShowSession, latches []core.SafetyLatch, now string) core.DeviceDesiredState {
	var ses *core.ShowSession
	var seat *core.SeatAssignment
	for i := range activeSessions {
		s := &activeSessions[i]
		for j := range s.Seats {
			if s.Seats[j].DeviceID == deviceID {
				ses = s
				seat = &s.Seats[j]
				break
			}
		}
		if ses != nil {
			break
		}
	}
	zoneID := ""
	if ses != nil {
		zoneID = ses.ZoneID
	}
	if latchActiveForDevice(latches, deviceID, zoneID) {
		return core.DeviceDesiredState{
			DeviceID:   deviceID,
			HostEpoch:  o.ledger.HostEpoch(),
			Generation: gen,
			Mode:       "emergency_stop",
			UpdatedAt:  now,
		}
	}
	if ses != nil && seat != nil {
		lease := o.leaseDurationMs
		seatIdx := seat.SeatIndex
		effLocale := seat.Locale
		if effLocale == "" {
			effLocale = ses.Locale
		}
		switch ses.Status {
		case "staging", "ready_barrier":
			return core.DeviceDesiredState{
				DeviceID:        deviceID,
				HostEpoch:       o.ledger.HostEpoch(),
				Generation:      gen,
				Mode:            "stage",
				SessionID:       ses.SessionID,
				SeatIndex:       &seatIdx,
				ExperienceID:    ses.ExperienceID,
				ReleaseID:       ses.ReleaseID,
				ManifestHash:    ses.ManifestHash,
				ZoneID:          ses.ZoneID,
				ScenePlacement:  seat.ScenePlacement,
				Locale:          effLocale,
				LeaseDurationMs: &lease,
				UpdatedAt:       now,
			}
		case "running":
			return core.DeviceDesiredState{
				DeviceID:        deviceID,
				HostEpoch:       o.ledger.HostEpoch(),
				Generation:      gen,
				Mode:            "running",
				SessionID:       ses.SessionID,
				SeatIndex:       &seatIdx,
				ExperienceID:    ses.ExperienceID,
				ReleaseID:       ses.ReleaseID,
				ManifestHash:    ses.ManifestHash,
				ZoneID:          ses.ZoneID,
				ScenePlacement:  seat.ScenePlacement,
				Locale:          effLocale,
				LeaseDurationMs: &lease,
				UpdatedAt:       now,
			}
		case "paused":
			return core.DeviceDesiredState{
				DeviceID:        deviceID,
				HostEpoch:       o.ledger.HostEpoch(),
				Generation:      gen,
				Mode:            "paused",
				SessionID:       ses.SessionID,
				SeatIndex:       &seatIdx,
				ExperienceID:    ses.ExperienceID,
				ReleaseID:       ses.ReleaseID,
				ManifestHash:    ses.ManifestHash,
				ZoneID:          ses.ZoneID,
				ScenePlacement:  seat.ScenePlacement,
				Locale:          effLocale,
				LeaseDurationMs: &lease,
				UpdatedAt:       now,
			}
		}
	}
	return core.DeviceDesiredState{
		DeviceID:   deviceID,
		HostEpoch:  o.ledger.HostEpoch(),
		Generation: gen,
		Mode:       "idle",
		UpdatedAt:  now,
	}
}

func (o *Orchestrator) getOrInitGeneration(deviceID string) (int64, error) {
	gen, err := o.ledger.GetDeviceGeneration(deviceID)
	if err != nil {
		return 0, err
	}
	if gen == 0 {
		return o.ledger.EnsureDeviceGeneration(deviceID)
	}
	return gen, nil
}

func (o *Orchestrator) DesiredStateFor(deviceID string) (core.DeviceDesiredState, error) {
	gen, err := o.getOrInitGeneration(deviceID)
	if err != nil {
		return core.DeviceDesiredState{}, err
	}
	activeSessions, err := o.ledger.ListActiveSessions()
	if err != nil {
		return core.DeviceDesiredState{}, err
	}
	latches, err := o.ledger.ListSafetyLatches()
	if err != nil {
		return core.DeviceDesiredState{}, err
	}
	o.mu.RLock()
	now := o.now().UTC().Format(time.RFC3339)
	o.mu.RUnlock()
	return o.materializeDesired(deviceID, gen, activeSessions, latches, now), nil
}

// RenewalFor returns an independent LeaseRenewalFrame without incrementing generation.
func (o *Orchestrator) RenewalFor(deviceID string) (*core.LeaseRenewalFrame, bool, error) {
	desired, err := o.DesiredStateFor(deviceID)
	if err != nil {
		return nil, false, err
	}
	if desired.Mode != "stage" && desired.Mode != "running" && desired.Mode != "paused" {
		return nil, false, nil
	}
	return &core.LeaseRenewalFrame{
		DeviceID:        deviceID,
		HostEpoch:       desired.HostEpoch,
		Generation:      desired.Generation,
		LeaseDurationMs: *desired.LeaseDurationMs,
	}, true, nil
}

func (o *Orchestrator) HandleObserved(obs core.DeviceObservedState) error {
	if err := core.ValidateDeviceObservedState(obs); err != nil {
		return err
	}
	o.mu.Lock()
	if _, ok := o.creds[obs.DeviceID]; !ok {
		o.mu.Unlock()
		return ErrUnauthorized
	}
	o.observed[obs.DeviceID] = obs
	o.mu.Unlock()

	ses, _, err := o.findActiveSessionForDevice(obs.DeviceID)
	if err != nil || ses == nil {
		return err
	}
	curGen, err := o.ledger.GetDeviceGeneration(obs.DeviceID)
	if err != nil {
		return err
	}

	if obs.Mode == "ready" && (ses.Status == "staging" || ses.Status == "ready_barrier") &&
		obs.ActiveSessionID == ses.SessionID && obs.AppliedHostEpoch == o.ledger.HostEpoch() && obs.AppliedGeneration == curGen {
		stamp := fmt.Sprintf("%d:%d", obs.AppliedHostEpoch, obs.AppliedGeneration)
		expectedStamps := make(map[string]string, len(ses.Seats))
		for _, seat := range ses.Seats {
			sg, err := o.ledger.GetDeviceGeneration(seat.DeviceID)
			if err != nil {
				return err
			}
			expectedStamps[seat.DeviceID] = fmt.Sprintf("%d:%d", o.ledger.HostEpoch(), sg)
		}
		o.mu.Lock()
		if o.ready[ses.SessionID] == nil {
			o.ready[ses.SessionID] = map[string]string{}
		}
		o.ready[ses.SessionID][obs.DeviceID] = stamp
		allReady := true
		for _, seat := range ses.Seats {
			if o.ready[ses.SessionID][seat.DeviceID] != expectedStamps[seat.DeviceID] {
				allReady = false
				break
			}
		}
		o.mu.Unlock()
		if allReady {
			if _, err := o.StartSession(ses.SessionID); err != nil && !errors.Is(err, ledger.ErrConflict) {
				return err
			}
		}
	}

	if obs.Mode == "completed" && ses.Status == "running" && obs.CompletedSessionID == ses.SessionID {
		o.mu.Lock()
		if o.completed[ses.SessionID] == nil {
			o.completed[ses.SessionID] = map[string]struct{}{}
		}
		o.completed[ses.SessionID][obs.DeviceID] = struct{}{}
		allDone := true
		for _, seat := range ses.Seats {
			if _, ok := o.completed[ses.SessionID][seat.DeviceID]; !ok {
				allDone = false
				break
			}
		}
		o.mu.Unlock()
		if allDone {
			recID := fmt.Sprintf("rec_%s_%d", ses.SessionID, o.now().UnixNano())
			if _, err := o.CloseSession(ses.SessionID, recID, "completed", "", nil); err != nil && !errors.Is(err, ledger.ErrConflict) {
				return err
			}
		}
	}
	return nil
}

func (o *Orchestrator) StartSession(sessionID string) (core.ShowSession, error) {
	cur, err := o.ledger.GetSession(sessionID)
	if err != nil {
		return core.ShowSession{}, err
	}
	if err := o.checkSessionReady(cur); err != nil {
		return core.ShowSession{}, err
	}
	s, err := o.ledger.StartSession(sessionID)
	if err != nil {
		return s, err
	}
	if o.rooms != nil {
		o.rooms.Start(sessionID)
	}
	o.mu.Lock()
	delete(o.ready, sessionID)
	o.mu.Unlock()
	return s, nil
}

func (o *Orchestrator) PauseSession(sessionID string) (core.ShowSession, error) {
	s, err := o.ledger.PauseSession(sessionID)
	if err != nil {
		return s, err
	}
	if o.rooms != nil {
		o.rooms.Pause(sessionID)
	}
	return s, nil
}

func (o *Orchestrator) ResumeSession(sessionID string) (core.ShowSession, error) {
	cur, err := o.ledger.GetSession(sessionID)
	if err != nil {
		return core.ShowSession{}, err
	}
	if err := o.checkSessionReady(cur); err != nil {
		return core.ShowSession{}, err
	}
	s, err := o.ledger.ResumeSession(sessionID)
	if err != nil {
		return s, err
	}
	if o.rooms != nil {
		o.rooms.Start(sessionID)
	}
	return s, nil
}

func (o *Orchestrator) AbortPrelaunchSession(sessionID string) (core.ShowSession, error) {
	s, err := o.ledger.AbortPrelaunchSession(sessionID)
	if err != nil {
		return s, err
	}
	if o.rooms != nil {
		o.rooms.CloseRoom(sessionID)
	}
	o.mu.Lock()
	delete(o.ready, sessionID)
	delete(o.completed, sessionID)
	o.mu.Unlock()
	return s, nil
}

func (o *Orchestrator) HotSwapSeat(sessionID string, seatIndex int, fromDeviceID, toDeviceID, reason string) (core.ShowSession, error) {
	if open, reason := o.ledger.CircuitStatus(); open {
		return core.ShowSession{}, fmt.Errorf("%w: %s", ledger.ErrLedgerCircuitOpen, reason)
	}
	ses, err := o.ledger.GetSession(sessionID)
	if err != nil {
		return core.ShowSession{}, err
	}
	zone, err := o.ledger.GetZone(ses.ZoneID)
	if err != nil {
		return core.ShowSession{}, fmt.Errorf("%w: zone %s: %v", ErrPrecondition, ses.ZoneID, err)
	}
	cart, err := o.ledger.GetCartridge(ses.ManifestHash)
	if err != nil {
		return core.ShowSession{}, fmt.Errorf("%w: cartridge %s: %v", ErrPrecondition, ses.ManifestHash, err)
	}
	latches, err := o.ledger.ListSafetyLatches()
	if err != nil {
		return core.ShowSession{}, err
	}
	if latchBlocks(latches, zone.ZoneID, []core.SeatAssignment{{SeatIndex: seatIndex, DeviceID: toDeviceID}}) {
		return core.ShowSession{}, fmt.Errorf("%w: active safety latch blocks replacement device %s", ErrPrecondition, toDeviceID)
	}
	o.mu.RLock()
	err = o.checkDeviceReadyLocked(toDeviceID, zone, cart, o.now())
	o.mu.RUnlock()
	if err != nil {
		return core.ShowSession{}, err
	}
	updated, err := o.ledger.HotSwapSeat(sessionID, seatIndex, fromDeviceID, toDeviceID, reason)
	if err != nil {
		return core.ShowSession{}, err
	}
	o.mu.Lock()
	delete(o.ready, sessionID)
	o.mu.Unlock()
	return updated, nil
}

func (o *Orchestrator) CloseSession(sessionID, recordID, outcome, faultSummary string, settled *core.MoneyAmount) (core.ClosureRecord, error) {
	rec, err := o.ledger.CloseSession(sessionID, recordID, outcome, faultSummary, settled)
	if err != nil {
		return rec, err
	}
	if o.rooms != nil {
		o.rooms.CloseRoom(sessionID)
	}
	o.mu.Lock()
	delete(o.ready, sessionID)
	delete(o.completed, sessionID)
	o.mu.Unlock()
	return rec, nil
}

func (o *Orchestrator) BuildOverview() (Overview, error) {
	zones, err := o.ledger.ListZones()
	if err != nil {
		return Overview{}, err
	}
	carts, err := o.ledger.ListCartridges()
	if err != nil {
		return Overview{}, err
	}
	headsets, err := o.ledger.ListHeadsets()
	if err != nil {
		return Overview{}, err
	}
	grants, err := o.ledger.ListGrants()
	if err != nil {
		return Overview{}, err
	}
	sessions, err := o.ledger.ListSessions()
	if err != nil {
		return Overview{}, err
	}
	latches, err := o.ledger.ListSafetyLatches()
	if err != nil {
		return Overview{}, err
	}
	closures, err := o.ledger.ListClosures()
	if err != nil {
		return Overview{}, err
	}

	open, reason := o.ledger.CircuitStatus()
	o.mu.RLock()
	now := o.now()
	views := make([]HeadsetView, len(headsets))
	for i, h := range headsets {
		v := HeadsetView{Registration: h}
		if te, ok := o.telemetry[h.DeviceID]; ok {
			cp := te.data
			v.Telemetry = &cp
			v.Online = h.Status == "active" && now.Sub(te.receivedAt) <= o.telemetryTTL
		}
		if obs, ok := o.observed[h.DeviceID]; ok {
			cp := obs
			v.Observed = &cp
		}
		views[i] = v
	}
	o.mu.RUnlock()

	activeSessions := make([]core.ShowSession, 0)
	for _, s := range sessions {
		switch s.Status {
		case "staging", "ready_barrier", "running", "paused", "ending":
			activeSessions = append(activeSessions, s)
		}
	}
	nowRFC := now.UTC().Format(time.RFC3339)
	for i := range views {
		devID := views[i].Registration.DeviceID
		if gen, err := o.getOrInitGeneration(devID); err == nil {
			d := o.materializeDesired(devID, gen, activeSessions, latches, nowRFC)
			views[i].Desired = &d
		}
	}

	livePoses := []rtplane.LivePeerView{}
	if o.safety != nil {
		livePoses = o.safety.LivePoses()
	}

	return Overview{
		HostEpoch:     o.ledger.HostEpoch(),
		CircuitOpen:   open,
		CircuitReason: reason,
		Zones:         zones,
		Cartridges:    carts,
		Headsets:      views,
		Grants:        grants,
		Sessions:      sessions,
		Latches:       latches,
		Closures:      closures,
		LivePoses:     livePoses,
	}, nil
}
