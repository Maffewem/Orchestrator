package store

// AI workspace storage. Everything here is additive and self-contained: four tables nothing else
// reads, created on demand. Removing the feature leaves them behind unused; DROP TABLE removes them.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// RoleWorkspace is the role stored on an AI workspace's own API key. It is deliberately not a
// role RoleRank knows, so code that predates (or has dropped) the feature treats such a key as
// having no access at all, rather than as an ordinary operator key.
const RoleWorkspace = "workspace"

const aiWorkspaceSchema = `
CREATE TABLE IF NOT EXISTS ai_workspaces (
	id          TEXT PRIMARY KEY,
	name        TEXT NOT NULL UNIQUE,
	device_id   TEXT NOT NULL,
	project_id  TEXT NOT NULL DEFAULT '',
	key_id      TEXT NOT NULL DEFAULT '',
	config      TEXT NOT NULL DEFAULT '{}',
	created_by  TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS ai_workspace_resources (
	workspace_id TEXT NOT NULL REFERENCES ai_workspaces(id) ON DELETE CASCADE,
	project_id   TEXT NOT NULL,
	created_at   INTEGER NOT NULL,
	PRIMARY KEY (workspace_id, project_id)
);
CREATE TABLE IF NOT EXISTS ai_workspace_approvals (
	id           TEXT PRIMARY KEY,
	workspace_id TEXT NOT NULL REFERENCES ai_workspaces(id) ON DELETE CASCADE,
	kind         TEXT NOT NULL,
	summary      TEXT NOT NULL,
	payload      TEXT NOT NULL DEFAULT '{}',
	status       TEXT NOT NULL DEFAULT 'pending',
	result       TEXT NOT NULL DEFAULT '',
	decided_by   TEXT NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL,
	decided_at   INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS ai_workspace_audit (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	workspace_id TEXT NOT NULL,
	actor        TEXT NOT NULL,
	action       TEXT NOT NULL,
	detail       TEXT NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS ai_workspace_audit_ws ON ai_workspace_audit(workspace_id, id);
`

// AI workspace access modes (how the workspace may reach Docker).
const (
	WSModeAPI   = "api"   // no Docker access: everything goes through its scoped Orchestrator key
	WSModeProxy = "proxy" // a Docker socket proxy sidecar, read-only unless writes are switched on
	WSModeDinD  = "dind"  // a private Docker daemon in a privileged sandbox container
	WSModeSock  = "sock"  // the host's Docker socket (root on the device)
)

// WorkspaceConfig is what an administrator chose for a workspace.
type WorkspaceConfig struct {
	Mode string `json:"mode"`
	// ProxyWrites lets the proxy mode change containers, not only read them.
	ProxyWrites bool `json:"proxy_writes,omitempty"`
	// ReadAll lets the workspace's key read every project (secrets masked). Writes stay limited to
	// the projects it created.
	ReadAll  bool    `json:"read_all,omitempty"`
	CPUs     float64 `json:"cpus,omitempty"`
	MemoryMB int     `json:"memory_mb,omitempty"`
	// Sidecar is the project that runs the socket proxy or the Docker-in-Docker daemon.
	SidecarID string `json:"sidecar_id,omitempty"`
	Network   string `json:"network,omitempty"`
	Image     string `json:"image"`
	// Credential names the environment variable that holds the Claude credential.
	Credential string `json:"credential"`
	// Claude Code upkeep (see internal/server/aiworkspace_claude.go). Updating is on unless switched off.
	NoClaudeUpdate bool `json:"no_claude_update,omitempty"`
	// AutoRelaunch restarts `claude --continue` inside the session when Claude exits.
	AutoRelaunch bool `json:"auto_relaunch,omitempty"`
	// ClaudeRequest is an action (check, update or restart) waiting for the container to collect.
	ClaudeRequest string `json:"claude_request,omitempty"`
	// Claude is what the container last reported about its Claude Code install.
	Claude *ClaudeStatus `json:"claude,omitempty"`
	// Cluster is how the workspace takes part in clustering. The zero value changes nothing.
	Cluster WorkspaceCluster `json:"cluster,omitempty"`
	// SSH is the optional key-only SSH server inside the workspace. Nil or disabled means no sshd.
	SSH *WorkspaceSSH `json:"ssh,omitempty"`
}

