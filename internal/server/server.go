// Package server is the Orchestrator control plane: the agent API, the admin API and the dashboard.
package server

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Maffewem/Orchestrator/internal/agent"
	"github.com/Maffewem/Orchestrator/internal/store"
)

const (
	settingJoinToken = "join_token"
	settingAdminHash = "admin_token_hash"
)

type Config struct {
	// HeartbeatInterval is how often agents are asked to check in.
	HeartbeatInterval time.Duration
	// AdminToken, when set, overrides the generated admin token.
	AdminToken string
	// UI is the built dashboard (index.html at its root). May be nil.
	UI      fs.FS
	Version string
	Logger  *slog.Logger
	// GitHubAPI is the GitHub REST base URL; tests point it at a fake.
	GitHubAPI string
	// DownloadsDir holds agent binaries (orchestrator-agent-linux-<arch>) for /install.sh.
	DownloadsDir string
	// PollInterval is how often GitHub projects are checked for new commits. Zero uses
	// the default of 60s; negative disables polling.
	PollInterval time.Duration
	// CloudflareInterval is how often Cloudflare Pages and Workers projects are checked on.
	// Zero uses the default of 2 minutes; negative disables it.
	CloudflareInterval time.Duration
	// BuildImage is the image Cloudflare builds run in (default node:22-bookworm-slim).
	BuildImage string
	// BuildDir is where Cloudflare projects are built (default: the system temp directory).
	BuildDir string
	// BackupDir holds container backup archives.
	BackupDir string
	// DBPath and Restart let a server backup be restored: the database is swapped in at
	// the next start, so the process must be restarted by whatever supervises it.
	DBPath  string
	Restart func()
	// DockerHost is the engine used for self-updates (default: the local socket).
	DockerHost string
	// TrustedProxies lists the reverse proxies (IPs or CIDRs) whose X-Forwarded-For header is
	// believed when working out a visitor's address for login throttling.
	TrustedProxies string
}

type Server struct {
	identity         ed25519.PrivateKey // proves to agents that this is their server; see discover.go
	netNotes         netNotices         // recent network changes per device; see connectivity.go
	routes           []routeInfo        // the registered API routes, for the OpenAPI document
	restores         restoreRuns        // guards safe restores; see saferestore.go
	dismissed        dismissals         // acknowledged or expected container failures; see containerissues.go
	store            *store.Store
	cfg              Config
	log              *slog.Logger
	adminHash        string
	githubAPI        string
	cloudflareAPI    string
	metrics          *metricsHistory
	hist             *deviceHistory
	blade            bladeReleases   // newest Compute Blade release and automatic updates; see bladeinstall.go
	thermal          thermalStatuses // each agent's last thermal report; see thermalpolicy.go
	wstats           *workerStats
	logins           limiter
	gateOK           gateCache // recently verified worker-login credentials; see auth.go
	trusted          []*net.IPNet
	sums             sync.Map // agent binary name -> [stamp, sha256]
	cfdMu            sync.Mutex
	cfMgmtURL        string // Cloudflare tunnel log stream endpoint; empty means the default (tests override it)
	tunnelLogs       tunnelLogHub
	meshMu           sync.Mutex // one mesh join or leave is set up at a time
	externalMu       sync.Mutex // one change to the external address at a time
	tunnelApply      sync.Mutex // serialises read-then-write of a tunnel's ingress rules
	tunnelCreate     sync.Mutex // one tunnel is created at a time, so a device never gets two
	cfdLatest        string     // newest cloudflared release, see tunnel_update.go
	cfdTried         time.Time  // last lookup, successful or not
	cfdURL           string     // release lookup URL; tests point it elsewhere
	mig              migrations
	links            sync.Map      // device id -> whether its last heartbeat used HTTPS
	migratePoll      time.Duration // test hook; 2s when zero
	cluster          clusterState
	keep             sync.Mutex    // one data choice at a time
	moveTick         time.Duration // test hook: how often a server move polls; 2s when zero
	moveFrozen       atomic.Bool   // a server move is under way: dashboard changes are paused
	standbyTo        atomic.Pointer[string]
	haRole           atomic.Pointer[string] // see ha.go
	haEpoch          atomic.Int64
	haPeer           atomic.Pointer[string] // the paired standby's address, on an active server
	stale            staleServers           // stale servers agents reported, see fence.go
	haLastPull       atomic.Int64           // unix time the standby last fetched a copy
	haTick           time.Duration          // test hook; 15s when zero
	haAuto           haAutoState            // standby: agents seen knocking, see ha_auto.go
	haRestartIn      time.Duration          // test hook: overrides the delay before an HA restart
	lastHousekeeping atomic.Int64           // unix time of the last hourly cleanup

	docker *agent.Docker // nil when no Docker client could be configured
	up     *updateState

	pollMu sync.Mutex
	// previewMu serialises preview syncs so a webhook and the poller can't race.
	previewMu     sync.Mutex
	envMu         sync.Mutex // guards the stored example-env findings
	envCheckMu    sync.Mutex // one example-env check at a time
	streams       *streamHub
	flashing      identifyHub // devices that are flashing their LEDs; see hardware.go
	sso           ssoState
	https         httpsState
	ssoGitHubURL  string // overrides https://github.com in tests
	oauth         oauthState
	oauthOverride map[string][2]string // tests: provider -> {auth URL, token URL}
	graphURL      string               // tests: OneDrive drive lookup
	polled        map[string]string    // project ID -> last commit SHA the poller acted on

	// Cloudflare deployments are built by the server itself.
	cfBoxer     cfBoxFactory        // nil: a Docker container; tests replace it
	cfRuns      sync.Map            // deployment ID -> cancel func of the build carrying it out
	cfLocks     sync.Map            // "kind/name" -> *sync.Mutex, one build per Cloudflare target at a time
	cfSem       chan struct{}       // limits concurrent builds
	cfVerifyURL func(string) string // test hook: where a new deployment's URL is really fetched
	cfWait      time.Duration       // test hook: pause between checks of a new deployment; 5s when zero
}

