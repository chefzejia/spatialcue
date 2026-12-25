package ledger

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/chefzejia/spatialcue/internal/core"
)

var (
	ErrNotFound          = errors.New("not found")
	ErrConflict          = errors.New("conflict")
	ErrLedgerCircuitOpen = errors.New("ledger write circuit breaker is open")
)

// Ledger owns all durable Truth and Control Truth inside a single SQLite WAL database.
type Ledger struct {
	db        *sql.DB
	hostEpoch int64

	mu             sync.RWMutex
	writeFaulted   bool
	writeFaultText string
}

// Open initializes the SQLite WAL database, ensures triggers exist, and atomically increments host_epoch.
func Open(path string) (*Ledger, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=FULL;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA busy_timeout=5000;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("apply %s: %w", p, err)
		}
	}

	if err := initSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}

	tx, err := db.Begin()
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := tx.Exec(`
		INSERT INTO host_meta(key, int_val) VALUES ('host_epoch', 1)
		ON CONFLICT(key) DO UPDATE SET int_val = int_val + 1
	`); err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		return nil, fmt.Errorf("bump host_epoch: %w", err)
	}
	var epoch int64
	if err := tx.QueryRow(`SELECT int_val FROM host_meta WHERE key = 'host_epoch'`).Scan(&epoch); err != nil {
		_ = tx.Rollback()
		_ = db.Close()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Ledger{db: db, hostEpoch: epoch}, nil
}