// WorkspaceSSH is the opt-in SSH access to a workspace's tmux session.
type WorkspaceSSH struct {
	Enabled bool `json:"enabled"`
	// Port is the host port that forwards to sshd in the container.
	Port int `json:"port"`
	// LAN publishes the port on every interface; otherwise it is bound to 127.0.0.1 (for a tunnel).
	LAN bool `json:"lan,omitempty"`
	// Keys are the public keys that may sign in. There is no password login.
	Keys []string `json:"keys,omitempty"`
}

// WorkspaceCluster is a workspace's clustering choices. AllowedDevices is both the failover
// target list for the workspace and the placement rule for the projects it creates.
type WorkspaceCluster struct {
	// Failover lets the workspace (and the projects it creates) move to another device when theirs
	// stays offline, subject to the server-wide failover switch on the Cluster page.
	Failover bool `json:"failover,omitempty"`
	// AllowedDevices limits where the workspace may fail over to and where its projects may be
	// placed or replicated. Empty means the workspace's own device only for placement, any device
	// for failover.
	AllowedDevices []string `json:"allowed_devices,omitempty"`
	// StartEmpty lets failover go ahead when the server has no backup of the workspace; Claude's
	// files and sign-in are then gone and the session starts fresh.
	StartEmpty bool `json:"start_empty,omitempty"`
	// Replicate gives every project the workspace creates an independent copy on each other allowed device.
	Replicate bool `json:"replicate,omitempty"`
}

// ClaudeStatus is the container's own report of its Claude Code install.
type ClaudeStatus struct {
	Version    string `json:"version"`           // installed (what the next start runs)
	Running    string `json:"running,omitempty"` // what the current session was started with
	Latest     string `json:"latest,omitempty"`  // newest release the container could see
	State      string `json:"state"`             // idle, updating, failed
	Note       string `json:"note,omitempty"`
	ReportedAt int64  `json:"reported_at"`
	UpdatedAt  int64  `json:"updated_at,omitempty"`
}

type AIWorkspace struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	DeviceID  string          `json:"device_id"`
	ProjectID string          `json:"project_id"`
	KeyID     string          `json:"key_id"`
	Config    WorkspaceConfig `json:"config"`
	CreatedBy string          `json:"created_by"`
	CreatedAt time.Time       `json:"created_at"`
}

const aiWorkspaceCols = `id, name, device_id, project_id, key_id, config, created_by, created_at`

func scanWorkspace(r interface{ Scan(...any) error }) (*AIWorkspace, error) {
	var w AIWorkspace
	var cfg string
	var created int64
	if err := r.Scan(&w.ID, &w.Name, &w.DeviceID, &w.ProjectID, &w.KeyID, &cfg, &w.CreatedBy, &created); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(cfg), &w.Config)
	w.CreatedAt = time.Unix(created, 0).UTC()
	return &w, nil
}

func (s *Store) ensureAIWorkspace() error {
	_, err := s.db.Exec(aiWorkspaceSchema)
	return err
}

func (s *Store) CreateAIWorkspace(ctx context.Context, w *AIWorkspace) error {
	if err := s.ensureAIWorkspace(); err != nil {
		return err
	}
	w.ID, w.CreatedAt = newID("aiw_"), time.Now().UTC().Truncate(time.Second)
	cfg, _ := json.Marshal(w.Config)
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_workspaces(`+aiWorkspaceCols+`) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.Name, w.DeviceID, w.ProjectID, w.KeyID, string(cfg), w.CreatedBy, w.CreatedAt.Unix())
	if isUnique(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) UpdateAIWorkspace(ctx context.Context, w *AIWorkspace) error {
	cfg, _ := json.Marshal(w.Config)
	_, err := s.db.ExecContext(ctx, `UPDATE ai_workspaces SET device_id = ?, project_id = ?, key_id = ?, config = ? WHERE id = ?`, w.DeviceID, w.ProjectID, w.KeyID, string(cfg), w.ID)
	return err
}

