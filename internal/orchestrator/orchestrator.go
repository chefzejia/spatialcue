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
	preload   map[string][]string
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
		preload:         map[string][]string{},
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
	delete(o.preload, deviceID)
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

func (o *Orchestrator) SetPreload(deviceID string, hashes []string) error {
	for _, h := range hashes {
		if !core.IsSHA256(h) {
			return fmt.Errorf("invalid preload manifestHash %q", h)
		}
	}
	if _, err := o.ledger.BumpDeviceGeneration(deviceID); err != nil {
		return err
	}
	cp := append([]string(nil), hashes...)
	o.mu.Lock()
	o.preload[deviceID] = cp
	o.mu.Unlock()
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
		if _, active := o.creds[seat.DeviceID]; !active {
			o.mu.RUnlock()
			return core.ShowSession{}, fmt.Errorf("%w: device %s is not enrolled/active", ErrPrecondition, seat.DeviceID)
		}
		te, ok := o.telemetry[seat.DeviceID]
		if !ok || now.Sub(te.receivedAt) > o.telemetryTTL {
			o.mu.RUnlock()
			return core.ShowSession{}, fmt.Errorf("%w: device %s telemetry missing or stale", ErrPrecondition, seat.DeviceID)
		}
		if te.data.TrackingHealth != "ready" {
			o.mu.RUnlock()
			return core.ShowSession{}, fmt.Errorf("%w: device %s trackingHealth=%s (must be ready)", ErrPrecondition, seat.DeviceID, te.data.TrackingHealth)
		}
		if !hasRuntime(te.data.InstalledRuntimes, cart.Runtime) {
			o.mu.RUnlock()
			return core.ShowSession{}, fmt.Errorf("%w: device %s missing runtime %s@%s", ErrPrecondition, seat.DeviceID, cart.Runtime.RuntimeKind, cart.Runtime.RuntimeVersion)
		}
		if zone.AnchorCapability == "shared_venue_origin" && te.data.TrackingMapID != zone.TrackingMapID {
			o.mu.RUnlock()
			return core.ShowSession{}, fmt.Errorf("%w: device %s trackingMapId=%q != zone %q", ErrPrecondition, seat.DeviceID, te.data.TrackingMapID, zone.TrackingMapID)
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
	sessions, err := o.ledger.ListSessions()
	if err != nil {
		return nil, nil, err
	}
	for i := range sessions {
		s := &sessions[i]
		switch s.Status {
		case "staging", "ready_barrier", "running", "paused", "ending":
			for j := range s.Seats {
				if s.Seats[j].DeviceID == deviceID {
					return s, &s.Seats[j], nil
				}
			}
		}
	}
	return nil, nil, nil
}

func (o *Orchestrator) isLatchedForDevice(deviceID, zoneID string) (bool, error) {
	latches, err := o.ledger.ListSafetyLatches()
	if err != nil {
		return false, err
	}
	for _, lat := range latches {
		if !lat.Active {
			continue
		}
		if lat.Scope == "venue" {
			return true, nil
		}
		if lat.Scope == "zone" && zoneID != "" && lat.TargetID == zoneID {
			return true, nil
		}
		if lat.Scope == "device" && lat.TargetID == deviceID {
			return true, nil
		}
	}
	return false, nil
}

func (o *Orchestrator) DesiredStateFor(deviceID string) (core.DeviceDesiredState, error) {
	gen, err := o.ledger.EnsureDeviceGeneration(deviceID)
	if err != nil {
		return core.DeviceDesiredState{}, err
	}
	ses, seat, err := o.findActiveSessionForDevice(deviceID)
	if err != nil {
		return core.DeviceDesiredState{}, err
	}
	zoneID := ""
	if ses != nil {
		zoneID = ses.ZoneID
	}
	latched, err := o.isLatchedForDevice(deviceID, zoneID)
	if err != nil {
		return core.DeviceDesiredState{}, err
	}

	o.mu.RLock()
	preload := append([]string(nil), o.preload[deviceID]...)
	now := o.now().UTC().Format(time.RFC3339)
	o.mu.RUnlock()

	if latched {
		return core.DeviceDesiredState{
			DeviceID:   deviceID,
			HostEpoch:  o.ledger.HostEpoch(),
			Generation: gen,
			Mode:       "emergency_stop",
			UpdatedAt:  now,
		}, nil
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
				DeviceID:              deviceID,
				HostEpoch:             o.ledger.HostEpoch(),
				Generation:            gen,
				Mode:                  "stage",
				SessionID:             ses.SessionID,
				SeatIndex:             &seatIdx,
				ExperienceID:          ses.ExperienceID,
				ReleaseID:             ses.ReleaseID,
				ManifestHash:          ses.ManifestHash,
				ZoneID:                ses.ZoneID,
				ScenePlacement:        seat.ScenePlacement,
				Locale:                effLocale,
				PreloadManifestHashes: preload,
				LeaseDurationMs:       &lease,
				UpdatedAt:             now,
			}, nil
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
			}, nil
		case "paused":
			return core.DeviceDesiredState{
				DeviceID:              deviceID,
				HostEpoch:             o.ledger.HostEpoch(),
				Generation:            gen,
				Mode:                  "paused",
				SessionID:             ses.SessionID,
				SeatIndex:             &seatIdx,
				ExperienceID:          ses.ExperienceID,
				ReleaseID:             ses.ReleaseID,
				ManifestHash:          ses.ManifestHash,
				ZoneID:                ses.ZoneID,
				ScenePlacement:        seat.ScenePlacement,
				Locale:                effLocale,
				PreloadManifestHashes: preload,
				LeaseDurationMs:       &lease,
				UpdatedAt:             now,
			}, nil
		}
	}

	return core.DeviceDesiredState{
		DeviceID:              deviceID,
		HostEpoch:             o.ledger.HostEpoch(),
		Generation:            gen,
		Mode:                  "idle",
		PreloadManifestHashes: preload,
		UpdatedAt:             now,
	}, nil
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
		o.mu.Lock()
		if o.ready[ses.SessionID] == nil {
			o.ready[ses.SessionID] = map[string]string{}
		}
		o.ready[ses.SessionID][obs.DeviceID] = stamp
		allReady := true
		for _, seat := range ses.Seats {
			if _, ok := o.ready[ses.SessionID][seat.DeviceID]; !ok {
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
	o.mu.RLock()
	_, active := o.creds[toDeviceID]
	o.mu.RUnlock()
	if !active {
		return core.ShowSession{}, fmt.Errorf("%w: replacement device %s not enrolled/active", ErrPrecondition, toDeviceID)
	}
	return o.ledger.HotSwapSeat(sessionID, seatIndex, fromDeviceID, toDeviceID, reason)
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

	for i := range views {
		if d, err := o.DesiredStateFor(views[i].Registration.DeviceID); err == nil {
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
