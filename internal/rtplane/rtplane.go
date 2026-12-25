package rtplane

import (
	"errors"
	"math"
	"net"
	"sort"
	"sync"
	"time"

	"github.com/chefzejia/spatialcue/internal/core"
)

const (
	gridCellSizeM   = 3.0
	proximityRadius = 3.0
	warningDistM    = 1.5
	criticalDistM   = 0.9
	stalePeerAfter  = 1000 * time.Millisecond
	evictPeerAfter  = 10 * time.Second
	MaxRoomKVBytes  = 1 << 20 // 1 MiB per room
)

var (
	ErrRoomNotFound = errors.New("session room not found")
	ErrKVQuota      = errors.New("session room KV exceeds 1 MiB limit")
)

type gridKey struct {
	cx, cz int
}

type peerEntry struct {
	deviceID       string
	streamEpoch    uint32
	lastSeq        uint32
	pose           core.DevicePoseFrame
	hostReceivedAt time.Time
	addr           *net.UDPAddr
	cell           gridKey
	inGrid         bool
}

// SafetyServer receives authenticated binary UDP DevicePoseFrames, indexes shared_venue_origin
// headsets in per-trackingMapId 2m×2m spatial grids, and replies with SafetyProximityFrames.
type SafetyServer struct {
	conn *net.UDPConn
	now  func() time.Time

	mu    sync.RWMutex
	keys  map[string][]byte
	peers map[string]*peerEntry
	grids map[string]map[gridKey]map[string]struct{}

	wg     sync.WaitGroup
	closed chan struct{}
	once   sync.Once
}

func NewSafetyServer(addr string) (*SafetyServer, error) {
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		return nil, err
	}
	return &SafetyServer{
		conn:   conn,
		now:    time.Now,
		keys:   map[string][]byte{},
		peers:  map[string]*peerEntry{},
		grids:  map[string]map[gridKey]map[string]struct{}{},
		closed: make(chan struct{}),
	}, nil
}

func (s *SafetyServer) Addr() string {
	return s.conn.LocalAddr().String()
}

func (s *SafetyServer) SetClock(fn func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = fn
}

func (s *SafetyServer) SetDeviceKey(deviceID string, key []byte) {
	cp := append([]byte(nil), key...)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[deviceID] = cp
}

func (s *SafetyServer) RevokeDeviceKey(deviceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.keys, deviceID)
	if p, ok := s.peers[deviceID]; ok {
		s.removeFromGridLocked(p)
		delete(s.peers, deviceID)
	}
}

func (s *SafetyServer) Start() {
	s.wg.Add(1)
	go s.loop()
}

func (s *SafetyServer) Close() error {
	var err error
	s.once.Do(func() {
		close(s.closed)
		err = s.conn.Close()
	})
	s.wg.Wait()
	return err
}

func (s *SafetyServer) loop() {
	defer s.wg.Done()
	buf := make([]byte, core.MaxUDPPacketBytes+64)
	for {
		n, remote, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-s.closed:
				return
			default:
				continue
			}
		}
		reply, target, ok := s.HandlePacket(buf[:n], remote)
		if ok && target != nil {
			_, _ = s.conn.WriteToUDP(reply, target)
		}
	}
}

func cellOf(pos core.Position3M) gridKey {
	return gridKey{
		cx: int(math.Floor(pos.X / gridCellSizeM)),
		cz: int(math.Floor(pos.Z / gridCellSizeM)),
	}
}

func (s *SafetyServer) removeFromGridLocked(p *peerEntry) {
	if !p.inGrid {
		return
	}
	if cells, ok := s.grids[p.pose.TrackingMapID]; ok {
		if bucket, ok := cells[p.cell]; ok {
			delete(bucket, p.deviceID)
			if len(bucket) == 0 {
				delete(cells, p.cell)
			}
		}
		if len(cells) == 0 {
			delete(s.grids, p.pose.TrackingMapID)
		}
	}
	p.inGrid = false
}

func (s *SafetyServer) addToGridLocked(p *peerEntry, mapID string, cell gridKey) {
	cells, ok := s.grids[mapID]
	if !ok {
		cells = map[gridKey]map[string]struct{}{}
		s.grids[mapID] = cells
	}
	bucket, ok := cells[cell]
	if !ok {
		bucket = map[string]struct{}{}
		cells[cell] = bucket
	}
	bucket[p.deviceID] = struct{}{}
	p.cell = cell
	p.inGrid = true
}

func (s *SafetyServer) evictExpiredLocked(now time.Time) {
	for id, p := range s.peers {
		if now.Sub(p.hostReceivedAt) > evictPeerAfter {
			s.removeFromGridLocked(p)
			delete(s.peers, id)
		}
	}
}