func (s *Store) GetAIWorkspace(ctx context.Context, id string) (*AIWorkspace, error) {
	if err := s.ensureAIWorkspace(); err != nil {
		return nil, err
	}
	w, err := scanWorkspace(s.db.QueryRowContext(ctx, `SELECT `+aiWorkspaceCols+` FROM ai_workspaces WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return w, err
}

// AIWorkspaceByKey returns the workspace that owns an API key.
func (s *Store) AIWorkspaceByKey(ctx context.Context, keyID string) (*AIWorkspace, error) {
	if err := s.ensureAIWorkspace(); err != nil {
		return nil, err
	}
	w, err := scanWorkspace(s.db.QueryRowContext(ctx, `SELECT `+aiWorkspaceCols+` FROM ai_workspaces WHERE key_id = ?`, keyID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return w, err
}

func (s *Store) ListAIWorkspaces(ctx context.Context) ([]*AIWorkspace, error) {
	if err := s.ensureAIWorkspace(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+aiWorkspaceCols+` FROM ai_workspaces ORDER BY created_at, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AIWorkspace{}
	for rows.Next() {
		w, err := scanWorkspace(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAIWorkspace(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM ai_workspace_audit WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	s.db.ExecContext(ctx, `DELETE FROM ai_workspace_resources WHERE workspace_id = ?`, id)
	s.db.ExecContext(ctx, `DELETE FROM ai_workspace_approvals WHERE workspace_id = ?`, id)
	_, err := s.db.ExecContext(ctx, `DELETE FROM ai_workspaces WHERE id = ?`, id)
	return err
}

// --- projects a workspace created ---

func (s *Store) AddAIWorkspaceResource(ctx context.Context, workspaceID, projectID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO ai_workspace_resources(workspace_id, project_id, created_at) VALUES(?, ?, ?)`, workspaceID, projectID, time.Now().Unix())
	return err
}

func (s *Store) AIWorkspaceOwns(ctx context.Context, workspaceID, projectID string) bool {
	var n int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_workspace_resources WHERE workspace_id = ? AND project_id = ?`, workspaceID, projectID).Scan(&n)
	return n > 0
}

// AIWorkspaceOf returns the workspace that created a project, or "" when it was not made by one.
func (s *Store) AIWorkspaceOf(ctx context.Context, projectID string) string {
	var id string
	s.db.QueryRowContext(ctx, `SELECT workspace_id FROM ai_workspace_resources WHERE project_id = ?`, projectID).Scan(&id)
	return id
}

func (s *Store) ListAIWorkspaceResources(ctx context.Context, workspaceID string) ([]string, error) {
	if err := s.ensureAIWorkspace(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT project_id FROM ai_workspace_resources WHERE workspace_id = ? ORDER BY created_at, rowid`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) CountAIWorkspaceResources(ctx context.Context, workspaceID string) int {
	var n int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ai_workspace_resources WHERE workspace_id = ?`, workspaceID).Scan(&n)
	return n
}

// --- approvals ---

type AIApproval struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspace_id"`
	Kind        string          `json:"kind"`
	Summary     string          `json:"summary"`
	Payload     json.RawMessage `json:"-"`      // sealed at rest, and never sent to a browser or a workspace
	Status      string          `json:"status"` // pending, approved, denied, failed
	Result      string          `json:"result,omitempty"`
	DecidedBy   string          `json:"decided_by,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	DecidedAt   *time.Time      `json:"decided_at,omitempty"`
}

const approvalCols = `id, workspace_id, kind, summary, payload, status, result, decided_by, created_at, decided_at`

func (s *Store) scanApproval(r interface{ Scan(...any) error }) (*AIApproval, error) {
	var a AIApproval
	var payload string
	var created, decided int64
	if err := r.Scan(&a.ID, &a.WorkspaceID, &a.Kind, &a.Summary, &payload, &a.Status, &a.Result, &a.DecidedBy, &created, &decided); err != nil {
		return nil, err
	}
	a.Payload = json.RawMessage(payload)
	if s != nil && s.box != nil {
		if p, ok := s.box.open(payload); ok {
			a.Payload = json.RawMessage(p)
		}
	}
	a.CreatedAt = time.Unix(created, 0).UTC()
	if decided > 0 {
		t := time.Unix(decided, 0).UTC()
		a.DecidedAt = &t
	}
	return &a, nil
}

func (s *Store) CreateAIApproval(ctx context.Context, a *AIApproval) error {
	if err := s.ensureAIWorkspace(); err != nil {
		return err
	}
	a.ID, a.Status, a.CreatedAt = newID("apr_"), "pending", time.Now().UTC().Truncate(time.Second)
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_workspace_approvals(`+approvalCols+`) VALUES(?, ?, ?, ?, ?, 'pending', '', '', ?, 0)`,
		a.ID, a.WorkspaceID, a.Kind, a.Summary, s.sealSecret(string(a.Payload)), a.CreatedAt.Unix())
	return err
}

func (s *Store) GetAIApproval(ctx context.Context, id string) (*AIApproval, error) {
	if err := s.ensureAIWorkspace(); err != nil {
		return nil, err
	}
	a, err := s.scanApproval(s.db.QueryRowContext(ctx, `SELECT `+approvalCols+` FROM ai_workspace_approvals WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

// ListAIApprovals returns a workspace's approvals, or every workspace's when workspaceID is empty.
func (s *Store) ListAIApprovals(ctx context.Context, workspaceID string, pendingOnly bool) ([]*AIApproval, error) {
	if err := s.ensureAIWorkspace(); err != nil {
		return nil, err
	}
	q, args := `SELECT `+approvalCols+` FROM ai_workspace_approvals WHERE 1 = 1`, []any{}
	if workspaceID != "" {
		q += ` AND workspace_id = ?`
		args = append(args, workspaceID)
	}
	if pendingOnly {
		q += ` AND status = 'pending'`
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY created_at DESC, rowid DESC LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AIApproval{}
	for rows.Next() {
		a, err := s.scanApproval(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DecideAIApproval moves a pending approval to status; it reports false when it was already decided.
func (s *Store) DecideAIApproval(ctx context.Context, id, status, by, result string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE ai_workspace_approvals SET status = ?, decided_by = ?, result = ?, decided_at = ? WHERE id = ? AND status = 'pending'`,
		status, by, result, time.Now().Unix(), id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetAIApprovalResult rewrites the status and result of an approval after it has been carried out.
func (s *Store) SetAIApprovalResult(ctx context.Context, id, status, result string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE ai_workspace_approvals SET status = ?, result = ? WHERE id = ?`, status, result, id)
	return err
}

// --- audit ---

type AIAudit struct {
	ID          int64     `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	Actor       string    `json:"actor"` // "workspace" for what it did itself, otherwise a person
	Action      string    `json:"action"`
	Detail      string    `json:"detail"`
	CreatedAt   time.Time `json:"created_at"`
}

func (s *Store) AddAIAudit(ctx context.Context, workspaceID, actor, action, detail string) error {
	if err := s.ensureAIWorkspace(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO ai_workspace_audit(workspace_id, actor, action, detail, created_at) VALUES(?, ?, ?, ?, ?)`, workspaceID, actor, action, detail, time.Now().Unix())
	if err == nil {
		s.db.ExecContext(ctx, `DELETE FROM ai_workspace_audit WHERE workspace_id = ? AND id NOT IN (SELECT id FROM ai_workspace_audit WHERE workspace_id = ? ORDER BY id DESC LIMIT 1000)`, workspaceID, workspaceID)
	}
	return err
}

func (s *Store) ListAIAudit(ctx context.Context, workspaceID string, limit int) ([]*AIAudit, error) {
	if err := s.ensureAIWorkspace(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, workspace_id, actor, action, detail, created_at FROM ai_workspace_audit WHERE workspace_id = ? ORDER BY id DESC LIMIT ?`, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AIAudit{}
	for rows.Next() {
		var a AIAudit
		var created int64
		if err := rows.Scan(&a.ID, &a.WorkspaceID, &a.Actor, &a.Action, &a.Detail, &created); err != nil {
			return nil, err
		}
		a.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, &a)
	}
	return out, rows.Err()
}

// CreateWorkspaceKey stores an API key that may only be used by an AI workspace (see RoleWorkspace).
func (s *Store) CreateWorkspaceKey(ctx context.Context, name, createdBy string) (*APIKey, string, error) {
	return s.CreateAPIKey(ctx, name, RoleWorkspace, createdBy, time.Time{}, nil)
}
