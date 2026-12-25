package core

// CartridgeManifest wraps an immutable ExperienceCartridge with schemaVersion.
type CartridgeManifest struct {
	SchemaVersion string              `json:"schemaVersion"`
	Cartridge     ExperienceCartridge `json:"cartridge"`
}

// ContentBlob describes a single content-addressed asset entry in a cartridge.
type ContentBlob struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

// RuntimeTarget names a runtime family and stable Runtime ABI version.
type RuntimeTarget struct {
	RuntimeKind    string `json:"runtimeKind"`
	RuntimeVersion string `json:"runtimeVersion"`
}

// SpaceRequirement describes minimum space and player count bounds.
type SpaceRequirement struct {
	MinWidthM         float64 `json:"minWidthM"`
	MinDepthM         float64 `json:"minDepthM"`
	AnchorRequirement string  `json:"anchorRequirement"`
	MinPlayers        int     `json:"minPlayers"`
	MaxPlayers        int     `json:"maxPlayers"`
}

// ExperienceCartridge is the canonical immutable cartridge contract.
type ExperienceCartridge struct {
	ExperienceID           string           `json:"experienceId"`
	ReleaseID              string           `json:"releaseId"`
	Title                  string            `json:"title"`
	SupportedLocales       []string          `json:"supportedLocales,omitempty"`
	LocalizedTitles        map[string]string `json:"localizedTitles,omitempty"`
	ManifestHash           string            `json:"manifestHash"`
	Runtime                RuntimeTarget    `json:"runtime"`
	Entrypoint             string           `json:"entrypoint"`
	InteractionModel       string           `json:"interactionModel"`
	NominalDurationSeconds int              `json:"nominalDurationSeconds"`
	SpaceRequirement       SpaceRequirement `json:"spaceRequirement"`
	Assets                 []ContentBlob    `json:"assets"`
}

// InstalledRuntime reports an installed runtime family and stable ABI version.
type InstalledRuntime struct {
	RuntimeKind    string `json:"runtimeKind"`
	RuntimeVersion string `json:"runtimeVersion"`
}

// SpaceZone describes a physical bay or shared tracking hall.
type SpaceZone struct {
	ZoneID                string  `json:"zoneId"`
	Label                 string  `json:"label"`
	WidthM                float64 `json:"widthM"`
	DepthM                float64 `json:"depthM"`
	AnchorCapability      string  `json:"anchorCapability"`
	TrackingMapID         string  `json:"trackingMapId,omitempty"`
	MaxConcurrentHeadsets int     `json:"maxConcurrentHeadsets"`
}

// HeadsetRegistration is the durable static enrollment identity of a headset.
type HeadsetRegistration struct {
	DeviceID              string `json:"deviceId"`
	HardwareProfile       string `json:"hardwareProfile"`
	CredentialFingerprint string `json:"credentialFingerprint"`
	Status                string `json:"status"`
	RevokedAt             string `json:"revokedAt,omitempty"`
	EnrolledAt            string `json:"enrolledAt"`
}

// DeviceTelemetry is the ephemeral monotonic-clock heartbeat cache from a headset.
type DeviceTelemetry struct {
	DeviceID             string             `json:"deviceId"`
	BootID               string             `json:"bootId"`
	UptimeMs             int64              `json:"uptimeMs"`
	InstalledRuntimes    []InstalledRuntime `json:"installedRuntimes"`
	BatteryPercent       int                `json:"batteryPercent"`
	FreeStorageBytes     int64              `json:"freeStorageBytes"`
	TrackingMapID        string             `json:"trackingMapId,omitempty"`
	TrackingHealth       string             `json:"trackingHealth"`
	NetworkHealth        string             `json:"networkHealth"`
	CachedManifestHashes []string           `json:"cachedManifestHashes"`
}