// HandlePacket decodes, authenticates, updates the grid, and returns an encoded SafetyProximityFrame for shared_venue_origin.
func (s *SafetyServer) HandlePacket(pkt []byte, remote *net.UDPAddr) ([]byte, *net.UDPAddr, bool) {
	frame, err := core.DecodePoseFrame(pkt, func(deviceID string) ([]byte, bool) {
		s.mu.RLock()
		defer s.mu.RUnlock()
		k, ok := s.keys[deviceID]
		return k, ok
	})
	if err != nil {
		return nil, nil, false
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.keys[frame.DeviceID]
	if !ok {
		return nil, nil, false
	}
	now := s.now()
	s.evictExpiredLocked(now)
	entry, exists := s.peers[frame.DeviceID]
	if exists {
		if frame.StreamEpoch < entry.streamEpoch {
			return nil, nil, false
		}
		if frame.StreamEpoch == entry.streamEpoch && frame.Seq <= entry.lastSeq {
			return nil, nil, false
		}
		if entry.inGrid && (frame.AnchorMode != "shared_venue_origin" || entry.pose.TrackingMapID != frame.TrackingMapID || entry.cell != cellOf(frame.PositionM)) {
			s.removeFromGridLocked(entry)
		}
	} else {
		entry = &peerEntry{deviceID: frame.DeviceID}
		s.peers[frame.DeviceID] = entry
	}
	entry.streamEpoch = frame.StreamEpoch
	entry.lastSeq = frame.Seq
	entry.pose = frame
	entry.hostReceivedAt = now
	entry.addr = remote

	if frame.AnchorMode != "shared_venue_origin" {
		return nil, nil, false
	}
	newCell := cellOf(frame.PositionM)
	if !entry.inGrid {
		s.addToGridLocked(entry, frame.TrackingMapID, newCell)
	}

	type cand struct {
		peer core.NearbyPeerPose
		dist float64
	}
	var cands []cand
	cells := s.grids[frame.TrackingMapID]
	for dx := -1; dx <= 1; dx++ {
		for dz := -1; dz <= 1; dz++ {
			bucket := cells[gridKey{cx: newCell.cx + dx, cz: newCell.cz + dz}]
			for peerID := range bucket {
				if peerID == frame.DeviceID {
					continue
				}
				peer := s.peers[peerID]
				if peer == nil {
					continue
				}
				ddx := peer.pose.PositionM.X - frame.PositionM.X
				ddz := peer.pose.PositionM.Z - frame.PositionM.Z
				dist := math.Hypot(ddx, ddz)
				if dist > proximityRadius {
					continue
				}
				st := peer.pose.TrackingState
				if now.Sub(peer.hostReceivedAt) > stalePeerAfter {
					st = "stale"
				}
				cands = append(cands, cand{
					peer: core.NearbyPeerPose{
						PeerDeviceID:      peerID,
						PositionM:         peer.pose.PositionM,
						PeerTrackingState: st,
					},
					dist: dist,
				})
			}
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].dist != cands[j].dist {
			return cands[i].dist < cands[j].dist
		}
		return cands[i].peer.PeerDeviceID < cands[j].peer.PeerDeviceID
	})
	if len(cands) > core.MaxNearbyPeers {
		cands = cands[:core.MaxNearbyPeers]
	}

	risk := "none"
	nearby := make([]core.NearbyPeerPose, len(cands))
	for i, c := range cands {
		nearby[i] = c.peer
		if c.dist <= criticalDistM {
			risk = "critical"
		} else if risk != "critical" && (c.dist <= warningDistM || c.peer.PeerTrackingState == "lost" || c.peer.PeerTrackingState == "stale") {
			risk = "warning"
		}
	}

	prox := core.SafetyProximityFrame{
		DeviceID:      frame.DeviceID,
		TrackingMapID: frame.TrackingMapID,
		Seq:           frame.Seq,
		TimestampMs:   uint64(now.UnixMilli()),
		ProximityRisk: risk,
		NearbyPeers:   nearby,
	}
	encoded, err := core.EncodeProximityFrame(prox, key)
	if err != nil {
		return nil, nil, false
	}
	return encoded, remote, true
}

// LivePeerView is an ephemeral read-only snapshot of a headset's latest UDP pose for ops radar views.
type LivePeerView struct {
	DeviceID       string          `json:"deviceId"`
	AnchorMode     string          `json:"anchorMode"`
	TrackingMapID  string          `json:"trackingMapId,omitempty"`
	PositionM      core.Position3M `json:"positionM"`
	HeadingDeg     float64         `json:"headingDeg"`
	TrackingState  string          `json:"trackingState"`
	BoundaryStatus string          `json:"boundaryStatus"`
	Stale          bool            `json:"stale"`
	AgeMs          int64           `json:"ageMs"`
}

