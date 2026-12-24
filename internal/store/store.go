// Package store persists control-plane state in SQLite.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Maffewem/Orchestrator/internal/api"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

const schema = `
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS domains (
	id          TEXT PRIMARY KEY,
	project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	hostname    TEXT NOT NULL,
	kind        TEXT NOT NULL,
	path        TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL,
	UNIQUE(hostname, path)
);
CREATE TABLE IF NOT EXISTS previews (
	id            TEXT PRIMARY KEY,
	project_id    TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	branch        TEXT NOT NULL,
	slug          TEXT NOT NULL,
	pr            INTEGER NOT NULL DEFAULT 0,
	title         TEXT NOT NULL DEFAULT '',
	author        TEXT NOT NULL DEFAULT '',
	sha           TEXT NOT NULL DEFAULT '',
	host_port     INTEGER NOT NULL,
	deployment_id TEXT NOT NULL DEFAULT '',
	created_at    INTEGER NOT NULL,
	updated_at    INTEGER NOT NULL,
	UNIQUE(project_id, branch),
	UNIQUE(project_id, slug)
);
CREATE TABLE IF NOT EXISTS users (
	id            TEXT PRIMARY KEY,
	username      TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	role          TEXT NOT NULL,
	disabled      INTEGER NOT NULL DEFAULT 0,
	created_at    INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
	token_hash TEXT PRIMARY KEY,
	user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS devices (
	id          TEXT PRIMARY KEY,
	name        TEXT NOT NULL,
	token_hash  TEXT NOT NULL UNIQUE,
	labels      TEXT NOT NULL DEFAULT '[]',
	host        TEXT NOT NULL DEFAULT '{}',
	metrics     TEXT NOT NULL DEFAULT '{}',
	containers  TEXT NOT NULL DEFAULT '[]',
	created_at  INTEGER NOT NULL,
	last_seen   INTEGER NOT NULL,
	offline     INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS commands (
	id          TEXT PRIMARY KEY,
	device_id   TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
	action      TEXT NOT NULL,
	target      TEXT NOT NULL,
	args        TEXT NOT NULL DEFAULT '{}',
	payload     TEXT NOT NULL DEFAULT 'null',
	status      TEXT NOT NULL,
	output      TEXT NOT NULL DEFAULT '',
	error       TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL,
	updated_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS commands_device_status ON commands(device_id, status);
CREATE TABLE IF NOT EXISTS api_keys (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL,
	prefix     TEXT NOT NULL,
	role       TEXT NOT NULL,
	created_by TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL DEFAULT 0,
	last_used  INTEGER NOT NULL DEFAULT 0,
	token_hash TEXT NOT NULL UNIQUE
);
CREATE TABLE IF NOT EXISTS webhooks (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL,
	url        TEXT NOT NULL,
	events     TEXT NOT NULL DEFAULT '',
	enabled    INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL,
	secret     TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS webhook_deliveries (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	webhook_id  TEXT NOT NULL REFERENCES webhooks(id) ON DELETE CASCADE,
	event       TEXT NOT NULL,
	ok          INTEGER NOT NULL,
	http_status INTEGER NOT NULL DEFAULT 0,
	error       TEXT NOT NULL DEFAULT '',
	attempts    INTEGER NOT NULL DEFAULT 1,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	payload     TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS webhook_deliveries_hook ON webhook_deliveries(webhook_id, id);
CREATE TABLE IF NOT EXISTS events (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	device_id   TEXT NOT NULL DEFAULT '',
	level       TEXT NOT NULL,
	kind        TEXT NOT NULL,
	message     TEXT NOT NULL,
	created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS events_device ON events(device_id, id);
CREATE TABLE IF NOT EXISTS projects (
	id          TEXT PRIMARY KEY,
	name        TEXT NOT NULL UNIQUE,
	device_id   TEXT NOT NULL DEFAULT '',
	source      TEXT NOT NULL,
	runtime     TEXT NOT NULL DEFAULT '{}',
	created_at  INTEGER NOT NULL,
	updated_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS deployments (
	id          TEXT PRIMARY KEY,
	project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	device_id   TEXT NOT NULL,
	trigger     TEXT NOT NULL,
	git_commit  TEXT NOT NULL DEFAULT 'null',
	spec        TEXT NOT NULL,
	status      TEXT NOT NULL,
	error       TEXT NOT NULL DEFAULT '',
	command_id  TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL,
	started_at  INTEGER NOT NULL DEFAULT 0,
	finished_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS deployments_project ON deployments(project_id, created_at);
CREATE TABLE IF NOT EXISTS backups (
	id             TEXT PRIMARY KEY,
	device_id      TEXT NOT NULL,
	device_name    TEXT NOT NULL,
	container_name TEXT NOT NULL,
	image          TEXT NOT NULL DEFAULT '',
	status         TEXT NOT NULL,
	size           INTEGER NOT NULL DEFAULT 0,
	error          TEXT NOT NULL DEFAULT '',
	created_at     INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS backup_policies (
	device_id      TEXT NOT NULL,
	container_name TEXT NOT NULL,
	policy         TEXT NOT NULL,
	set_at         INTEGER NOT NULL,
	last_run       INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (device_id, container_name)
);
CREATE TABLE IF NOT EXISTS deployment_steps (
	deployment_id TEXT NOT NULL REFERENCES deployments(id) ON DELETE CASCADE,
	idx           INTEGER NOT NULL,
	name          TEXT NOT NULL,
	status        TEXT NOT NULL,
	log           TEXT NOT NULL DEFAULT '',
	started_at    INTEGER NOT NULL DEFAULT 0,
	finished_at   INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (deployment_id, idx)
);
`