// SafetyLatch is the durable emergency-stop control Truth.
type SafetyLatch struct {
	LatchID   string `json:"latchId"`
	Scope     string `json:"scope"`
	TargetID  string `json:"targetId,omitempty"`
	Active    bool   `json:"active"`
	Reason    string `json:"reason"`
	UpdatedAt string `json:"updatedAt"`
}

// Position3M represents a 3D point in OpenXR right-handed meters (+Y up, -Z forward).
type Position3M struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

// ScenePlacement represents a stage offset and yaw in [0, 360).
type ScenePlacement struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Z      float64 `json:"z"`
	YawDeg float64 `json:"yawDeg"`
}

// SeatAssignment binds a logical player seat index to a physical deviceId.
type SeatAssignment struct {
	SeatIndex      int             `json:"seatIndex"`
	DeviceID       string          `json:"deviceId"`
	ScenePlacement *ScenePlacement `json:"scenePlacement,omitempty"`
	Locale         string          `json:"locale,omitempty"`
}

// SeatSwapEvent records a runtime hot-swap of one seat between two headsets.
type SeatSwapEvent struct {
	SeatIndex    int    `json:"seatIndex"`
	FromDeviceID string `json:"fromDeviceId"`
	ToDeviceID   string `json:"toDeviceId"`
	SwappedAt    string `json:"swappedAt"`
	Reason       string `json:"reason"`
}

// ShowSession is the single runtime session Truth.
type ShowSession struct {
	SessionID    string           `json:"sessionId"`
	GrantIDs     []string         `json:"grantIds"`
	ZoneID       string           `json:"zoneId"`
	ExperienceID string           `json:"experienceId"`
	ReleaseID    string           `json:"releaseId"`
	ManifestHash string           `json:"manifestHash"`
	Status       string           `json:"status"`
	Seats        []SeatAssignment `json:"seats"`
	Locale       string           `json:"locale,omitempty"`
	SwapHistory  []SeatSwapEvent  `json:"swapHistory"`
	StartedAt    string           `json:"startedAt,omitempty"`
	CreatedAt    string           `json:"createdAt"`
	UpdatedAt    string           `json:"updatedAt"`
}

// DeviceDesiredState is materialized by the host and ordered by (hostEpoch, generation).
type DeviceDesiredState struct {
	DeviceID              string          `json:"deviceId"`
	HostEpoch             int64           `json:"hostEpoch"`
	Generation            int64           `json:"generation"`
	Mode                  string          `json:"mode"`
	SessionID             string          `json:"sessionId,omitempty"`
	SeatIndex             *int            `json:"seatIndex,omitempty"`
	ExperienceID          string          `json:"experienceId,omitempty"`
	ReleaseID             string          `json:"releaseId,omitempty"`
	ManifestHash          string          `json:"manifestHash,omitempty"`
	ZoneID                string          `json:"zoneId,omitempty"`
	ScenePlacement        *ScenePlacement `json:"scenePlacement,omitempty"`
	Locale                string          `json:"locale,omitempty"`
	PreloadManifestHashes []string        `json:"preloadManifestHashes,omitempty"`
	LeaseDurationMs       *int64          `json:"leaseDurationMs,omitempty"`
	UpdatedAt             string          `json:"updatedAt"`
}

// LeaseRenewalFrame refreshes a headset's monotonic lease without incrementing generation.
type LeaseRenewalFrame struct {
	DeviceID        string `json:"deviceId"`
	HostEpoch       int64  `json:"hostEpoch"`
	Generation      int64  `json:"generation"`
	LeaseDurationMs int64  `json:"leaseDurationMs"`
}

// DeviceObservedState reports a headset's latest applied epoch/generation and mode.
type DeviceObservedState struct {
	DeviceID           string `json:"deviceId"`
	BootID             string `json:"bootId"`
	UptimeMs           int64  `json:"uptimeMs"`
	AppliedHostEpoch   int64  `json:"appliedHostEpoch"`
	AppliedGeneration  int64  `json:"appliedGeneration"`
	Mode               string `json:"mode"`
	ActiveSessionID    string `json:"activeSessionId,omitempty"`
	ActiveManifestHash string `json:"activeManifestHash,omitempty"`
	CompletedSessionID string `json:"completedSessionId,omitempty"`
	ErrorCode          string `json:"errorCode,omitempty"`
	ErrorDetail        string `json:"errorDetail,omitempty"`
}