// LivePoses returns a sorted in-memory snapshot of all active UDP headset poses (never persisted).
func (s *SafetyServer) LivePoses() []LivePeerView {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.now()
	out := make([]LivePeerView, 0, len(s.peers))
	for _, p := range s.peers {
		age := now.Sub(p.hostReceivedAt)
		if age > evictPeerAfter {
			continue
		}
		if age < 0 {
			age = 0
		}
		out = append(out, LivePeerView{
			DeviceID:       p.deviceID,
			AnchorMode:     p.pose.AnchorMode,
			TrackingMapID:  p.pose.TrackingMapID,
			PositionM:      p.pose.PositionM,
			HeadingDeg:     p.pose.HeadingDeg,
			TrackingState:  p.pose.TrackingState,
			BoundaryStatus: p.pose.BoundaryStatus,
			Stale:          age > stalePeerAfter,
			AgeMs:          age.Milliseconds(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].DeviceID < out[j].DeviceID
	})
	return out
}

// EntityOwnership tracks versioned CAS ownership for a shared interactive object.
type EntityOwnership struct {
	Version   uint64 `json:"version"`
	OwnerSeat int    `json:"ownerSeat"`
}

// KVEntry holds a versioned value inside a Tier 1 Session Room blackboard.
type KVEntry struct {
	Version uint64 `json:"version"`
	Value   []byte `json:"value"`
}

// RoomSnapshot captures complete Tier 1 room state for mid-session hot-swap takeover.
type RoomSnapshot struct {
	SessionID        string                     `json:"sessionId"`
	Running          bool                       `json:"running"`
	SessionElapsedMs int64                      `json:"sessionElapsedMs"`
	Entities         map[string]EntityOwnership `json:"entities"`
	KV               map[string]KVEntry         `json:"kv"`
	KVBytes          int                        `json:"kvBytes"`
}

type sessionRoom struct {
	running       bool
	accumulatedMs int64
	startedAt     time.Time
	entities      map[string]EntityOwnership
	kv            map[string]KVEntry
	kvBytes       int
}

// RoomManager implements the engine-agnostic Tier 1 pure-data session rooms.
type RoomManager struct {
	mu    sync.RWMutex
	now   func() time.Time
	rooms map[string]*sessionRoom
}

func NewRoomManager() *RoomManager {
	return &RoomManager{
		now:   time.Now,
		rooms: map[string]*sessionRoom{},
	}
}

func (m *RoomManager) SetClock(fn func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = fn
}

func (m *RoomManager) EnsureRoom(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rooms[sessionID]; !ok {
		m.rooms[sessionID] = &sessionRoom{
			entities: map[string]EntityOwnership{},
			kv:       map[string]KVEntry{},
		}
	}
}

func (m *RoomManager) Start(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rooms[sessionID]
	if !ok {
		r = &sessionRoom{
			entities: map[string]EntityOwnership{},
			kv:       map[string]KVEntry{},
		}
		m.rooms[sessionID] = r
	}
	if !r.running {
		r.running = true
		r.startedAt = m.now()
	}
}

func (m *RoomManager) Pause(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rooms[sessionID]
	if !ok || !r.running {
		return
	}
	elapsed := m.now().Sub(r.startedAt).Milliseconds()
	if elapsed > 0 {
		r.accumulatedMs += elapsed
	}
	r.running = false
}

func (m *RoomManager) CloseRoom(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rooms, sessionID)
}

func (m *RoomManager) ClaimEntity(sessionID, entityID string, expectedVersion uint64, seatIndex int) (uint64, int, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rooms[sessionID]
	if !ok {
		return 0, -1, false, ErrRoomNotFound
	}
	cur := r.entities[entityID]
	if cur.Version != expectedVersion {
		return cur.Version, cur.OwnerSeat, false, nil
	}
	next := EntityOwnership{
		Version:   cur.Version + 1,
		OwnerSeat: seatIndex,
	}
	r.entities[entityID] = next
	return next.Version, next.OwnerSeat, true, nil
}

func (m *RoomManager) SetKV(sessionID, key string, value []byte) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rooms[sessionID]
	if !ok {
		return 0, ErrRoomNotFound
	}
	prev, existed := r.kv[key]
	prevSize := 0
	if existed {
		prevSize = len(prev.Value)
	}
	newTotal := r.kvBytes - prevSize + len(value)
	if !existed {
		newTotal += len(key)
	}
	if newTotal > MaxRoomKVBytes {
		return 0, ErrKVQuota
	}
	next := KVEntry{
		Version: prev.Version + 1,
		Value:   append([]byte(nil), value...),
	}
	r.kv[key] = next
	r.kvBytes = newTotal
	return next.Version, nil
}

func (m *RoomManager) Snapshot(sessionID string) (RoomSnapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.rooms[sessionID]
	if !ok {
		return RoomSnapshot{}, ErrRoomNotFound
	}
	elapsed := r.accumulatedMs
	if r.running {
		delta := m.now().Sub(r.startedAt).Milliseconds()
		if delta > 0 {
			elapsed += delta
		}
	}
	entities := make(map[string]EntityOwnership, len(r.entities))
	for k, v := range r.entities {
		entities[k] = v
	}
	kv := make(map[string]KVEntry, len(r.kv))
	for k, v := range r.kv {
		kv[k] = KVEntry{
			Version: v.Version,
			Value:   append([]byte(nil), v.Value...),
		}
	}
	return RoomSnapshot{
		SessionID:        sessionID,
		Running:          r.running,
		SessionElapsedMs: elapsed,
		Entities:         entities,
		KV:               kv,
		KVBytes:          r.kvBytes,
	}, nil
}