// New prepares the server. It returns a freshly generated admin token when one had to be
// created, so the caller can show it once; otherwise the returned token is empty.
func New(ctx context.Context, st *store.Store, cfg Config) (*Server, string, error) {
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = 5 * time.Second
	}
	if cfg.BackupDir == "" {
		cfg.BackupDir = filepath.Join(os.TempDir(), "orchestrator-backups")
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = 60 * time.Second
	}
	if cfg.CloudflareInterval == 0 {
		cfg.CloudflareInterval = 2 * time.Minute
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.GitHubAPI == "" {
		cfg.GitHubAPI = "https://api.github.com"
	}
	trusted, err := parseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		return nil, "", err
	}
	if cfg.DockerHost == "" {
		cfg.DockerHost = "unix:///var/run/docker.sock"
	}
	s := &Server{store: st, cfg: cfg, log: cfg.Logger, githubAPI: cfg.GitHubAPI, cloudflareAPI: "https://api.cloudflare.com/client/v4", metrics: newMetricsHistory(720), hist: newDeviceHistory(), wstats: newWorkerStats(), polled: map[string]string{}, up: newUpdateState(), streams: newStreamHub(), trusted: trusted, cfSem: make(chan struct{}, cfMaxConcurrentBuilds)}
	s.streams.onEnd = s.auditEnd
	s.docker, _ = agent.NewDocker(cfg.DockerHost)
	s.mig.persist = s.persistMigration

	for _, key := range []string{settingJoinToken, settingWebhookSecret} {
		if _, err := st.GetSetting(ctx, key); errors.Is(err, store.ErrNotFound) {
			if err := st.SetSetting(ctx, key, store.NewToken()); err != nil {
				return nil, "", err
			}
		} else if err != nil {
			return nil, "", err
		}
	}

	if err := s.loadIdentity(ctx); err != nil {
		return nil, "", err
	}
	s.loadMoveState(ctx)

	var generated string
	switch {
	case cfg.AdminToken != "":
		s.adminHash = store.HashToken(cfg.AdminToken)
	default:
		h, err := st.GetSetting(ctx, settingAdminHash)
		if errors.Is(err, store.ErrNotFound) {
			generated = store.NewToken()
			h = store.HashToken(generated)
			if err := st.SetSetting(ctx, settingAdminHash, h); err != nil {
				return nil, "", err
			}
		} else if err != nil {
			return nil, "", err
		}
		s.adminHash = h
	}
	return s, generated, nil
}

// offlineAfter is how long a device may stay silent before it is reported offline.
func (s *Server) offlineAfter() time.Duration { return 3 * s.cfg.HeartbeatInterval }