// DevicePoseFrame is an ephemeral uplink headset pose frame.
type DevicePoseFrame struct {
	DeviceID       string     `json:"deviceId"`
	StreamEpoch    uint32     `json:"streamEpoch"`
	AnchorMode     string     `json:"anchorMode"`
	TrackingMapID  string     `json:"trackingMapId,omitempty"`
	Seq            uint32     `json:"seq"`
	UptimeMs       uint64     `json:"uptimeMs"`
	PositionM      Position3M `json:"positionM"`
	HeadingDeg     float64    `json:"headingDeg"`
	TrackingState  string     `json:"trackingState"`
	BoundaryStatus string     `json:"boundaryStatus"`
}

// NearbyPeerPose is a spatially culled peer pose inside a SafetyProximityFrame.
type NearbyPeerPose struct {
	PeerDeviceID      string     `json:"peerDeviceId"`
	PositionM         Position3M `json:"positionM"`
	PeerTrackingState string     `json:"peerTrackingState"`
}

// SafetyProximityFrame is an ephemeral downlink safety proximity frame.
type SafetyProximityFrame struct {
	DeviceID      string           `json:"deviceId"`
	TrackingMapID string           `json:"trackingMapId"`
	Seq           uint32           `json:"seq"`
	TimestampMs   uint64           `json:"timestampMs"`
	ProximityRisk string           `json:"proximityRisk"`
	NearbyPeers   []NearbyPeerPose `json:"nearbyPeers"`
}

// MoneyAmount represents a currency value in integer minor units and ISO 4217 code.
type MoneyAmount struct {
	MinorUnits int64  `json:"minorUnits"`
	Currency   string `json:"currency"`
}

// AccessGrant is a device-agnostic access entitlement.
type AccessGrant struct {
	GrantID          string       `json:"grantId"`
	Issuer           string       `json:"issuer"`
	ExperienceID     string       `json:"experienceId"`
	ReleaseID        string       `json:"releaseId,omitempty"`
	SeatCount        int          `json:"seatCount"`
	ExternalOrderRef string       `json:"externalOrderRef,omitempty"`
	Price            *MoneyAmount `json:"price,omitempty"`
	Status           string       `json:"status"`
	IssuedAt         string       `json:"issuedAt"`
	ExpiresAt        string       `json:"expiresAt"`
}

// SeatSwapAudit records an immutable swap entry inside ClosureRecord.
type SeatSwapAudit struct {
	SeatIndex    int    `json:"seatIndex"`
	FromDeviceID string `json:"fromDeviceId"`
	ToDeviceID   string `json:"toDeviceId"`
	SwappedAt    string `json:"swappedAt"`
	Reason       string `json:"reason"`
}

// ClosureRecord is an append-only immutable session ledger entry.
type ClosureRecord struct {
	RecordID               string          `json:"recordId"`
	SessionID              string          `json:"sessionId"`
	GrantIDs               []string        `json:"grantIds"`
	ZoneID                 string          `json:"zoneId"`
	ExperienceID           string          `json:"experienceId"`
	ReleaseID              string          `json:"releaseId"`
	ManifestHash           string          `json:"manifestHash"`
	ParticipatingDeviceIDs []string        `json:"participatingDeviceIds"`
	SeatSwaps              []SeatSwapAudit `json:"seatSwaps"`
	Outcome                string          `json:"outcome"`
	StartedAt              string          `json:"startedAt"`
	EndedAt                string          `json:"endedAt"`
	SettledAmount          *MoneyAmount    `json:"settledAmount,omitempty"`
	FaultSummary           string          `json:"faultSummary,omitempty"`
}
