package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	// SafeRelPathRE matches the RE2-safe relative path pattern in contracts/experience-cartridge.schema.json.
	SafeRelPathRE = regexp.MustCompile(`^(?:[A-Za-z0-9_-][A-Za-z0-9._-]*|\.[A-Za-z0-9_-][A-Za-z0-9._-]*|\.\.[A-Za-z0-9_-][A-Za-z0-9._-]*)(?:/(?:[A-Za-z0-9_-][A-Za-z0-9._-]*|\.[A-Za-z0-9_-][A-Za-z0-9._-]*|\.\.[A-Za-z0-9_-][A-Za-z0-9._-]*))*$`)
	SHA256RE      = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	CurrencyRE    = regexp.MustCompile(`^[A-Z]{3}$`)
	LocaleRE      = regexp.MustCompile(`^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$`)
	RFC3339RE     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$`)
)

func hasNewline(s string) bool {
	return strings.ContainsAny(s, "\r\n")
}

func IsSafeRelPath(s string) bool {
	return s != "" && !hasNewline(s) && SafeRelPathRE.MatchString(s)
}

func IsSHA256(s string) bool {
	return !hasNewline(s) && SHA256RE.MatchString(s)
}

func IsCurrency(s string) bool {
	return !hasNewline(s) && CurrencyRE.MatchString(s)
}

func IsLocale(s string) bool {
	return !hasNewline(s) && LocaleRE.MatchString(s)
}

func IsRFC3339(s string) bool {
	if hasNewline(s) || !RFC3339RE.MatchString(s) {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// canonicalMarshalJSON emits deterministic RFC 8785-style compact UTF-8 JSON with sorted keys and no HTML escaping.
func canonicalMarshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	var generic any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&generic); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := writeCanonical(&out, generic); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeJSONString(buf *bytes.Buffer, s string) error {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	buf.Write(bytes.TrimSuffix(tmp.Bytes(), []byte("\n")))
	return nil
}

func writeCanonical(buf *bytes.Buffer, v any) error {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeJSONString(buf, k); err != nil {
				return err
			}
			buf.WriteByte(':')
			if err := writeCanonical(buf, t[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, elem := range t {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, elem); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case string:
		return writeJSONString(buf, t)
	case json.Number:
		f, err := t.Float64()
		if err != nil || !isFinite(f) {
			return fmt.Errorf("invalid JSON number %q", t.String())
		}
		// Normalize -0 and match compact JSON number representation.
		if f == 0 {
			buf.WriteByte('0')
			return nil
		}
		if i, err := t.Int64(); err == nil {
			fmt.Fprintf(buf, "%d", i)
			return nil
		}
		b, err := json.Marshal(f)
		if err != nil {
			return err
		}
		buf.Write(b)
	case bool:
		if t {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case nil:
		buf.WriteString("null")
	default:
		return fmt.Errorf("unsupported canonical JSON type %T", v)
	}
	return nil
}

// ComputeManifestHash computes the canonical sha256: digest of ExperienceCartridge excluding ManifestHash.
func ComputeManifestHash(c ExperienceCartridge) (string, error) {
	if !isFinite(c.SpaceRequirement.MinWidthM) || !isFinite(c.SpaceRequirement.MinDepthM) {
		return "", errors.New("spaceRequirement dimensions must be finite numbers")
	}
	sortedAssets := make([]ContentBlob, len(c.Assets))
	copy(sortedAssets, c.Assets)
	sort.Slice(sortedAssets, func(i, j int) bool {
		return sortedAssets[i].Path < sortedAssets[j].Path
	})

	payload := map[string]any{
		"experienceId":           c.ExperienceID,
		"releaseId":              c.ReleaseID,
		"title":                  c.Title,
		"runtime":                c.Runtime,
		"entrypoint":             c.Entrypoint,
		"interactionModel":       c.InteractionModel,
		"nominalDurationSeconds": c.NominalDurationSeconds,
		"spaceRequirement":       c.SpaceRequirement,
		"assets":                 sortedAssets,
	}
	if len(c.SupportedLocales) > 0 {
		payload["supportedLocales"] = c.SupportedLocales
	}
	if len(c.LocalizedTitles) > 0 {
		payload["localizedTitles"] = c.LocalizedTitles
	}
	raw, err := canonicalMarshalJSON(payload)
	if err != nil {
		return "", fmt.Errorf("canonicalize cartridge: %w", err)
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// ValidateCartridge enforces schema, path, uniqueness, entrypoint, player-range, external size policy, and manifestHash.
func ValidateCartridge(c ExperienceCartridge, maxPackageBytes int64) error {
	if c.ExperienceID == "" || c.ReleaseID == "" || c.Title == "" {
		return errors.New("cartridge requires experienceId, releaseId, and title")
	}
	if c.SupportedLocales != nil && len(c.SupportedLocales) == 0 {
		return errors.New("supportedLocales must not be empty when present")
	}
	if len(c.SupportedLocales) > 0 {
		seenLoc := make(map[string]struct{}, len(c.SupportedLocales))
		for _, loc := range c.SupportedLocales {
			if !IsLocale(loc) {
				return fmt.Errorf("invalid supportedLocale %q", loc)
			}
			if _, dup := seenLoc[loc]; dup {
				return fmt.Errorf("duplicate supportedLocale %q", loc)
			}
			seenLoc[loc] = struct{}{}
		}
	}
	if c.LocalizedTitles != nil && len(c.LocalizedTitles) == 0 {
		return errors.New("localizedTitles must not be empty when present")
	}
	for loc, title := range c.LocalizedTitles {
		if !IsLocale(loc) {
			return fmt.Errorf("invalid localizedTitles key %q", loc)
		}
		if title == "" {
			return fmt.Errorf("empty localizedTitles value for %q", loc)
		}
	}
	if !IsSHA256(c.ManifestHash) {
		return fmt.Errorf("invalid manifestHash %q", c.ManifestHash)
	}
	if c.Runtime.RuntimeKind == "" || c.Runtime.RuntimeVersion == "" {
		return errors.New("runtime requires runtimeKind and runtimeVersion")
	}
	if !IsSafeRelPath(c.Entrypoint) {
		return fmt.Errorf("unsafe entrypoint path %q", c.Entrypoint)
	}
	if c.InteractionModel != "passive" && c.InteractionModel != "interactive" {
		return fmt.Errorf("invalid interactionModel %q", c.InteractionModel)
	}
	if c.NominalDurationSeconds < 1 {
		return errors.New("nominalDurationSeconds must be >= 1")
	}
	sr := c.SpaceRequirement
	if !isFinite(sr.MinWidthM) || sr.MinWidthM <= 0 || !isFinite(sr.MinDepthM) || sr.MinDepthM <= 0 {
		return errors.New("spaceRequirement minWidthM and minDepthM must be finite and > 0")
	}
	if sr.AnchorRequirement != "local_stage" && sr.AnchorRequirement != "shared_venue_origin" {
		return fmt.Errorf("invalid anchorRequirement %q", sr.AnchorRequirement)
	}
	if sr.MinPlayers < 1 || sr.MaxPlayers < 1 || sr.MinPlayers > sr.MaxPlayers {
		return fmt.Errorf("invalid player bounds min=%d max=%d", sr.MinPlayers, sr.MaxPlayers)
	}
	if len(c.Assets) == 0 {
		return errors.New("cartridge requires at least one asset")
	}
	seenPaths := make(map[string]struct{}, len(c.Assets))
	var totalBytes int64
	hasEntrypoint := false
	for _, a := range c.Assets {
		if !IsSafeRelPath(a.Path) {
			return fmt.Errorf("unsafe asset path %q", a.Path)
		}
		if _, dup := seenPaths[a.Path]; dup {
			return fmt.Errorf("duplicate asset path %q", a.Path)
		}
		seenPaths[a.Path] = struct{}{}
		if !IsSHA256(a.SHA256) {
			return fmt.Errorf("invalid asset sha256 %q for %q", a.SHA256, a.Path)
		}
		if a.Bytes < 0 {
			return fmt.Errorf("negative asset bytes for %q", a.Path)
		}
		totalBytes += a.Bytes
		if a.Path == c.Entrypoint {
			hasEntrypoint = true
		}
	}
	if !hasEntrypoint {
		return fmt.Errorf("entrypoint %q not found in assets[]", c.Entrypoint)
	}
	if maxPackageBytes > 0 && totalBytes > maxPackageBytes {
		return fmt.Errorf("package size %d exceeds maxPackageBytes policy %d", totalBytes, maxPackageBytes)
	}
	computed, err := ComputeManifestHash(c)
	if err != nil {
		return err
	}
	if computed != c.ManifestHash {
		return fmt.Errorf("manifestHash mismatch: declared %s != computed %s", c.ManifestHash, computed)
	}
	return nil
}

func ValidateSpaceZone(z SpaceZone) error {
	if z.ZoneID == "" || z.Label == "" {
		return errors.New("zone requires zoneId and label")
	}
	if !isFinite(z.WidthM) || z.WidthM <= 0 || !isFinite(z.DepthM) || z.DepthM <= 0 {
		return errors.New("zone widthM and depthM must be finite and > 0")
	}
	if z.MaxConcurrentHeadsets < 1 {
		return errors.New("zone maxConcurrentHeadsets must be >= 1")
	}
	switch z.AnchorCapability {
	case "shared_venue_origin":
		if z.TrackingMapID == "" {
			return errors.New("shared_venue_origin zone requires trackingMapId")
		}
	case "local_stage":
		if z.TrackingMapID != "" {
			return errors.New("local_stage zone forbids trackingMapId")
		}
	default:
		return fmt.Errorf("invalid anchorCapability %q", z.AnchorCapability)
	}
	return nil
}

func ValidateHeadsetRegistration(r HeadsetRegistration) error {
	if r.DeviceID == "" || r.HardwareProfile == "" {
		return errors.New("headset registration requires deviceId and hardwareProfile")
	}
	if !IsSHA256(r.CredentialFingerprint) {
		return fmt.Errorf("invalid credentialFingerprint %q", r.CredentialFingerprint)
	}
	if !IsRFC3339(r.EnrolledAt) {
		return fmt.Errorf("invalid enrolledAt %q", r.EnrolledAt)
	}
	switch r.Status {
	case "active":
		if r.RevokedAt != "" {
			return errors.New("active headset registration forbids revokedAt")
		}
	case "revoked":
		if !IsRFC3339(r.RevokedAt) {
			return fmt.Errorf("revoked headset registration requires RFC 3339 revokedAt, got %q", r.RevokedAt)
		}
	default:
		return fmt.Errorf("invalid headset status %q", r.Status)
	}
	return nil
}

func ValidateDeviceTelemetry(t DeviceTelemetry) error {
	if t.DeviceID == "" || t.BootID == "" {
		return errors.New("telemetry requires deviceId and bootId")
	}
	if t.UptimeMs < 0 {
		return errors.New("telemetry uptimeMs must be >= 0")
	}
	if t.BatteryPercent < 0 || t.BatteryPercent > 100 {
		return errors.New("telemetry batteryPercent must be in [0, 100]")
	}
	if t.FreeStorageBytes < 0 {
		return errors.New("telemetry freeStorageBytes must be >= 0")
	}
	if t.TrackingHealth != "ready" && t.TrackingHealth != "degraded" && t.TrackingHealth != "lost" {
		return fmt.Errorf("invalid trackingHealth %q", t.TrackingHealth)
	}
	if t.NetworkHealth != "ok" && t.NetworkHealth != "degraded" && t.NetworkHealth != "loss_high" {
		return fmt.Errorf("invalid networkHealth %q", t.NetworkHealth)
	}
	seenRt := make(map[string]struct{}, len(t.InstalledRuntimes))
	for _, rt := range t.InstalledRuntimes {
		if rt.RuntimeKind == "" || rt.RuntimeVersion == "" {
			return errors.New("installedRuntime requires runtimeKind and runtimeVersion")
		}
		key := rt.RuntimeKind + "\x00" + rt.RuntimeVersion
		if _, dup := seenRt[key]; dup {
			return fmt.Errorf("duplicate installedRuntime %s@%s", rt.RuntimeKind, rt.RuntimeVersion)
		}
		seenRt[key] = struct{}{}
	}
	seenHash := make(map[string]struct{}, len(t.CachedManifestHashes))
	for _, h := range t.CachedManifestHashes {
		if !IsSHA256(h) {
			return fmt.Errorf("invalid cached manifestHash %q", h)
		}
		if _, dup := seenHash[h]; dup {
			return fmt.Errorf("duplicate cached manifestHash %q", h)
		}
		seenHash[h] = struct{}{}
	}
	return nil
}

func ValidateSafetyLatch(l SafetyLatch) error {
	if l.LatchID == "" || l.Reason == "" {
		return errors.New("safety latch requires latchId and reason")
	}
	if !IsRFC3339(l.UpdatedAt) {
		return fmt.Errorf("invalid latch updatedAt %q", l.UpdatedAt)
	}
	switch l.Scope {
	case "venue":
		if l.TargetID != "" {
			return errors.New("venue safety latch forbids targetId")
		}
	case "zone", "device":
		if l.TargetID == "" {
			return fmt.Errorf("%s safety latch requires targetId", l.Scope)
		}
	default:
		return fmt.Errorf("invalid safety latch scope %q", l.Scope)
	}
	return nil
}

func ValidateShowSession(s ShowSession) error {
	if s.SessionID == "" || s.ZoneID == "" || s.ExperienceID == "" || s.ReleaseID == "" {
		return errors.New("show session missing required identifiers")
	}
	if !IsSHA256(s.ManifestHash) {
		return fmt.Errorf("invalid session manifestHash %q", s.ManifestHash)
	}
	if len(s.GrantIDs) == 0 {
		return errors.New("show session requires at least one grantId")
	}
	if len(s.Seats) == 0 {
		return errors.New("show session requires at least one seat")
	}
	if s.Locale != "" && !IsLocale(s.Locale) {
		return fmt.Errorf("invalid session locale %q", s.Locale)
	}
	seenGrants := make(map[string]struct{}, len(s.GrantIDs))
	for _, g := range s.GrantIDs {
		if g == "" {
			return errors.New("empty grantId in show session")
		}
		if _, dup := seenGrants[g]; dup {
			return fmt.Errorf("duplicate grantId %q in show session", g)
		}
		seenGrants[g] = struct{}{}
	}
	seenSeats := make(map[int]struct{}, len(s.Seats))
	seenDevs := make(map[string]struct{}, len(s.Seats))
	for _, seat := range s.Seats {
		if seat.SeatIndex < 0 || seat.DeviceID == "" {
			return errors.New("invalid seat assignment")
		}
		if _, dup := seenSeats[seat.SeatIndex]; dup {
			return fmt.Errorf("duplicate seatIndex %d", seat.SeatIndex)
		}
		if _, dup := seenDevs[seat.DeviceID]; dup {
			return fmt.Errorf("duplicate seat deviceId %q", seat.DeviceID)
		}
		seenSeats[seat.SeatIndex] = struct{}{}
		seenDevs[seat.DeviceID] = struct{}{}
		if seat.ScenePlacement != nil {
			if err := ValidateScenePlacement(*seat.ScenePlacement); err != nil {
				return err
			}
		}
		if seat.Locale != "" && !IsLocale(seat.Locale) {
			return fmt.Errorf("invalid seat locale %q", seat.Locale)
		}
	}
	for _, sw := range s.SwapHistory {
		if sw.FromDeviceID == "" || sw.ToDeviceID == "" || sw.FromDeviceID == sw.ToDeviceID {
			return errors.New("invalid seat swap devices")
		}
		if sw.SeatIndex < 0 || sw.Reason == "" || !IsRFC3339(sw.SwappedAt) {
			return errors.New("invalid seat swap event")
		}
	}
	if !IsRFC3339(s.CreatedAt) || !IsRFC3339(s.UpdatedAt) {
		return errors.New("show session requires RFC 3339 createdAt and updatedAt")
	}
	switch s.Status {
	case "staging", "ready_barrier", "aborted":
		if s.StartedAt != "" {
			return fmt.Errorf("session status %q forbids startedAt", s.Status)
		}
	case "running", "paused", "ending", "closed":
		if !IsRFC3339(s.StartedAt) {
			return fmt.Errorf("session status %q requires RFC 3339 startedAt", s.Status)
		}
	default:
		return fmt.Errorf("invalid session status %q", s.Status)
	}
	return nil
}

func ValidateScenePlacement(p ScenePlacement) error {
	if !isFinite(p.X) || !isFinite(p.Y) || !isFinite(p.Z) || !isFinite(p.YawDeg) {
		return errors.New("scenePlacement values must be finite")
	}
	if p.YawDeg < 0 || p.YawDeg >= 360 {
		return fmt.Errorf("scenePlacement yawDeg %v out of [0, 360)", p.YawDeg)
	}
	return nil
}

func ValidateDeviceDesiredState(d DeviceDesiredState) error {
	if d.DeviceID == "" || d.HostEpoch < 1 || d.Generation < 1 {
		return errors.New("desired state requires deviceId, hostEpoch >= 1, and generation >= 1")
	}
	if !IsRFC3339(d.UpdatedAt) {
		return fmt.Errorf("invalid desired state updatedAt %q", d.UpdatedAt)
	}
	switch d.Mode {
	case "stage", "running", "paused":
		if d.SessionID == "" || d.SeatIndex == nil || *d.SeatIndex < 0 || d.ExperienceID == "" || d.ReleaseID == "" || !IsSHA256(d.ManifestHash) || d.ZoneID == "" {
			return fmt.Errorf("desired mode %q missing required session/cartridge fields", d.Mode)
		}
		if d.LeaseDurationMs == nil || *d.LeaseDurationMs < 1000 {
			return fmt.Errorf("desired mode %q requires leaseDurationMs >= 1000", d.Mode)
		}
		if d.Mode == "running" && len(d.PreloadManifestHashes) > 0 {
			return errors.New("desired mode running forbids preloadManifestHashes")
		}
		if d.ScenePlacement != nil {
			if err := ValidateScenePlacement(*d.ScenePlacement); err != nil {
				return err
			}
		}
		if d.Locale != "" && !IsLocale(d.Locale) {
			return fmt.Errorf("invalid desired locale %q", d.Locale)
		}
	case "idle", "emergency_stop":
		if d.SessionID != "" || d.SeatIndex != nil || d.ExperienceID != "" || d.ReleaseID != "" || d.ManifestHash != "" || d.ZoneID != "" || d.ScenePlacement != nil || d.Locale != "" || d.LeaseDurationMs != nil {
			return fmt.Errorf("desired mode %q forbids session and lease fields", d.Mode)
		}
		if d.Mode == "emergency_stop" && len(d.PreloadManifestHashes) > 0 {
			return errors.New("desired mode emergency_stop forbids preloadManifestHashes")
		}
	default:
		return fmt.Errorf("invalid desired mode %q", d.Mode)
	}
	seenPreload := make(map[string]struct{}, len(d.PreloadManifestHashes))
	for _, h := range d.PreloadManifestHashes {
		if !IsSHA256(h) {
			return fmt.Errorf("invalid preload manifestHash %q", h)
		}
		if _, dup := seenPreload[h]; dup {
			return fmt.Errorf("duplicate preload manifestHash %q", h)
		}
		seenPreload[h] = struct{}{}
	}
	return nil
}

func ValidateDeviceObservedState(o DeviceObservedState) error {
	if o.DeviceID == "" || o.BootID == "" || o.UptimeMs < 0 || o.AppliedHostEpoch < 0 || o.AppliedGeneration < 0 {
		return errors.New("observed state missing required identifiers or negative monotonic counters")
	}
	switch o.Mode {
	case "staging", "ready", "running", "paused":
		if o.ActiveSessionID == "" || !IsSHA256(o.ActiveManifestHash) {
			return fmt.Errorf("observed mode %q requires activeSessionId and activeManifestHash", o.Mode)
		}
	case "fault":
		if o.ErrorCode == "" {
			return errors.New("observed mode fault requires errorCode")
		}
	case "completed":
		if o.CompletedSessionID == "" {
			return errors.New("observed mode completed requires completedSessionId")
		}
	case "idle", "emergency_stop":
	default:
		return fmt.Errorf("invalid observed mode %q", o.Mode)
	}
	return nil
}

func ValidateDevicePoseFrame(f DevicePoseFrame) error {
	if f.DeviceID == "" || f.StreamEpoch < 1 {
		return errors.New("pose frame requires deviceId and streamEpoch >= 1")
	}
	switch f.AnchorMode {
	case "shared_venue_origin":
		if f.TrackingMapID == "" {
			return errors.New("shared_venue_origin pose frame requires trackingMapId")
		}
	case "local_stage":
		if f.TrackingMapID != "" {
			return errors.New("local_stage pose frame forbids trackingMapId")
		}
	default:
		return fmt.Errorf("invalid anchorMode %q", f.AnchorMode)
	}
	if !isFinite(f.PositionM.X) || !isFinite(f.PositionM.Y) || !isFinite(f.PositionM.Z) {
		return errors.New("pose positionM values must be finite")
	}
	if !isFinite(f.HeadingDeg) || f.HeadingDeg < 0 || f.HeadingDeg >= 360 {
		return fmt.Errorf("pose headingDeg %v out of [0, 360)", f.HeadingDeg)
	}
	if f.TrackingState != "ready" && f.TrackingState != "degraded" && f.TrackingState != "lost" {
		return fmt.Errorf("invalid trackingState %q", f.TrackingState)
	}
	if f.BoundaryStatus != "ok" && f.BoundaryStatus != "near_wall" && f.BoundaryStatus != "out_of_bounds" {
		return fmt.Errorf("invalid boundaryStatus %q", f.BoundaryStatus)
	}
	return nil
}

func ValidateMoneyAmount(m MoneyAmount) error {
	if m.MinorUnits < 0 {
		return errors.New("money minorUnits must be >= 0")
	}
	if !IsCurrency(m.Currency) {
		return fmt.Errorf("invalid ISO 4217 currency %q", m.Currency)
	}
	return nil
}

func ValidateAccessGrant(g AccessGrant) error {
	if g.GrantID == "" || g.Issuer == "" || g.ExperienceID == "" {
		return errors.New("access grant requires grantId, issuer, and experienceId")
	}
	if g.SeatCount < 1 {
		return errors.New("access grant seatCount must be >= 1")
	}
	if g.Price != nil {
		if err := ValidateMoneyAmount(*g.Price); err != nil {
			return err
		}
	}
	switch g.Status {
	case "issued", "reserved", "redeemed", "revoked", "expired":
	default:
		return fmt.Errorf("invalid access grant status %q", g.Status)
	}
	if !IsRFC3339(g.IssuedAt) || !IsRFC3339(g.ExpiresAt) {
		return errors.New("access grant requires RFC 3339 issuedAt and expiresAt")
	}
	return nil
}

func ValidateClosureRecord(r ClosureRecord) error {
	if r.RecordID == "" || r.SessionID == "" || r.ZoneID == "" || r.ExperienceID == "" || r.ReleaseID == "" {
		return errors.New("closure record missing required identifiers")
	}
	if !IsSHA256(r.ManifestHash) {
		return fmt.Errorf("invalid closure manifestHash %q", r.ManifestHash)
	}
	if len(r.GrantIDs) == 0 || len(r.ParticipatingDeviceIDs) == 0 {
		return errors.New("closure record requires non-empty grantIds and participatingDeviceIds")
	}
	seenGrants := make(map[string]struct{}, len(r.GrantIDs))
	for _, g := range r.GrantIDs {
		if g == "" {
			return errors.New("closure record contains empty grantId")
		}
		if _, dup := seenGrants[g]; dup {
			return fmt.Errorf("duplicate grantId %q in closure record", g)
		}
		seenGrants[g] = struct{}{}
	}
	seenParts := make(map[string]struct{}, len(r.ParticipatingDeviceIDs))
	for _, d := range r.ParticipatingDeviceIDs {
		if d == "" {
			return errors.New("closure record contains empty participatingDeviceId")
		}
		if _, dup := seenParts[d]; dup {
			return fmt.Errorf("duplicate participatingDeviceId %q in closure record", d)
		}
		seenParts[d] = struct{}{}
	}
	for _, sw := range r.SeatSwaps {
		if sw.FromDeviceID == "" || sw.ToDeviceID == "" || sw.FromDeviceID == sw.ToDeviceID {
			return errors.New("invalid seat swap devices in closure record")
		}
		if sw.SeatIndex < 0 || sw.Reason == "" || !IsRFC3339(sw.SwappedAt) {
			return errors.New("invalid seat swap event in closure record")
		}
	}
	if !IsRFC3339(r.StartedAt) || !IsRFC3339(r.EndedAt) {
		return errors.New("closure record requires RFC 3339 startedAt and endedAt")
	}
	switch r.Outcome {
	case "completed", "aborted":
	case "faulted":
		if r.FaultSummary == "" {
			return errors.New("faulted closure record requires non-empty faultSummary")
		}
	default:
		return fmt.Errorf("invalid closure outcome %q", r.Outcome)
	}
	if r.SettledAmount != nil {
		if err := ValidateMoneyAmount(*r.SettledAmount); err != nil {
			return err
		}
	}
	return nil
}