// Run performs background housekeeping until ctx is cancelled.
func (s *Server) Run(ctx context.Context) {
	s.loadHAState(ctx)
	go s.haLoop(ctx)
	go s.externalLoop(ctx)
	if s.haStandby() {
		<-ctx.Done() // a standby only syncs: no loops, no sweeps, no devices
		return
	}
	s.recoverCloudflare(ctx)
	s.recoverMove(ctx)
	go s.cfMonitorLoop(ctx)
	s.primeMetrics(ctx)
	go s.metricsPruneLoop(ctx)
	go s.pollLoop(ctx)
	go s.updateLoop(ctx)
	go s.backupLoop(ctx)
	s.startHTTPS(ctx)
	s.recoverMigrations(ctx)
	s.repairRenamed(ctx)
	go s.afterBoot(ctx)
	t := time.NewTicker(s.cfg.HeartbeatInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sweep(ctx)
		}
	}
}

func (s *Server) sweep(ctx context.Context) {
	gone, err := s.store.MarkOffline(ctx, time.Now().Add(-s.offlineAfter()))
	if err != nil {
		s.log.Error("mark offline", "err", err)
	}
	for _, d := range gone {
		s.event(ctx, d.ID, "warning", "device.offline", d.Name+" stopped responding")
	}
	if ended, err := s.store.ExpireMaintenance(ctx, time.Now()); err != nil {
		s.log.Error("expire maintenance", "err", err)
	} else {
		for _, d := range ended {
			s.event(ctx, d.ID, "info", "device.maintenance", d.Name+" left maintenance mode (the scheduled end time passed)")
		}
	}
	s.clusterSweep(ctx)
	s.housekeeping(ctx)
	if _, err := s.store.ExpireCommands(ctx, time.Now().Add(-2*time.Minute), time.Now().Add(-30*time.Minute)); err != nil {
		s.log.Error("expire commands", "err", err)
	}
}

// maxEvents is how many activity entries are kept; older ones are deleted (about 30 MB at most).
const maxEvents = 200_000

// housekeeping runs hourly: it removes expired sign-in sessions and trims the activity log, so
// neither grows for ever.
func (s *Server) housekeeping(ctx context.Context) {
	last := s.lastHousekeeping.Load()
	if now := time.Now().Unix(); now-last < 3600 || !s.lastHousekeeping.CompareAndSwap(last, now) {
		return
	}
	if err := s.store.PurgeSessions(ctx); err != nil {
		s.log.Error("purge sessions", "err", err)
	}
	if n, err := s.store.PruneEvents(ctx, maxEvents); err != nil {
		s.log.Error("prune events", "err", err)
	} else if n > 0 {
		s.log.Info("trimmed the activity log", "deleted", n)
	}
}