type Store struct {
	db  *sql.DB
	box *box
}

// Open opens (and migrates) the SQLite database at path. Use ":memory:" for tests.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite allows one writer; a single connection keeps ":memory:" databases shared too.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema + metricsSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := addColumn(db, "deployments", "preview_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	for _, c := range []string{"remote_id", "url"} { // Cloudflare deployments: the remote deployment and its address
		if err := addColumn(db, "deployments", c, "TEXT NOT NULL DEFAULT ''"); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate: %w", err)
		}
	}
	if err := addColumn(db, "backups", "encrypted", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := addColumn(db, "users", "external", "TEXT NOT NULL DEFAULT ''"); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := addColumn(db, "devices", "maintenance", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := addColumn(db, "devices", "maintenance_note", "TEXT NOT NULL DEFAULT ''"); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := addColumn(db, "devices", "maintenance_until", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := addColumn(db, "domains", "access", "TEXT NOT NULL DEFAULT ''"); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := addColumn(db, "api_keys", "access", "TEXT NOT NULL DEFAULT ''"); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := addColumn(db, "backups", "source", "TEXT NOT NULL DEFAULT 'manual'"); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	bx, err := loadBox(path)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("secret key: %w", err)
	}
	st := &Store{db: db, box: bx}
	if err := st.adoptBackupKey(); err != nil {
		db.Close()
		return nil, fmt.Errorf("secret key: %w", err)
	}
	if err := st.migrateSecrets(); err != nil {
		db.Close()
		return nil, fmt.Errorf("seal secrets: %w", err)
	}
	return st, nil
}

// addColumn adds a column to a table created by an earlier version, if it is missing.
func addColumn(db *sql.DB, table, column, decl string) error {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		found = found || n == column
	}
	rows.Close()
	if found {
		return nil
	}
	_, err = db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + decl)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

// Device is a registered agent and its most recently reported state.
type Device struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Labels     []string        `json:"labels"`
	Host       api.HostInfo    `json:"host"`
	Metrics    api.Metrics     `json:"metrics"`
	Containers []api.Container `json:"containers"`
	CreatedAt  time.Time       `json:"created_at"`
	LastSeen   time.Time       `json:"last_seen"`
	Offline    bool            `json:"-"`
	// Maintenance stops new workers, previews and adoptions being placed on the device.
	Maintenance      bool       `json:"maintenance"`
	MaintenanceNote  string     `json:"maintenance_note,omitempty"`
	MaintenanceUntil *time.Time `json:"maintenance_until,omitempty"`
}