func initSchema(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS host_meta (
			key TEXT PRIMARY KEY,
			int_val INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS device_generations (
			device_id TEXT PRIMARY KEY,
			last_generation INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS space_zones (
			zone_id TEXT PRIMARY KEY,
			label TEXT NOT NULL,
			width_m REAL NOT NULL,
			depth_m REAL NOT NULL,
			anchor_capability TEXT NOT NULL,
			tracking_map_id TEXT,
			max_concurrent_headsets INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS cartridges (
			manifest_hash TEXT PRIMARY KEY,
			experience_id TEXT NOT NULL,
			release_id TEXT NOT NULL,
			manifest_json TEXT NOT NULL,
			registered_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS headset_registrations (
			device_id TEXT PRIMARY KEY,
			hardware_profile TEXT NOT NULL,
			credential_fingerprint TEXT NOT NULL,
			udp_key_hex TEXT NOT NULL,
			status TEXT NOT NULL,
			revoked_at TEXT,
			enrolled_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS safety_latches (
			latch_id TEXT PRIMARY KEY,
			scope TEXT NOT NULL,
			target_id TEXT,
			active INTEGER NOT NULL,
			reason TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS access_grants (
			grant_id TEXT PRIMARY KEY,
			issuer TEXT NOT NULL,
			experience_id TEXT NOT NULL,
			release_id TEXT,
			seat_count INTEGER NOT NULL,
			external_order_ref TEXT,
			price_minor_units INTEGER,
			price_currency TEXT,
			status TEXT NOT NULL,
			issued_at TEXT NOT NULL,
			expires_at TEXT NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_grants_issuer_order
			ON access_grants(issuer, external_order_ref)
			WHERE external_order_ref IS NOT NULL`,
		`CREATE TABLE IF NOT EXISTS show_sessions (
			session_id TEXT PRIMARY KEY,
			grant_ids_json TEXT NOT NULL,
			zone_id TEXT NOT NULL,
			experience_id TEXT NOT NULL,
			release_id TEXT NOT NULL,
			manifest_hash TEXT NOT NULL,
			status TEXT NOT NULL,
			seats_json TEXT NOT NULL,
			locale TEXT,
			swap_history_json TEXT NOT NULL,
			started_at TEXT,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS closure_ledger (
			record_id TEXT PRIMARY KEY,
			session_id TEXT UNIQUE NOT NULL,
			record_json TEXT NOT NULL,
			ended_at TEXT NOT NULL
		)`,
		`CREATE TRIGGER IF NOT EXISTS trg_closure_no_update
			BEFORE UPDATE ON closure_ledger
			BEGIN
				SELECT RAISE(ABORT, 'closure_ledger is append-only');
			END`,
		`CREATE TRIGGER IF NOT EXISTS trg_closure_no_delete
			BEFORE DELETE ON closure_ledger
			BEGIN
				SELECT RAISE(ABORT, 'closure_ledger is append-only');
			END`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			return fmt.Errorf("init schema: %w", err)
		}
	}
	return ensureSessionLocaleColumn(db)
}

func ensureSessionLocaleColumn(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(show_sessions)`)
	if err != nil {
		return fmt.Errorf("inspect show_sessions: %w", err)
	}
	hasLocale := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan show_sessions pragma: %w", err)
		}
		if name == "locale" {
			hasLocale = true
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if hasLocale {
		return nil
	}
	if _, err := db.Exec(`ALTER TABLE show_sessions ADD COLUMN locale TEXT`); err != nil {
		return fmt.Errorf("migrate show_sessions locale: %w", err)
	}
	return nil
}

func (l *Ledger) Close() error {
	return l.db.Close()
}

func (l *Ledger) HostEpoch() int64 {
	return l.hostEpoch
}

func (l *Ledger) CircuitStatus() (bool, string) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.writeFaulted, l.writeFaultText
}

func (l *Ledger) ClearCircuit() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.writeFaulted = false
	l.writeFaultText = ""
}

func (l *Ledger) tripCircuit(reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.writeFaulted = true
	l.writeFaultText = reason
}

func (l *Ledger) checkCircuit() error {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.writeFaulted {
		return fmt.Errorf("%w: %s", ErrLedgerCircuitOpen, l.writeFaultText)
	}
	return nil
}

func nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func nullString(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func nextGenerationTx(tx *sql.Tx, deviceID string) (int64, error) {
	if _, err := tx.Exec(`
		INSERT INTO device_generations(device_id, last_generation) VALUES (?, 1)
		ON CONFLICT(device_id) DO UPDATE SET last_generation = last_generation + 1
	`, deviceID); err != nil {
		return 0, err
	}
	var gen int64
	if err := tx.QueryRow(`SELECT last_generation FROM device_generations WHERE device_id = ?`, deviceID).Scan(&gen); err != nil {
		return 0, err
	}
	return gen, nil
}

// GetDeviceGeneration returns the current durable generation cursor (at least 1 after first bump).
func (l *Ledger) GetDeviceGeneration(deviceID string) (int64, error) {
	var gen int64
	err := l.db.QueryRow(`SELECT last_generation FROM device_generations WHERE device_id = ?`, deviceID).Scan(&gen)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return gen, err
}

// EnsureDeviceGeneration returns the persisted generation for deviceID, initializing it to 1 if absent.
func (l *Ledger) EnsureDeviceGeneration(deviceID string) (int64, error) {
	tx, err := l.db.Begin()
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO device_generations(device_id, last_generation) VALUES (?, 1)`, deviceID); err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	var gen int64
	if err := tx.QueryRow(`SELECT last_generation FROM device_generations WHERE device_id = ?`, deviceID).Scan(&gen); err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return gen, nil
}

func (l *Ledger) BumpDeviceGeneration(deviceID string) (int64, error) {
	tx, err := l.db.Begin()
	if err != nil {
		return 0, err
	}
	gen, err := nextGenerationTx(tx, deviceID)
	if err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return gen, nil
}

func (l *Ledger) UpsertZone(z core.SpaceZone) error {
	if err := core.ValidateSpaceZone(z); err != nil {
		return err
	}
	_, err := l.db.Exec(`
		INSERT INTO space_zones(zone_id, label, width_m, depth_m, anchor_capability, tracking_map_id, max_concurrent_headsets)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(zone_id) DO UPDATE SET
			label = excluded.label,
			width_m = excluded.width_m,
			depth_m = excluded.depth_m,
			anchor_capability = excluded.anchor_capability,
			tracking_map_id = excluded.tracking_map_id,
			max_concurrent_headsets = excluded.max_concurrent_headsets
	`, z.ZoneID, z.Label, z.WidthM, z.DepthM, z.AnchorCapability, nullString(z.TrackingMapID), z.MaxConcurrentHeadsets)
	return err
}

func (l *Ledger) GetZone(zoneID string) (core.SpaceZone, error) {
	var z core.SpaceZone
	var mapID sql.NullString
	err := l.db.QueryRow(`
		SELECT zone_id, label, width_m, depth_m, anchor_capability, tracking_map_id, max_concurrent_headsets
		FROM space_zones WHERE zone_id = ?
	`, zoneID).Scan(&z.ZoneID, &z.Label, &z.WidthM, &z.DepthM, &z.AnchorCapability, &mapID, &z.MaxConcurrentHeadsets)
	if errors.Is(err, sql.ErrNoRows) {
		return z, ErrNotFound
	}
	if err != nil {
		return z, err
	}
	z.TrackingMapID = mapID.String
	return z, nil
}

func (l *Ledger) ListZones() ([]core.SpaceZone, error) {
	rows, err := l.db.Query(`
		SELECT zone_id, label, width_m, depth_m, anchor_capability, tracking_map_id, max_concurrent_headsets
		FROM space_zones ORDER BY zone_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.SpaceZone{}
	for rows.Next() {
		var z core.SpaceZone
		var mapID sql.NullString
		if err := rows.Scan(&z.ZoneID, &z.Label, &z.WidthM, &z.DepthM, &z.AnchorCapability, &mapID, &z.MaxConcurrentHeadsets); err != nil {
			return nil, err
		}
		z.TrackingMapID = mapID.String
		out = append(out, z)
	}
	return out, rows.Err()
}

func (l *Ledger) RegisterCartridge(c core.ExperienceCartridge, maxPackageBytes int64) error {
	if err := core.ValidateCartridge(c, maxPackageBytes); err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = l.db.Exec(`
		INSERT INTO cartridges(manifest_hash, experience_id, release_id, manifest_json, registered_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(manifest_hash) DO NOTHING
	`, c.ManifestHash, c.ExperienceID, c.ReleaseID, string(raw), nowRFC3339())
	return err
}

func (l *Ledger) GetCartridge(manifestHash string) (core.ExperienceCartridge, error) {
	var raw string
	err := l.db.QueryRow(`SELECT manifest_json FROM cartridges WHERE manifest_hash = ?`, manifestHash).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return core.ExperienceCartridge{}, ErrNotFound
	}
	if err != nil {
		return core.ExperienceCartridge{}, err
	}
	var c core.ExperienceCartridge
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return core.ExperienceCartridge{}, err
	}
	return c, nil
}

func (l *Ledger) ListCartridges() ([]core.ExperienceCartridge, error) {
	rows, err := l.db.Query(`SELECT manifest_json FROM cartridges ORDER BY registered_at DESC, manifest_hash`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.ExperienceCartridge{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var c core.ExperienceCartridge
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (l *Ledger) EnrollHeadset(r core.HeadsetRegistration) ([]byte, error) {
	if r.Status == "" {
		r.Status = "active"
	}
	if r.EnrolledAt == "" {
		r.EnrolledAt = nowRFC3339()
	}
	if err := core.ValidateHeadsetRegistration(r); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	keyHex := hex.EncodeToString(key)

	tx, err := l.db.Begin()
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`
		INSERT INTO headset_registrations(device_id, hardware_profile, credential_fingerprint, udp_key_hex, status, revoked_at, enrolled_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			hardware_profile = excluded.hardware_profile,
			credential_fingerprint = excluded.credential_fingerprint,
			udp_key_hex = excluded.udp_key_hex,
			status = excluded.status,
			revoked_at = excluded.revoked_at,
			enrolled_at = excluded.enrolled_at
	`, r.DeviceID, r.HardwareProfile, r.CredentialFingerprint, keyHex, r.Status, nullString(r.RevokedAt), r.EnrolledAt); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO device_generations(device_id, last_generation) VALUES (?, 1)`, r.DeviceID); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return key, nil
}

func (l *Ledger) RevokeHeadset(deviceID string) (core.HeadsetRegistration, error) {
	tx, err := l.db.Begin()
	if err != nil {
		return core.HeadsetRegistration{}, err
	}
	revokedAt := nowRFC3339()
	res, err := tx.Exec(`
		UPDATE headset_registrations SET status = 'revoked', revoked_at = ? WHERE device_id = ?
	`, revokedAt, deviceID)
	if err != nil {
		_ = tx.Rollback()
		return core.HeadsetRegistration{}, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		_ = tx.Rollback()
		return core.HeadsetRegistration{}, ErrNotFound
	}
	if _, err := nextGenerationTx(tx, deviceID); err != nil {
		_ = tx.Rollback()
		return core.HeadsetRegistration{}, err
	}
	reg, _, err := getHeadsetTx(tx, deviceID)
	if err != nil {
		_ = tx.Rollback()
		return core.HeadsetRegistration{}, err
	}
	if err := tx.Commit(); err != nil {
		return core.HeadsetRegistration{}, err
	}
	return reg, nil
}

func getHeadsetTx(q interface {
	QueryRow(string, ...any) *sql.Row
}, deviceID string) (core.HeadsetRegistration, []byte, error) {
	var r core.HeadsetRegistration
	var keyHex string
	var revoked sql.NullString
	err := q.QueryRow(`
		SELECT device_id, hardware_profile, credential_fingerprint, udp_key_hex, status, revoked_at, enrolled_at
		FROM headset_registrations WHERE device_id = ?
	`, deviceID).Scan(&r.DeviceID, &r.HardwareProfile, &r.CredentialFingerprint, &keyHex, &r.Status, &revoked, &r.EnrolledAt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil, ErrNotFound
	}
	if err != nil {
		return r, nil, err
	}
	r.RevokedAt = revoked.String
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		return r, nil, err
	}
	return r, key, nil
}

func (l *Ledger) GetHeadset(deviceID string) (core.HeadsetRegistration, []byte, error) {
	return getHeadsetTx(l.db, deviceID)
}

func (l *Ledger) ListHeadsets() ([]core.HeadsetRegistration, error) {
	rows, err := l.db.Query(`
		SELECT device_id, hardware_profile, credential_fingerprint, status, revoked_at, enrolled_at
		FROM headset_registrations ORDER BY device_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.HeadsetRegistration{}
	for rows.Next() {
		var r core.HeadsetRegistration
		var revoked sql.NullString
		if err := rows.Scan(&r.DeviceID, &r.HardwareProfile, &r.CredentialFingerprint, &r.Status, &revoked, &r.EnrolledAt); err != nil {
			return nil, err
		}
		r.RevokedAt = revoked.String
		out = append(out, r)
	}
	return out, rows.Err()
}

func isUniqueConstraintErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func (l *Ledger) UpsertSafetyLatch(lat core.SafetyLatch) (core.SafetyLatch, error) {
	if lat.UpdatedAt == "" {
		lat.UpdatedAt = nowRFC3339()
	}
	if err := core.ValidateSafetyLatch(lat); err != nil {
		return core.SafetyLatch{}, err
	}
	tx, err := l.db.Begin()
	if err != nil {
		return core.SafetyLatch{}, err
	}
	activeInt := 0
	if lat.Active {
		activeInt = 1
	}
	if _, err := tx.Exec(`
		INSERT INTO safety_latches(latch_id, scope, target_id, active, reason, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(latch_id) DO UPDATE SET
			scope = excluded.scope,
			target_id = excluded.target_id,
			active = excluded.active,
			reason = excluded.reason,
			updated_at = excluded.updated_at
	`, lat.LatchID, lat.Scope, nullString(lat.TargetID), activeInt, lat.Reason, lat.UpdatedAt); err != nil {
		_ = tx.Rollback()
		return core.SafetyLatch{}, err
	}

	var affected []string
	switch lat.Scope {
	case "venue":
		rows, err := tx.Query(`SELECT device_id FROM headset_registrations`)
		if err != nil {
			_ = tx.Rollback()
			return core.SafetyLatch{}, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				_ = tx.Rollback()
				return core.SafetyLatch{}, err
			}
			affected = append(affected, id)
		}
		_ = rows.Close()
	case "zone":
		rows, err := tx.Query(`
			SELECT seats_json FROM show_sessions
			WHERE zone_id = ? AND status IN ('staging','ready_barrier','running','paused','ending')
		`, lat.TargetID)
		if err != nil {
			_ = tx.Rollback()
			return core.SafetyLatch{}, err
		}
		seen := map[string]struct{}{}
		for rows.Next() {
			var sj string
			if err := rows.Scan(&sj); err != nil {
				_ = rows.Close()
				_ = tx.Rollback()
				return core.SafetyLatch{}, err
			}
			var seats []core.SeatAssignment
			if err := json.Unmarshal([]byte(sj), &seats); err == nil {
				for _, s := range seats {
					if _, ok := seen[s.DeviceID]; !ok {
						seen[s.DeviceID] = struct{}{}
						affected = append(affected, s.DeviceID)
					}
				}
			}
		}
		_ = rows.Close()
	case "device":
		affected = append(affected, lat.TargetID)
	}
	for _, id := range affected {
		if _, err := nextGenerationTx(tx, id); err != nil {
			_ = tx.Rollback()
			return core.SafetyLatch{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return core.SafetyLatch{}, err
	}
	return lat, nil
}

func (l *Ledger) ListSafetyLatches() ([]core.SafetyLatch, error) {
	rows, err := l.db.Query(`
		SELECT latch_id, scope, target_id, active, reason, updated_at
		FROM safety_latches ORDER BY latch_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.SafetyLatch{}
	for rows.Next() {
		var lat core.SafetyLatch
		var target sql.NullString
		var activeInt int
		if err := rows.Scan(&lat.LatchID, &lat.Scope, &target, &activeInt, &lat.Reason, &lat.UpdatedAt); err != nil {
			return nil, err
		}
		lat.TargetID = target.String
		lat.Active = activeInt != 0
		out = append(out, lat)
	}
	return out, rows.Err()
}

func (l *Ledger) IssueGrant(g core.AccessGrant) (core.AccessGrant, bool, error) {
	if err := l.checkCircuit(); err != nil {
		return core.AccessGrant{}, false, err
	}
	if g.Status == "" {
		g.Status = "issued"
	}
	if g.IssuedAt == "" {
		g.IssuedAt = nowRFC3339()
	}
	if err := core.ValidateAccessGrant(g); err != nil {
		return core.AccessGrant{}, false, err
	}

	tx, err := l.db.Begin()
	if err != nil {
		return core.AccessGrant{}, false, err
	}
	if g.ExternalOrderRef != "" {
		existing, err := findGrantByOrderTx(tx, g.Issuer, g.ExternalOrderRef)
		if err == nil {
			_ = tx.Rollback()
			return existing, false, nil
		}
		if !errors.Is(err, ErrNotFound) {
			_ = tx.Rollback()
			return core.AccessGrant{}, false, err
		}
	}
	var minor sql.NullInt64
	var curr sql.NullString
	if g.Price != nil {
		minor = sql.NullInt64{Int64: g.Price.MinorUnits, Valid: true}
		curr = sql.NullString{String: g.Price.Currency, Valid: true}
	}
	if _, err := tx.Exec(`
		INSERT INTO access_grants(grant_id, issuer, experience_id, release_id, seat_count, external_order_ref, price_minor_units, price_currency, status, issued_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, g.GrantID, g.Issuer, g.ExperienceID, nullString(g.ReleaseID), g.SeatCount, nullString(g.ExternalOrderRef), minor, curr, g.Status, g.IssuedAt, g.ExpiresAt); err != nil {
		_ = tx.Rollback()
		return core.AccessGrant{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return core.AccessGrant{}, false, err
	}
	return g, true, nil
}

func scanGrant(row interface{ Scan(...any) error }) (core.AccessGrant, error) {
	var g core.AccessGrant
	var rel, ord, curr sql.NullString
	var minor sql.NullInt64
	err := row.Scan(&g.GrantID, &g.Issuer, &g.ExperienceID, &rel, &g.SeatCount, &ord, &minor, &curr, &g.Status, &g.IssuedAt, &g.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	if err != nil {
		return g, err
	}
	g.ReleaseID = rel.String
	g.ExternalOrderRef = ord.String
	if minor.Valid && curr.Valid {
		g.Price = &core.MoneyAmount{MinorUnits: minor.Int64, Currency: curr.String}
	}
	return g, nil
}

func findGrantByOrderTx(tx *sql.Tx, issuer, orderRef string) (core.AccessGrant, error) {
	return scanGrant(tx.QueryRow(`
		SELECT grant_id, issuer, experience_id, release_id, seat_count, external_order_ref, price_minor_units, price_currency, status, issued_at, expires_at
		FROM access_grants WHERE issuer = ? AND external_order_ref = ?
	`, issuer, orderRef))
}

func getGrantTx(tx *sql.Tx, grantID string) (core.AccessGrant, error) {
	return scanGrant(tx.QueryRow(`
		SELECT grant_id, issuer, experience_id, release_id, seat_count, external_order_ref, price_minor_units, price_currency, status, issued_at, expires_at
		FROM access_grants WHERE grant_id = ?
	`, grantID))
}

func (l *Ledger) GetGrant(grantID string) (core.AccessGrant, error) {
	return scanGrant(l.db.QueryRow(`
		SELECT grant_id, issuer, experience_id, release_id, seat_count, external_order_ref, price_minor_units, price_currency, status, issued_at, expires_at
		FROM access_grants WHERE grant_id = ?
	`, grantID))
}

func (l *Ledger) ListGrants() ([]core.AccessGrant, error) {
	rows, err := l.db.Query(`
		SELECT grant_id, issuer, experience_id, release_id, seat_count, external_order_ref, price_minor_units, price_currency, status, issued_at, expires_at
		FROM access_grants ORDER BY issued_at DESC, grant_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.AccessGrant{}
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

type SessionCreateRequest struct {
	SessionID    string
	GrantIDs     []string
	ZoneID       string
	ExperienceID string
	ReleaseID    string
	ManifestHash string
	Seats        []core.SeatAssignment
	Locale       string
	Now          time.Time
}

func (l *Ledger) ReserveAndCreateSession(req SessionCreateRequest) (core.ShowSession, error) {
	if err := l.checkCircuit(); err != nil {
		return core.ShowSession{}, err
	}
	if req.Now.IsZero() {
		req.Now = time.Now().UTC()
	}
	ts := req.Now.UTC().Format(time.RFC3339)
	s := core.ShowSession{
		SessionID:    req.SessionID,
		GrantIDs:     req.GrantIDs,
		ZoneID:       req.ZoneID,
		ExperienceID: req.ExperienceID,
		ReleaseID:    req.ReleaseID,
		ManifestHash: req.ManifestHash,
		Status:       "staging",
		Seats:        req.Seats,
		Locale:       req.Locale,
		SwapHistory:  []core.SeatSwapEvent{},
		CreatedAt:    ts,
		UpdatedAt:    ts,
	}
	if err := core.ValidateShowSession(s); err != nil {
		return core.ShowSession{}, err
	}

	tx, err := l.db.Begin()
	if err != nil {
		return core.ShowSession{}, err
	}
	totalSeats := 0
	for _, gid := range req.GrantIDs {
		g, err := getGrantTx(tx, gid)
		if err != nil {
			_ = tx.Rollback()
			return core.ShowSession{}, fmt.Errorf("grant %s: %w", gid, err)
		}
		if g.Status != "issued" {
			_ = tx.Rollback()
			return core.ShowSession{}, fmt.Errorf("%w: grant %s status is %s", ErrConflict, gid, g.Status)
		}
		if g.ExperienceID != req.ExperienceID {
			_ = tx.Rollback()
			return core.ShowSession{}, fmt.Errorf("%w: grant %s experienceId mismatch", ErrConflict, gid)
		}
		if g.ReleaseID != "" && g.ReleaseID != req.ReleaseID {
			_ = tx.Rollback()
			return core.ShowSession{}, fmt.Errorf("%w: grant %s releaseId mismatch", ErrConflict, gid)
		}
		exp, err := time.Parse(time.RFC3339Nano, g.ExpiresAt)
		if err != nil || !exp.After(req.Now) {
			_ = tx.Rollback()
			return core.ShowSession{}, fmt.Errorf("%w: grant %s expired", ErrConflict, gid)
		}
		totalSeats += g.SeatCount
	}
	if totalSeats < len(req.Seats) {
		_ = tx.Rollback()
		return core.ShowSession{}, fmt.Errorf("%w: grant seatCount sum %d < len(seats) %d", ErrConflict, totalSeats, len(req.Seats))
	}

	// Ensure no seated device is already bound to another active session and zone cap holds across sessions.
	activeRows, err := tx.Query(`
		SELECT session_id, zone_id, seats_json FROM show_sessions
		WHERE status IN ('staging','ready_barrier','running','paused','ending')
	`)
	if err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	busy := map[string]string{}
	zoneOccupied := 0
	for activeRows.Next() {
		var sid, zid, sj string
		if err := activeRows.Scan(&sid, &zid, &sj); err != nil {
			_ = activeRows.Close()
			_ = tx.Rollback()
			return core.ShowSession{}, err
		}
		var seats []core.SeatAssignment
		if err := json.Unmarshal([]byte(sj), &seats); err == nil {
			for _, seat := range seats {
				busy[seat.DeviceID] = sid
			}
			if zid == req.ZoneID {
				zoneOccupied += len(seats)
			}
		}
	}
	_ = activeRows.Close()
	for _, seat := range req.Seats {
		if sid, occupied := busy[seat.DeviceID]; occupied {
			_ = tx.Rollback()
			return core.ShowSession{}, fmt.Errorf("%w: device %s busy in session %s", ErrConflict, seat.DeviceID, sid)
		}
	}
	var maxHeadsets int
	if err := tx.QueryRow(`SELECT max_concurrent_headsets FROM space_zones WHERE zone_id = ?`, req.ZoneID).Scan(&maxHeadsets); err == nil {
		if zoneOccupied+len(req.Seats) > maxHeadsets {
			_ = tx.Rollback()
			return core.ShowSession{}, fmt.Errorf("%w: zone %s capacity %d exceeded (%d+%d)", ErrConflict, req.ZoneID, maxHeadsets, zoneOccupied, len(req.Seats))
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}

	for _, gid := range req.GrantIDs {
		if _, err := tx.Exec(`UPDATE access_grants SET status = 'reserved' WHERE grant_id = ?`, gid); err != nil {
			_ = tx.Rollback()
			return core.ShowSession{}, err
		}
	}
	if err := insertSessionTx(tx, s); err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	for _, seat := range s.Seats {
		if _, err := nextGenerationTx(tx, seat.DeviceID); err != nil {
			_ = tx.Rollback()
			return core.ShowSession{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return core.ShowSession{}, err
	}
	return s, nil
}

func insertSessionTx(tx *sql.Tx, s core.ShowSession) error {
	gj, err := json.Marshal(s.GrantIDs)
	if err != nil {
		return err
	}
	sj, err := json.Marshal(s.Seats)
	if err != nil {
		return err
	}
	swj, err := json.Marshal(s.SwapHistory)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
		INSERT INTO show_sessions(session_id, grant_ids_json, zone_id, experience_id, release_id, manifest_hash, status, seats_json, locale, swap_history_json, started_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, s.SessionID, string(gj), s.ZoneID, s.ExperienceID, s.ReleaseID, s.ManifestHash, s.Status, string(sj), nullString(s.Locale), string(swj), nullString(s.StartedAt), s.CreatedAt, s.UpdatedAt)
	return err
}

func updateSessionTx(tx *sql.Tx, s core.ShowSession) error {
	if err := core.ValidateShowSession(s); err != nil {
		return err
	}
	sj, err := json.Marshal(s.Seats)
	if err != nil {
		return err
	}
	swj, err := json.Marshal(s.SwapHistory)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
		UPDATE show_sessions SET status = ?, seats_json = ?, swap_history_json = ?, started_at = ?, updated_at = ?
		WHERE session_id = ?
	`, s.Status, string(sj), string(swj), nullString(s.StartedAt), s.UpdatedAt, s.SessionID)
	return err
}

func scanSession(row interface{ Scan(...any) error }) (core.ShowSession, error) {
	var s core.ShowSession
	var gj, sj, swj string
	var locale, started sql.NullString
	err := row.Scan(&s.SessionID, &gj, &s.ZoneID, &s.ExperienceID, &s.ReleaseID, &s.ManifestHash, &s.Status, &sj, &locale, &swj, &started, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal([]byte(gj), &s.GrantIDs); err != nil {
		return s, err
	}
	if err := json.Unmarshal([]byte(sj), &s.Seats); err != nil {
		return s, err
	}
	if err := json.Unmarshal([]byte(swj), &s.SwapHistory); err != nil {
		return s, err
	}
	if s.SwapHistory == nil {
		s.SwapHistory = []core.SeatSwapEvent{}
	}
	s.Locale = locale.String
	s.StartedAt = started.String
	return s, nil
}

func getSessionTx(tx *sql.Tx, sessionID string) (core.ShowSession, error) {
	return scanSession(tx.QueryRow(`
		SELECT session_id, grant_ids_json, zone_id, experience_id, release_id, manifest_hash, status, seats_json, locale, swap_history_json, started_at, created_at, updated_at
		FROM show_sessions WHERE session_id = ?
	`, sessionID))
}

func (l *Ledger) GetSession(sessionID string) (core.ShowSession, error) {
	return scanSession(l.db.QueryRow(`
		SELECT session_id, grant_ids_json, zone_id, experience_id, release_id, manifest_hash, status, seats_json, locale, swap_history_json, started_at, created_at, updated_at
		FROM show_sessions WHERE session_id = ?
	`, sessionID))
}

func (l *Ledger) ListSessions() ([]core.ShowSession, error) {
	rows, err := l.db.Query(`
		SELECT session_id, grant_ids_json, zone_id, experience_id, release_id, manifest_hash, status, seats_json, locale, swap_history_json, started_at, created_at, updated_at
		FROM show_sessions ORDER BY created_at DESC, session_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.ShowSession{}
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (l *Ledger) ListActiveSessions() ([]core.ShowSession, error) {
	rows, err := l.db.Query(`
		SELECT session_id, grant_ids_json, zone_id, experience_id, release_id, manifest_hash, status, seats_json, locale, swap_history_json, started_at, created_at, updated_at
		FROM show_sessions
		WHERE status IN ('staging','ready_barrier','running','paused','ending')
		ORDER BY created_at DESC, session_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.ShowSession{}
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (l *Ledger) StartSession(sessionID string) (core.ShowSession, error) {
	tx, err := l.db.Begin()
	if err != nil {
		return core.ShowSession{}, err
	}
	s, err := getSessionTx(tx, sessionID)
	if err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	if s.Status != "staging" && s.Status != "ready_barrier" {
		_ = tx.Rollback()
		return core.ShowSession{}, fmt.Errorf("%w: cannot start session in status %s", ErrConflict, s.Status)
	}
	ts := nowRFC3339()
	s.Status = "running"
	s.StartedAt = ts
	s.UpdatedAt = ts
	for _, gid := range s.GrantIDs {
		if _, err := tx.Exec(`UPDATE access_grants SET status = 'redeemed' WHERE grant_id = ?`, gid); err != nil {
			_ = tx.Rollback()
			return core.ShowSession{}, err
		}
	}
	if err := updateSessionTx(tx, s); err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	for _, seat := range s.Seats {
		if _, err := nextGenerationTx(tx, seat.DeviceID); err != nil {
			_ = tx.Rollback()
			return core.ShowSession{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return core.ShowSession{}, err
	}
	return s, nil
}

func (l *Ledger) PauseSession(sessionID string) (core.ShowSession, error) {
	return l.transitionSimple(sessionID, []string{"running"}, "paused", true)
}

func (l *Ledger) ResumeSession(sessionID string) (core.ShowSession, error) {
	return l.transitionSimple(sessionID, []string{"paused"}, "running", true)
}

func (l *Ledger) MarkSessionEnding(sessionID string) (core.ShowSession, error) {
	return l.transitionSimple(sessionID, []string{"running", "paused", "ending"}, "ending", true)
}

func (l *Ledger) transitionSimple(sessionID string, allowedFrom []string, target string, bumpDevices bool) (core.ShowSession, error) {
	tx, err := l.db.Begin()
	if err != nil {
		return core.ShowSession{}, err
	}
	s, err := getSessionTx(tx, sessionID)
	if err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	ok := false
	for _, a := range allowedFrom {
		if s.Status == a {
			ok = true
			break
		}
	}
	if !ok {
		_ = tx.Rollback()
		return core.ShowSession{}, fmt.Errorf("%w: cannot transition %s -> %s", ErrConflict, s.Status, target)
	}
	s.Status = target
	s.UpdatedAt = nowRFC3339()
	if err := updateSessionTx(tx, s); err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	if bumpDevices {
		for _, seat := range s.Seats {
			if _, err := nextGenerationTx(tx, seat.DeviceID); err != nil {
				_ = tx.Rollback()
				return core.ShowSession{}, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return core.ShowSession{}, err
	}
	return s, nil
}

func (l *Ledger) AbortPrelaunchSession(sessionID string) (core.ShowSession, error) {
	tx, err := l.db.Begin()
	if err != nil {
		return core.ShowSession{}, err
	}
	s, err := getSessionTx(tx, sessionID)
	if err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	if s.Status != "staging" && s.Status != "ready_barrier" {
		_ = tx.Rollback()
		return core.ShowSession{}, fmt.Errorf("%w: pre-launch abort forbidden in status %s", ErrConflict, s.Status)
	}
	s.Status = "aborted"
	s.StartedAt = ""
	s.UpdatedAt = nowRFC3339()
	for _, gid := range s.GrantIDs {
		if _, err := tx.Exec(`UPDATE access_grants SET status = 'issued' WHERE grant_id = ? AND status = 'reserved'`, gid); err != nil {
			_ = tx.Rollback()
			return core.ShowSession{}, err
		}
	}
	if err := updateSessionTx(tx, s); err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	for _, seat := range s.Seats {
		if _, err := nextGenerationTx(tx, seat.DeviceID); err != nil {
			_ = tx.Rollback()
			return core.ShowSession{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return core.ShowSession{}, err
	}
	return s, nil
}

func (l *Ledger) HotSwapSeat(sessionID string, seatIndex int, fromDeviceID, toDeviceID, reason string) (core.ShowSession, error) {
	if fromDeviceID == "" || toDeviceID == "" || fromDeviceID == toDeviceID || reason == "" {
		return core.ShowSession{}, errors.New("invalid seat swap arguments")
	}
	tx, err := l.db.Begin()
	if err != nil {
		return core.ShowSession{}, err
	}
	s, err := getSessionTx(tx, sessionID)
	if err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	if s.Status != "staging" && s.Status != "ready_barrier" && s.Status != "running" && s.Status != "paused" {
		_ = tx.Rollback()
		return core.ShowSession{}, fmt.Errorf("%w: cannot swap seat in status %s", ErrConflict, s.Status)
	}
	targetIdx := -1
	for i, seat := range s.Seats {
		if seat.DeviceID == toDeviceID {
			_ = tx.Rollback()
			return core.ShowSession{}, fmt.Errorf("%w: replacement device %s already seated", ErrConflict, toDeviceID)
		}
		if seat.SeatIndex == seatIndex {
			if seat.DeviceID != fromDeviceID {
				_ = tx.Rollback()
				return core.ShowSession{}, fmt.Errorf("%w: seat %d held by %s, not %s", ErrConflict, seatIndex, seat.DeviceID, fromDeviceID)
			}
			targetIdx = i
		}
	}
	if targetIdx < 0 {
		_ = tx.Rollback()
		return core.ShowSession{}, fmt.Errorf("%w: seat %d not found", ErrNotFound, seatIndex)
	}
	otherRows, err := tx.Query(`
		SELECT session_id, seats_json FROM show_sessions
		WHERE status IN ('staging','ready_barrier','running','paused','ending') AND session_id != ?
	`, sessionID)
	if err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	busyOther := ""
	for otherRows.Next() {
		var otherID, sj string
		if err := otherRows.Scan(&otherID, &sj); err != nil {
			_ = otherRows.Close()
			_ = tx.Rollback()
			return core.ShowSession{}, err
		}
		var otherSeats []core.SeatAssignment
		if err := json.Unmarshal([]byte(sj), &otherSeats); err == nil {
			for _, osSeat := range otherSeats {
				if osSeat.DeviceID == toDeviceID {
					busyOther = otherID
					break
				}
			}
		}
		if busyOther != "" {
			break
		}
	}
	_ = otherRows.Close()
	if busyOther != "" {
		_ = tx.Rollback()
		return core.ShowSession{}, fmt.Errorf("%w: replacement device %s busy in session %s", ErrConflict, toDeviceID, busyOther)
	}
	ts := nowRFC3339()
	s.Seats[targetIdx].DeviceID = toDeviceID
	s.SwapHistory = append(s.SwapHistory, core.SeatSwapEvent{
		SeatIndex:    seatIndex,
		FromDeviceID: fromDeviceID,
		ToDeviceID:   toDeviceID,
		SwappedAt:    ts,
		Reason:       reason,
	})
	s.UpdatedAt = ts
	if err := updateSessionTx(tx, s); err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	if _, err := nextGenerationTx(tx, fromDeviceID); err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	if _, err := nextGenerationTx(tx, toDeviceID); err != nil {
		_ = tx.Rollback()
		return core.ShowSession{}, err
	}
	if err := tx.Commit(); err != nil {
		return core.ShowSession{}, err
	}
	return s, nil
}

func buildClosureRecord(s core.ShowSession, recordID, outcome, faultSummary string, settled *core.MoneyAmount, endedAt string) core.ClosureRecord {
	partSet := map[string]struct{}{}
	for _, seat := range s.Seats {
		partSet[seat.DeviceID] = struct{}{}
	}
	swaps := make([]core.SeatSwapAudit, len(s.SwapHistory))
	for i, sw := range s.SwapHistory {
		partSet[sw.FromDeviceID] = struct{}{}
		partSet[sw.ToDeviceID] = struct{}{}
		swaps[i] = core.SeatSwapAudit{
			SeatIndex:    sw.SeatIndex,
			FromDeviceID: sw.FromDeviceID,
			ToDeviceID:   sw.ToDeviceID,
			SwappedAt:    sw.SwappedAt,
			Reason:       sw.Reason,
		}
	}
	participants := make([]string, 0, len(partSet))
	for id := range partSet {
		participants = append(participants, id)
	}
	sort.Strings(participants)

	return core.ClosureRecord{
		RecordID:               recordID,
		SessionID:              s.SessionID,
		GrantIDs:               append([]string(nil), s.GrantIDs...),
		ZoneID:                 s.ZoneID,
		ExperienceID:           s.ExperienceID,
		ReleaseID:              s.ReleaseID,
		ManifestHash:           s.ManifestHash,
		ParticipatingDeviceIDs: participants,
		SeatSwaps:              swaps,
		Outcome:                outcome,
		StartedAt:              s.StartedAt,
		EndedAt:                endedAt,
		SettledAmount:          settled,
		FaultSummary:           faultSummary,
	}
}

// CloseSession transitions a post-launch session via ending -> closed and appends an immutable ClosureRecord.
// Input validation happens before MarkSessionEnding so bad arguments never interrupt a running session.
// Storage write errors keep the session in ending and trip the ledger write circuit breaker; UNIQUE conflicts return ErrConflict.
func (l *Ledger) CloseSession(sessionID, recordID, outcome, faultSummary string, settled *core.MoneyAmount) (core.ClosureRecord, error) {
	cur, err := l.GetSession(sessionID)
	if err != nil {
		return core.ClosureRecord{}, err
	}
	if cur.Status != "running" && cur.Status != "paused" && cur.Status != "ending" {
		return core.ClosureRecord{}, fmt.Errorf("%w: cannot close session in status %s", ErrConflict, cur.Status)
	}
	preRec := buildClosureRecord(cur, recordID, outcome, faultSummary, settled, nowRFC3339())
	if err := core.ValidateClosureRecord(preRec); err != nil {
		return core.ClosureRecord{}, err
	}

	// Ensure session is durably in ending before attempting closure insert.
	if cur.Status != "ending" {
		if _, err := l.MarkSessionEnding(sessionID); err != nil {
			if !errors.Is(err, ErrConflict) && !errors.Is(err, ErrNotFound) {
				l.tripCircuit(fmt.Sprintf("mark ending failed: %v", err))
				return core.ClosureRecord{}, fmt.Errorf("%w: %v", ErrLedgerCircuitOpen, err)
			}
			return core.ClosureRecord{}, err
		}
	}

	tx, err := l.db.Begin()
	if err != nil {
		l.tripCircuit(err.Error())
		return core.ClosureRecord{}, fmt.Errorf("%w: %v", ErrLedgerCircuitOpen, err)
	}
	s, err := getSessionTx(tx, sessionID)
	if err != nil {
		_ = tx.Rollback()
		return core.ClosureRecord{}, err
	}
	if s.Status != "ending" {
		_ = tx.Rollback()
		return core.ClosureRecord{}, fmt.Errorf("%w: expected ending status, got %s", ErrConflict, s.Status)
	}

	endedAt := nowRFC3339()
	rec := buildClosureRecord(s, recordID, outcome, faultSummary, settled, endedAt)
	if err := core.ValidateClosureRecord(rec); err != nil {
		_ = tx.Rollback()
		return core.ClosureRecord{}, err
	}
	recRaw, err := json.Marshal(rec)
	if err != nil {
		_ = tx.Rollback()
		return core.ClosureRecord{}, err
	}

	if _, err := tx.Exec(`
		INSERT INTO closure_ledger(record_id, session_id, record_json, ended_at)
		VALUES (?, ?, ?, ?)
	`, rec.RecordID, rec.SessionID, string(recRaw), rec.EndedAt); err != nil {
		_ = tx.Rollback()
		if isUniqueConstraintErr(err) {
			return core.ClosureRecord{}, fmt.Errorf("%w: closure record conflict: %v", ErrConflict, err)
		}
		l.tripCircuit(fmt.Sprintf("closure insert failed: %v", err))
		return core.ClosureRecord{}, fmt.Errorf("%w: %v", ErrLedgerCircuitOpen, err)
	}
	s.Status = "closed"
	s.UpdatedAt = endedAt
	if err := updateSessionTx(tx, s); err != nil {
		_ = tx.Rollback()
		l.tripCircuit(fmt.Sprintf("session close update failed: %v", err))
		return core.ClosureRecord{}, fmt.Errorf("%w: %v", ErrLedgerCircuitOpen, err)
	}
	for _, seat := range s.Seats {
		if _, err := nextGenerationTx(tx, seat.DeviceID); err != nil {
			_ = tx.Rollback()
			l.tripCircuit(fmt.Sprintf("generation bump failed: %v", err))
			return core.ClosureRecord{}, fmt.Errorf("%w: %v", ErrLedgerCircuitOpen, err)
		}
	}
	if err := tx.Commit(); err != nil {
		l.tripCircuit(fmt.Sprintf("closure commit failed: %v", err))
		return core.ClosureRecord{}, fmt.Errorf("%w: %v", ErrLedgerCircuitOpen, err)
	}
	if open, _ := l.CircuitStatus(); open {
		var endingCount int
		if err := l.db.QueryRow(`SELECT COUNT(*) FROM show_sessions WHERE status = 'ending'`).Scan(&endingCount); err == nil && endingCount == 0 {
			l.ClearCircuit()
		}
	}
	return rec, nil
}

func (l *Ledger) ListClosures() ([]core.ClosureRecord, error) {
	rows, err := l.db.Query(`SELECT record_json FROM closure_ledger ORDER BY ended_at DESC, record_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.ClosureRecord{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var rec core.ClosureRecord
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}