func (s *Server) event(ctx context.Context, deviceID, level, kind, msg string) {
	if err := s.store.AddEvent(ctx, deviceID, level, kind, msg); err != nil {
		s.log.Error("add event", "err", err)
	}
	s.dispatch(deviceID, level, kind, msg)
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.cfg.Version})
	})

	// Agent API: register with the join token, then authenticate with the per-device token.
	mux.HandleFunc("POST /api/agent/register", s.handleRegister)
	mux.HandleFunc("GET /api/agent/identify", s.handleIdentify)
	mux.Handle("POST /api/agent/heartbeat", s.agentAuth(s.handleHeartbeat))
	mux.Handle("POST /api/agent/commands/{id}/result", s.agentAuth(s.handleCommandResult))
	mux.Handle("POST /api/agent/deployments/{id}/steps/{idx}", s.agentAuth(s.handleStepUpdate))
	mux.Handle("POST /api/agent/backups/{id}", s.agentAuth(s.handleUploadBackup))
	mux.Handle("GET /api/agent/backups/{id}", s.agentAuth(s.handleAgentDownloadBackup))
	mux.Handle("GET /api/agent/streams", s.agentAuth(s.handleAgentStreamPoll))
	mux.Handle("POST /api/agent/streams/{id}/output", s.agentAuth(s.handleAgentStreamOutput))
	mux.Handle("GET /api/agent/streams/{id}/input", s.agentAuth(s.handleAgentStreamInput))
	mux.Handle("GET /api/agent/server-backups/{name}", s.agentAuth(s.handleAgentServerBackup))
	mux.Handle("PUT /api/agent/server-backups/{name}", s.agentAuth(s.handleAgentServerBackupUpload))
	mux.Handle("GET /api/agent/images/{id}", s.agentAuth(s.handleAgentImage))
	mux.Handle("GET /api/agent/update", s.agentAuth(s.handleAgentUpdateInfo))

	// GitHub push webhooks, authenticated by their HMAC signature.
	mux.HandleFunc("POST /api/github/webhook", s.handleGitHubWebhook)

	// Admin API used by the dashboard.
	s.routes = nil
	admin := func(pattern string, h http.HandlerFunc) {
		s.routes = append(s.routes, routeInfo{pattern, routeRole(pattern)})
		mux.Handle(pattern, s.authed(pattern, h))
	}
	mux.HandleFunc("GET /api/openapi.json", s.handleOpenAPI)
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/setup", s.handleSetup)
	mux.HandleFunc("GET /api/auth/sso/providers", s.handleSSOProviders)
	mux.HandleFunc("GET /api/auth/sso/{provider}/start", s.handleSSOStart)
	mux.HandleFunc("GET /api/auth/sso/{provider}/callback", s.handleSSOCallback)
	mux.HandleFunc("POST /api/auth/sso/exchange", s.handleSSOExchange)
	mux.HandleFunc("GET /api/backup-oauth/callback", s.handleBackupOAuthCallback)
	mux.HandleFunc("/api/gate/verify", s.handleGateVerify)
	admin("GET /api/auth/me", s.handleMe)
	admin("POST /api/auth/logout", s.handleLogout)
	admin("POST /api/auth/password", s.handleChangePassword)
	admin("POST /api/auth/sessions/revoke-others", s.handleRevokeOtherSessions)
	admin("GET /api/users", s.handleListUsers)
	admin("POST /api/users", s.handleCreateUser)
	admin("PATCH /api/users/{id}", s.handleUpdateUser)
	admin("DELETE /api/users/{id}", s.handleDeleteUser)
	admin("GET /api/overview", s.handleOverview)
	admin("GET /api/alerts", s.handleAlerts)
	admin("POST /api/device-setups", s.handleCreateDeviceSetup)
	admin("GET /api/devices", s.handleListDevices)
	admin("GET /api/devices/{id}", s.handleGetDevice)
	admin("GET /api/devices/{id}/metrics", s.handleDeviceMetrics)
	admin("POST /api/devices/{id}/blade/install", s.handleBladeInstall)
	admin("GET /api/devices/{id}/thermal", s.handleGetThermal)
	admin("PUT /api/devices/{id}/thermal", s.handleSetThermal)
	admin("GET /api/devices/{id}/workers/{name}/metrics", s.handleWorkerMetrics)
	admin("GET /api/devices/{id}/workers/{name}/metrics/prefs", s.handleGetWorkerMetricPrefs)
	admin("PUT /api/devices/{id}/workers/{name}/metrics/prefs", s.handleSetWorkerMetricPrefs)
	admin("GET /api/projects/{id}/metrics", s.handleProjectMetrics)
	admin("GET /api/projects/{id}/metrics/prefs", s.handleGetProjectMetricPrefs)
	admin("PUT /api/projects/{id}/metrics/prefs", s.handleSetProjectMetricPrefs)
	admin("PATCH /api/devices/{id}", s.handleUpdateDevice)
	admin("POST /api/devices/{id}/network-notice/ack", s.handleAckNetNotice)
	admin("POST /api/devices/{id}/container-alerts/ack", s.handleAckContainerIssue)
	admin("DELETE /api/devices/{id}", s.handleDeleteDevice)
	admin("POST /api/devices/{id}/commands", s.handleCreateCommand)
	admin("GET /api/containers", s.handleListContainers)
	admin("POST /api/devices/{id}/adopt", s.handleAdopt)
	admin("POST /api/devices/{id}/proxy", s.handleEnableProxy)
	admin("POST /api/devices/{id}/containers/{cid}/backup", s.handleCreateBackup)
	admin("GET /api/system/update", s.handleUpdateStatus)
	admin("PUT /api/system/update/schedule", s.handleSetUpdateSchedule)
	admin("POST /api/system/update/check", s.handleUpdateCheck)
	admin("POST /api/system/update/apply", s.handleUpdateApply)
	admin("PUT /api/system/update/channel", s.handleSetChannel)
	admin("POST /api/system/update/agents", s.handleUpdateAgents)
	admin("GET /api/devices/{id}/workers/{name}/backup-policy", s.handleGetBackupPolicy)
	admin("PUT /api/devices/{id}/workers/{name}/backup-policy", s.handleSetBackupPolicy)
	admin("GET /api/backups/storage", s.handleBackupStorage)
	admin("GET /api/backups", s.handleListBackups)
	admin("GET /api/backups/{id}/download", s.handleDownloadBackup)
	admin("DELETE /api/backups/{id}", s.handleDeleteBackup)
	admin("POST /api/backups/{id}/restore", s.handleRestoreBackup)
	admin("GET /api/commands/{id}", s.handleGetCommand)
	admin("GET /api/events", s.handleListEvents)
	admin("GET /api/projects", s.handleListProjects)
	admin("POST /api/projects", s.handleCreateProject)
	admin("GET /api/projects/{id}", s.handleGetProject)
	admin("GET /api/projects/{id}/env", s.handleGetProjectEnv)
	admin("PUT /api/projects/{id}/env", s.handleSetProjectEnv)
	admin("POST /api/projects/{id}/env/dismiss", s.handleDismissNewEnv)
	admin("PATCH /api/projects/{id}", s.handleUpdateProject)
	admin("DELETE /api/projects/{id}", s.handleDeleteProject)
	admin("POST /api/projects/{id}/stack", s.handleStackAction)
	admin("GET /api/devices/{id}/mesh", s.handleGetMesh)
	admin("PUT /api/devices/{id}/mesh", s.handleSetMesh)
	admin("GET /api/devices/{id}/tunnel", s.handleGetTunnel)
	admin("GET /api/devices/{id}/tunnel/logs", s.handleTunnelLogs)
	admin("PUT /api/devices/{id}/tunnel", s.handleSetTunnel)
	admin("POST /api/devices/{id}/tunnel/create", s.handleCreateTunnel)
	admin("PUT /api/devices/{id}/tunnel/routes", s.handleSetTunnelRoutes)
	admin("GET /api/projects/{id}/tunnel", s.handleGetProjectTunnel)
	admin("PUT /api/projects/{id}/tunnel", s.handleSetProjectTunnel)
	admin("PUT /api/devices/{id}/tunnel/via", s.handleSetTunnelVia)
	admin("POST /api/devices/{id}/tunnel/update", s.handleUpdateTunnel)
	admin("PUT /api/devices/{id}/tunnel/auto-update", s.handleSetTunnelAutoUpdate)
	admin("POST /api/projects/{id}/deployments", s.handleDeployProject)
	admin("POST /api/projects/{id}/migrate", s.handleMigrateProject)
	admin("POST /api/devices/{id}/dedicated/check", s.handleCheckDedicated)
	admin("GET /api/devices/{id}/disks", s.handleListDisks)
	admin("POST /api/devices/{id}/disks/{action}", s.handleDiskAction)
	admin("GET /api/enrol-tokens", s.handleListEnrolTokens)
	admin("POST /api/enrol-tokens", s.handleCreateEnrolToken)
	admin("DELETE /api/enrol-tokens/{id}", s.handleRevokeEnrolToken)
	admin("GET /api/image-volumes", s.handleImageVolumes)
	admin("GET /api/image-search", s.handleImageSearch)
	admin("GET /api/github/inspect", s.handleInspectRepo)
	admin("GET /api/restores", s.handleListRestores)
	admin("GET /api/images", s.handleListImages)
	admin("POST /api/images", s.handleUploadImage)
	admin("DELETE /api/images/{id}", s.handleDeleteImage)
	admin("POST /api/devices/{id}/images/flash", s.handleFlashImage)
	admin("POST /api/devices/{id}/power", s.handleDevicePower)
	admin("GET /api/devices/{id}/boot", s.handleGetBoot)
	admin("POST /api/devices/{id}/boot", s.handleSetBoot)
	admin("GET /api/projects/{id}/migration", s.handleGetMigration)
	admin("GET /api/cluster", s.handleGetCluster)
	admin("PUT /api/cluster", s.handleSetCluster)
	admin("GET /api/cluster/history", s.handleClusterHistory)
	admin("PUT /api/projects/{id}/cluster", s.handleSetClusterPolicy)
	admin("POST /api/projects/{id}/cluster/replicas/{device}/retry", s.handleRetryReplica)
	admin("POST /api/projects/{id}/cluster/keep", s.handleKeepData)
	admin("GET /api/projects/{id}/deployments", s.handleListDeployments)
	admin("GET /api/deployments", s.handleListDeployments)
	admin("GET /api/deployments/{id}", s.handleGetDeployment)
	admin("POST /api/deployments/{id}/retry", s.handleRetryDeployment)
	admin("POST /api/deployments/{id}/cancel", s.handleCancelDeployment)
	admin("GET /api/github/repos", s.handleListGitHubRepos)
	admin("GET /api/projects/{id}/domains", s.handleGetDomains)
	admin("PUT /api/projects/{id}/domains/urls", s.handleSetURLs)
	admin("POST /api/projects/{id}/domains/check", s.handleCheckDomain)
	admin("POST /api/projects/{id}/domains", s.handleAddDomain)
	admin("DELETE /api/projects/{id}/domains/{did}", s.handleDeleteDomain)
	admin("PATCH /api/projects/{id}/domains/{did}", s.handleSetDomainAccess)
	admin("POST /api/deployments/{id}/rollback", s.handleRollback)
	admin("GET /api/projects/{id}/previews", s.handleListPreviews)
	admin("PUT /api/projects/{id}/previews/settings", s.handleSetPreviewSettings)
	admin("DELETE /api/projects/{id}/previews/{pid}", s.handleDeletePreview)
	admin("POST /api/devices/{id}/streams", s.handleOpenStream)
	admin("GET /api/devices/{id}/leds", s.handleListLEDs)
	admin("POST /api/devices/{id}/leds/identify", s.handleFlashLEDs)
	admin("PUT /api/devices/{id}/leds/config", s.handleSetLEDConfig)
	admin("GET /api/devices/{id}/ssh", s.handleSSHStatus)
	admin("POST /api/devices/{id}/ssh/check", s.handleSSHCheck)
	admin("PUT /api/devices/{id}/ssh/config", s.handleSSHConfig)
	admin("POST /api/devices/{id}/ssh/confirm", s.handleSSHConfirm)
	admin("POST /api/devices/{id}/ssh/keys", s.handleSSHAddKey)
	admin("POST /api/devices/{id}/ssh/keys/remove", s.handleSSHRemoveKey)
	admin("GET /api/streams/{id}/output", s.handleStreamOutput)
	admin("POST /api/streams/{id}/input", s.handleStreamInput)
	admin("DELETE /api/streams/{id}", s.handleCloseStream)
	admin("PUT /api/settings/domain", s.handleSetBaseDomain)
	admin("PUT /api/projects/{id}/domains/access", s.handleSetAccess)
	admin("GET /api/settings", s.handleGetSettings)
	admin("PUT /api/settings/github", s.handleSetGitHub)
	admin("PUT /api/settings/cloudflare", s.handleSetCloudflare)
	admin("PUT /api/settings/cloudflare/deploy", s.handleSetCloudflareDeploy)
	admin("GET /api/cloudflare/discover", s.handleCloudflareDiscover)
	admin("POST /api/cloudflare/import", s.handleCloudflareImport)
	admin("GET /api/projects/{id}/cloudflare", s.handleGetCloudflare)
	admin("GET /api/projects/{id}/cloudflare/remote", s.handleGetCloudflareRemote)
	admin("POST /api/projects/{id}/cloudflare/refresh", s.handleRefreshCloudflare)
	admin("PUT /api/projects/{id}/cloudflare/kind", s.handleSetCloudflareKind)
	admin("PUT /api/settings/ssl", s.handleSetSSL)
	admin("PUT /api/settings/agent-urls", s.handleSetAgentURLs)
	admin("PUT /api/settings/external-address", s.handleSetExternal)
	admin("GET /api/connectivity", s.handleConnectivity)
	admin("GET /api/server-move", s.handleGetMove)
	admin("POST /api/server-move", s.handleStartMove)
	admin("POST /api/server-move/switch", s.handleMoveSwitch)
	admin("POST /api/server-move/finish", s.handleMoveFinish)
	admin("POST /api/server-move/cancel", s.handleMoveCancel)
	admin("POST /api/server-move/accept", s.handleMoveAccept)
	admin("POST /api/server-move/back", s.handleMoveBack)
	admin("POST /api/server-move/export", s.handleMoveExport)
	mux.HandleFunc("POST /api/server-move/peer", s.handlePeer)
	mux.HandleFunc("GET /api/server-ha/snapshot", s.handleHASnapshot)
	mux.HandleFunc("POST /api/server-ha/fence", s.handleHAFence)
	mux.HandleFunc("POST /api/server-ha/standby-left", s.handleHAStandbyLeft)
	admin("GET /api/server-ha", s.handleHAStatus)
	admin("POST /api/server-ha/pair", s.handleHAPair)
	admin("POST /api/server-ha/join", s.handleHAJoin)
	admin("POST /api/server-ha/leave", s.handleHALeave)
	admin("POST /api/server-ha/promote", s.handleHAPromote)
	mux.Handle("GET "+moveBundlePath, s.agentAuth(s.handleMoveBundle))
	admin("PUT /api/settings/security", s.handleSetSecurity)
	admin("PUT /api/settings/temperature", s.handleSetTemperature)
	admin("GET /api/settings/device-metrics", s.handleGetDeviceMetricsSettings)
	admin("PUT /api/settings/device-metrics", s.handleSetDeviceMetricsSettings)
	admin("PUT /api/settings/docker-gc", s.handleSetDockerGC)
	admin("GET /api/devices/{id}/docker", s.handleDockerReport)
	admin("POST /api/devices/{id}/docker/prune", s.handleDockerPrune)
	admin("PUT /api/settings/sso", s.handleSetSSO)
	admin("GET /api/backup-oauth", s.handleGetBackupOAuth)
	admin("PUT /api/backup-oauth", s.handleSetBackupOAuth)
	admin("POST /api/backup-oauth/{provider}/start", s.handleBackupOAuthStart)
	admin("PUT /api/settings/https", s.handleSetHTTPS)
	admin("POST /api/settings/https/test", s.handleTestHTTPS)
	admin("POST /api/settings/https/publish-port", s.handlePublishHTTPSPort)
	admin("GET /api/server-backups", s.handleListServerBackups)
	admin("POST /api/server-backups", s.handleCreateServerBackup)
	admin("PUT /api/server-backups/destinations", s.handleSetBackupDests)
	admin("POST /api/server-backups/destinations/{id}/test", s.handleTestBackupDest)
	admin("PUT /api/server-backups/policy", s.handleSetServerBackupPolicy)
	admin("POST /api/server-backups/restore", s.handleRestoreServerUpload)
	admin("GET /api/server-backups/{name}/download", s.handleDownloadServerBackup)
	admin("DELETE /api/server-backups/{name}", s.handleDeleteServerBackup)
	admin("POST /api/server-backups/{name}/restore", s.handleRestoreServerBackup)
	admin("POST /api/server-backups/{name}/sync", s.handleSyncServerBackup)
	admin("POST /api/server-backups/{name}/verify", s.handleVerifyServerBackup)
	admin("PUT /api/settings/backup-password", s.handleSetBackupPassword)
	admin("PUT /api/settings/backup-plain-key", s.handleSetBackupPlainKey)
	admin("PUT /api/server-ha/auto", s.handleHASetAuto)
	admin("POST /api/settings/join-token/rotate", s.handleRotateJoinToken)
	admin("GET /api/api-keys", s.handleListAPIKeys)
	admin("POST /api/api-keys", s.handleCreateAPIKey)
	admin("PATCH /api/api-keys/{id}", s.handleUpdateAPIKey)
	admin("DELETE /api/api-keys/{id}", s.handleDeleteAPIKey)
	admin("GET /api/webhooks", s.handleListWebhooks)
	admin("POST /api/webhooks", s.handleCreateWebhook)
	admin("PATCH /api/webhooks/{id}", s.handleUpdateWebhook)
	admin("DELETE /api/webhooks/{id}", s.handleDeleteWebhook)
	admin("POST /api/webhooks/{id}/test", s.handleTestWebhook)
	admin("GET /api/webhooks/{id}/deliveries", s.handleListDeliveries)

	s.registerAIWorkspace(mux) // optional feature; see aiworkspace.go

	mux.HandleFunc("GET /install.sh", s.handleInstallScript)
	if s.cfg.DownloadsDir != "" {
		mux.Handle("GET /downloads/", http.StripPrefix("/downloads/", http.FileServer(http.Dir(s.cfg.DownloadsDir))))
	}

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "no such endpoint")
	})
	mux.Handle("/", s.uiHandler())
	return securityHeaders(s.httpsRedirect(s.haMiddleware(s.pausedMiddleware(mux))))
}