type Event struct {
	ID        int64     `json:"id"`
	DeviceID  string    `json:"device_id,omitempty"`
	Level     string    `json:"level"`
	Kind      string    `json:"kind"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

// NewToken returns a random URL-safe secret.
func NewToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func newID(prefix string) string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b)
}

// HashToken is how secrets are stored at rest.
func HashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// --- settings ---

func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return s.openSetting(key, v), err
}

func (s *Store) openSetting(key, v string) string {
	if isSensitive(key) {
		if p, ok := s.box.open(v); ok {
			return p
		}
	}
	return v
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	if isSensitive(key) && value != "" {
		value = s.box.seal(value)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value)
	return err
}

// --- devices ---

const deviceCols = `id, name, labels, host, metrics, containers, created_at, last_seen, offline, maintenance, maintenance_note, maintenance_until`

func scanDevice(sc interface{ Scan(...any) error }) (*Device, error) {
	var d Device
	var labels, host, metrics, containers string
	var created, seen int64
	var offline, maintenance int
	var until int64
	if err := sc.Scan(&d.ID, &d.Name, &labels, &host, &metrics, &containers, &created, &seen, &offline, &maintenance, &d.MaintenanceNote, &until); err != nil {
		return nil, err
	}
	for _, f := range []struct {
		raw string
		dst any
	}{{labels, &d.Labels}, {host, &d.Host}, {metrics, &d.Metrics}, {containers, &d.Containers}} {
		if err := json.Unmarshal([]byte(f.raw), f.dst); err != nil {
			return nil, err
		}
	}
	if d.Labels == nil {
		d.Labels = []string{}
	}
	if d.Containers == nil {
		d.Containers = []api.Container{}
	}
	d.CreatedAt = time.Unix(created, 0).UTC()
	d.LastSeen = time.Unix(seen, 0).UTC()
	d.Offline = offline != 0
	d.Maintenance = maintenance != 0
	if until > 0 {
		t := time.Unix(until, 0).UTC()
		d.MaintenanceUntil = &t
	}
	return &d, nil
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// CreateDevice registers a new device and returns it together with its plaintext agent token.
func (s *Store) CreateDevice(ctx context.Context, name string, labels []string, host api.HostInfo) (*Device, string, error) {
	if labels == nil {
		labels = []string{}
	}
	token := NewToken()
	now := time.Now().UTC().Truncate(time.Second)
	d := &Device{ID: newID("dev_"), Name: name, Labels: labels, Host: host, Containers: []api.Container{}, CreatedAt: now, LastSeen: now}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO devices(id, name, token_hash, labels, host, created_at, last_seen) VALUES(?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.Name, HashToken(token), mustJSON(labels), mustJSON(host), now.Unix(), now.Unix())
	if err != nil {
		return nil, "", err
	}
	return d, token, nil
}

// ReenrollDevice finds a device that this registration is most likely a repeat of: the same name
// and hostname, offline, and sharing at least one IP address with the newcomer. It gives that device
// a fresh token and the new host details, so the agent keeps its history, workers and settings
// instead of creating a duplicate. It returns nil when nothing matches. A device that is still
// online is never taken over.
func (s *Store) ReenrollDevice(ctx context.Context, name string, host api.HostInfo) (*Device, string, error) {
	devs, err := s.ListDevices(ctx)
	if err != nil {
		return nil, "", err
	}
	mine := map[string]bool{}
	for _, a := range host.Addresses {
		mine[a] = true
	}
	for _, d := range devs {
		if !d.Offline || !strings.EqualFold(d.Name, name) || d.Host.Hostname != host.Hostname || host.Hostname == "" {
			continue
		}
		shared := false
		for _, a := range d.Host.Addresses {
			if mine[a] {
				shared = true
			}
		}
		if !shared {
			continue
		}
		token := NewToken()
		now := time.Now().UTC().Truncate(time.Second)
		if _, err := s.db.ExecContext(ctx, `UPDATE devices SET token_hash = ?, host = ?, last_seen = ?, offline = 0 WHERE id = ?`,
			HashToken(token), mustJSON(host), now.Unix(), d.ID); err != nil {
			return nil, "", err
		}
		d.Host, d.LastSeen, d.Offline = host, now, false
		return d, token, nil
	}
	return nil, "", nil
}

func (s *Store) DeviceByToken(ctx context.Context, token string) (*Device, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE token_hash = ?`, HashToken(token))
	d, err := scanDevice(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

func (s *Store) GetDevice(ctx context.Context, id string) (*Device, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE id = ?`, id)
	d, err := scanDevice(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

func (s *Store) ListDevices(ctx context.Context) ([]*Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+deviceCols+` FROM devices ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// UpdateDeviceState records a heartbeat.
func (s *Store) UpdateDeviceState(ctx context.Context, id string, host api.HostInfo, metrics api.Metrics, containers []api.Container) error {
	if containers == nil {
		containers = []api.Container{}
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE devices SET host = ?, metrics = ?, containers = ?, last_seen = ?, offline = 0 WHERE id = ?`,
		mustJSON(host), mustJSON(metrics), mustJSON(containers), time.Now().Unix(), id)
	return err
}

func (s *Store) UpdateDeviceMeta(ctx context.Context, id, name string, labels []string) error {
	if labels == nil {
		labels = []string{}
	}
	res, err := s.db.ExecContext(ctx, `UPDATE devices SET name = ?, labels = ? WHERE id = ?`, name, mustJSON(labels), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetDeviceMaintenance turns maintenance mode on or off. until (zero for never) ends it
// automatically, see ExpireMaintenance. Turning it off clears the note.
func (s *Store) SetDeviceMaintenance(ctx context.Context, id string, on bool, note string, until time.Time) error {
	v, u := 0, int64(0)
	if on {
		v = 1
		if !until.IsZero() {
			u = until.Unix()
		}
	} else {
		note = ""
	}
	res, err := s.db.ExecContext(ctx, `UPDATE devices SET maintenance = ?, maintenance_note = ?, maintenance_until = ? WHERE id = ?`, v, note, u, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ExpireMaintenance ends maintenance mode on devices whose end time has passed and returns them.
func (s *Store) ExpireMaintenance(ctx context.Context, now time.Time) ([]*Device, error) {
	rows, err := s.db.QueryContext(ctx,
		`UPDATE devices SET maintenance = 0, maintenance_note = '', maintenance_until = 0
		 WHERE maintenance = 1 AND maintenance_until > 0 AND maintenance_until <= ? RETURNING `+deviceCols, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListSettingsWithPrefix returns every setting whose key starts with prefix.
func (s *Store) ListSettingsWithPrefix(ctx context.Context, prefix string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM settings WHERE substr(key, 1, ?) = ?`, len(prefix), prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = s.openSetting(k, v)
	}
	return out, rows.Err()
}

func (s *Store) DeleteDevice(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkOffline flags devices not seen since the cutoff and returns the ones that just went offline.
func (s *Store) MarkOffline(ctx context.Context, cutoff time.Time) ([]*Device, error) {
	rows, err := s.db.QueryContext(ctx,
		`UPDATE devices SET offline = 1 WHERE offline = 0 AND last_seen < ? RETURNING `+deviceCols, cutoff.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// --- commands ---

const commandCols = `id, device_id, action, target, args, payload, status, output, error, created_at, updated_at`

func scanCommand(b *box, sc interface{ Scan(...any) error }) (*api.Command, error) {
	var c api.Command
	var args, payload string
	var created, updated int64
	if err := sc.Scan(&c.ID, &c.DeviceID, &c.Action, &c.Target, &args, &payload, &c.Status, &c.Output, &c.Error, &created, &updated); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(args), &c.Args); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(payload), &c.Deploy); err != nil {
		return nil, err
	}
	if c.Deploy != nil {
		b.openSpec(c.Deploy)
	}
	c.CreatedAt = time.Unix(created, 0).UTC()
	c.UpdatedAt = time.Unix(updated, 0).UTC()
	return &c, nil
}

func (s *Store) CreateCommand(ctx context.Context, deviceID, action, target string, args map[string]string) (*api.Command, error) {
	c := newCommand(deviceID, action, target, args, nil)
	return c, insertCommand(ctx, s.db, s.box, c)
}

func newCommand(deviceID, action, target string, args map[string]string, deploy *api.DeploySpec) *api.Command {
	now := time.Now().UTC().Truncate(time.Second)
	return &api.Command{ID: newID("cmd_"), DeviceID: deviceID, Action: action, Target: target, Args: args,
		Deploy: deploy, Status: api.CommandPending, CreatedAt: now, UpdatedAt: now}
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func insertCommand(ctx context.Context, db execer, b *box, c *api.Command) error {
	var deploy *api.DeploySpec
	if c.Deploy != nil {
		d := b.sealSpec(*c.Deploy)
		deploy = &d
	}
	_, err := db.ExecContext(ctx,
		`INSERT INTO commands(id, device_id, action, target, args, payload, status, created_at, updated_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.DeviceID, c.Action, c.Target, mustJSON(c.Args), mustJSON(deploy), c.Status, c.CreatedAt.Unix(), c.UpdatedAt.Unix())
	return err
}

func (s *Store) GetCommand(ctx context.Context, id string) (*api.Command, error) {
	c, err := scanCommand(s.box, s.db.QueryRowContext(ctx, `SELECT `+commandCols+` FROM commands WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// DispatchCommands moves a device's pending commands to dispatched and returns them, oldest first.
func (s *Store) DispatchCommands(ctx context.Context, deviceID string) ([]api.Command, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Commands leave in the order they were queued. created_at only has one-second resolution,
	// so two pushes a moment apart would otherwise tie and could run newest-first, leaving the
	// older commit deployed last; rowid is the insertion order.
	idRows, err := tx.QueryContext(ctx,
		`SELECT id FROM commands WHERE device_id = ? AND status = ? ORDER BY created_at, rowid`,
		deviceID, api.CommandPending)
	if err != nil {
		return nil, err
	}
	var ids []string
	for idRows.Next() {
		var id string
		if err := idRows.Scan(&id); err != nil {
			idRows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	idRows.Close()
	if err := idRows.Err(); err != nil {
		return nil, err
	}
	out := []api.Command{}
	for _, id := range ids {
		row := tx.QueryRowContext(ctx,
			`UPDATE commands SET status = ?, updated_at = ? WHERE id = ? AND status = ? RETURNING `+commandCols,
			api.CommandDispatched, time.Now().Unix(), id, api.CommandPending)
		c, err := scanCommand(s.box, row)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		} else if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// CompleteCommand stores a result for a command owned by deviceID.
func (s *Store) CompleteCommand(ctx context.Context, deviceID, id string, res api.CommandResult) (*api.Command, error) {
	status := api.CommandSucceeded
	if !res.OK {
		status = api.CommandFailed
	}
	row := s.db.QueryRowContext(ctx,
		`UPDATE commands SET status = ?, output = ?, error = ?, updated_at = ? WHERE id = ? AND device_id = ? AND status != ? RETURNING `+commandCols,
		status, res.Output, res.Error, time.Now().Unix(), id, deviceID, api.CommandCancelled)
	c, err := scanCommand(s.box, row)
	if err == nil && (c.Args["password"] != "" || c.Args["join_token"] != "") {
		// A share password or first-boot join token is only needed until the agent has it; don't keep it in the history.
		delete(c.Args, "password")
		delete(c.Args, "join_token")
		s.db.ExecContext(ctx, `UPDATE commands SET args = ? WHERE id = ?`, mustJSON(c.Args), c.ID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		var n int
		s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM commands WHERE id = ? AND device_id = ? AND status = ?`, id, deviceID, api.CommandCancelled).Scan(&n)
		if n > 0 {
			return nil, ErrCancelled
		}
		return nil, ErrNotFound
	}
	return c, err
}

// ErrCancelled is returned when an agent reports the result of a command that was cancelled.
var ErrCancelled = errors.New("command was cancelled")

// CancelCommand cancels a command that has not finished; it reports whether it was still open.
func (s *Store) CancelCommand(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE commands SET status = ?, error = 'cancelled', updated_at = ? WHERE id = ? AND status IN (?, ?)`,
		api.CommandCancelled, time.Now().Unix(), id, api.CommandPending, api.CommandDispatched)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RecentlyCancelled lists a device's commands cancelled since the cutoff.
func (s *Store) RecentlyCancelled(ctx context.Context, deviceID string, since time.Time) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM commands WHERE device_id = ? AND status = ? AND updated_at >= ?`,
		deviceID, api.CommandCancelled, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// TouchDispatched restarts the clock on a device's waiting commands. An agent runs one command
// at a time, so each result means the queue behind it has only now moved up.
func (s *Store) TouchDispatched(ctx context.Context, deviceID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE commands SET updated_at = ? WHERE device_id = ? AND status = ?`,
		time.Now().Unix(), deviceID, api.CommandDispatched)
	return err
}

// CommandsAhead counts the unfinished commands a device will run before this one.
func (s *Store) CommandsAhead(ctx context.Context, id string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM commands a JOIN commands c ON c.id = ? AND a.device_id = c.device_id
		 WHERE a.rowid < c.rowid AND a.status IN (?, ?) AND c.status IN (?, ?)`,
		id, api.CommandPending, api.CommandDispatched, api.CommandPending, api.CommandDispatched).Scan(&n)
	return n, err
}

// dataCommandExtra is the extra time backups and restores get over other commands: the agent
// itself allows them six hours, for large volumes on small machines.
const dataCommandExtra = 6 * time.Hour

// ExpireCommands fails commands that were never picked up (pending before pendingCutoff) or
// never answered (dispatched before dispatchedCutoff), along with any deployment they drive.
func (s *Store) ExpireCommands(ctx context.Context, pendingCutoff, dispatchedCutoff time.Time) (int64, error) {
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx,
		`UPDATE commands SET status = ?, error = 'timed out waiting for agent', updated_at = ?
		 WHERE (status = ? AND updated_at < ?)
		    OR (status = ? AND updated_at < CASE WHEN action IN (?, ?) THEN ? ELSE ? END)`,
		api.CommandFailed, now, api.CommandPending, pendingCutoff.Unix(), api.CommandDispatched,
		api.ActionBackup, api.ActionRestore, dispatchedCutoff.Add(-dataCommandExtra).Unix(), dispatchedCutoff.Unix())
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return n, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT d.id FROM deployments d JOIN commands c ON c.id = d.command_id
		 WHERE c.status = ? AND d.status IN (?, ?)`, api.CommandFailed, DeploymentQueued, DeploymentRunning)
	if err != nil {
		return n, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return n, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if err := s.FinishDeployment(ctx, id, false, "timed out waiting for agent"); err != nil {
			return n, err
		}
	}
	return n, nil
}

// --- events ---

func (s *Store) AddEvent(ctx context.Context, deviceID, level, kind, message string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO events(device_id, level, kind, message, created_at) VALUES(?, ?, ?, ?, ?)`,
		deviceID, level, kind, message, time.Now().Unix())
	return err
}

// PruneEvents keeps the newest keep events and deletes the rest.
func (s *Store) PruneEvents(ctx context.Context, keep int) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE id <= (SELECT COALESCE(MAX(id), 0) FROM events) - ?`, keep)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListEvents returns the newest events, optionally for one device.
func (s *Store) ListEvents(ctx context.Context, deviceID string, limit int) ([]Event, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT id, device_id, level, kind, message, created_at FROM events`
	args := []any{}
	if deviceID != "" {
		q += ` WHERE device_id = ?`
		args = append(args, deviceID)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var created int64
		if err := rows.Scan(&e.ID, &e.DeviceID, &e.Level, &e.Kind, &e.Message, &created); err != nil {
			return nil, err
		}
		e.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}