type ctxKey int

const deviceKey ctxKey = 0

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if t, ok := strings.CutPrefix(h, "Bearer "); ok {
		return strings.TrimSpace(t)
	}
	return ""
}

func (s *Server) agentAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := bearer(r)
		if tok == "" {
			writeError(w, http.StatusUnauthorized, "missing agent token")
			return
		}
		d, err := s.store.DeviceByToken(r.Context(), tok)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "unknown agent token")
			return
		} else if err != nil {
			s.internal(w, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), deviceKey, d)))
	})
}

func deviceFrom(r *http.Request) *store.Device { return r.Context().Value(deviceKey).(*store.Device) }

func (s *Server) uiHandler() http.Handler {
	if s.cfg.UI == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "dashboard not built: run `make web`", http.StatusNotFound)
		})
	}
	files := http.FileServerFS(s.cfg.UI)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if f, err := s.cfg.UI.Open(p); err == nil {
				f.Close()
				if strings.HasPrefix(p, "assets/") {
					// Vite hashes these names, so a given URL never changes content.
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				files.ServeHTTP(w, r)
				return
			}
		}
		// A missing asset must 404, not fall back to the HTML shell: a stale index.html asking
		// for a removed hashed file would otherwise get HTML back as its stylesheet or script.
		if strings.HasPrefix(p, "assets/") || path.Ext(p) != "" {
			http.NotFound(w, r)
			return
		}
		// Client-side routes all render the SPA shell.
		index, err := fs.ReadFile(s.cfg.UI, "index.html")
		if err != nil {
			http.Error(w, "dashboard not built: run `make web`", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
}

var installHostRE = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?$`)

//go:embed install.sh
var installScript string

// handleInstallScript serves the agent installer with this server's URL filled in.
func (s *Server) handleInstallScript(w http.ResponseWriter, r *http.Request) {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	// The host lands inside a double-quoted shell string, so anything but a plain host[:port]
	// (a forged Host header, say) is refused instead of being run by whoever pipes this to sh.
	if !installHostRE.MatchString(r.Host) {
		writeError(w, http.StatusBadRequest, "invalid Host header")
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	script := strings.ReplaceAll(installScript, "{{SERVER}}", scheme+"://"+r.Host)
	io.WriteString(w, strings.ReplaceAll(script, "{{SUMS}}", s.agentChecksums()))
}

// agentChecksums lists "sha256  filename" for each agent binary in the downloads directory.
// Hashes are cached until a file's size or modification time changes.
func (s *Server) agentChecksums() string {
	if s.cfg.DownloadsDir == "" {
		return ""
	}
	var out strings.Builder
	for _, arch := range []string{"amd64", "arm64", "armv7", "armv6"} {
		name := "orchestrator-agent-linux-" + arch
		p := filepath.Join(s.cfg.DownloadsDir, name)
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		stamp := fmt.Sprintf("%d-%d", fi.Size(), fi.ModTime().UnixNano())
		if c, ok := s.sums.Load(name); ok && c.([2]string)[0] == stamp {
			fmt.Fprintf(&out, "%s  %s\n", c.([2]string)[1], name)
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			continue
		}
		sum := hex.EncodeToString(h.Sum(nil))
		s.sums.Store(name, [2]string{stamp, sum})
		fmt.Fprintf(&out, "%s  %s\n", sum, name)
	}
	return strings.TrimSuffix(out.String(), "\n")
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	// The server sets no overall read timeout (uploads and streams are long), so a JSON body
	// gets its own: a client that stalls mid-body must not hold the connection open.
	http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Minute))
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) internal(w http.ResponseWriter, err error) {
	s.log.Error("request failed", "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// securityHeaders stops the dashboard being framed (clickjacking) or content-sniffed.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			// Responses carry identities, tokens and device data: never cache them.
			h.Set("Cache-Control", "no-store")
		}
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}
