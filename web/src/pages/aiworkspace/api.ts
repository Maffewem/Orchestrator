// AI workspace client. Self-contained so the feature can be removed by deleting this folder (see docs/AI_WORKSPACE.md).
import { request, type Device, type Project } from "../../api";

export type WSMode = "api" | "proxy" | "dind" | "sock";

export interface WSConfig {
  mode: WSMode;
  proxy_writes?: boolean;
  read_all?: boolean;
  cpus?: number;
  memory_mb?: number;
  sidecar_id?: string;
  network?: string;
  image: string;
  credential: string;
  no_claude_update?: boolean;
  auto_relaunch?: boolean;
  claude_request?: string;
  claude?: { version: string; running?: string; latest?: string; state: string; note?: string; reported_at: number; updated_at?: number };
  cluster?: WSCluster;
  ssh?: WSSSH;
}

/** Optional key-only SSH into the workspace's tmux session. */
export interface WSSSH {
  enabled: boolean;
  port: number;
  lan?: boolean;
  keys?: string[];
}

/** How a workspace takes part in clustering; see docs/AI_WORKSPACE.md. */
export interface WSCluster {
  failover?: boolean;
  allowed_devices?: string[];
  start_empty?: boolean;
  replicate?: boolean;
}

/** One workspace as the Cluster page lists it. */
export interface ClusterWorkspace {
  id: string;
  name: string;
  project_id: string;
  device_id: string;
  device: string;
  state: string;
  mode: WSMode;
  cpus: number;
  memory_mb: number;
  projects: number;
  cluster: WSCluster;
  last_failover?: { from_name: string; to_name: string; at: string; with_data: boolean };
  targets?: { device_id: string; device: string; fits: boolean; problems?: string[] }[];
  notes?: string[];
}

export interface ClusterWorkspaces {
  items: ClusterWorkspace[];
  devices: { device_id: string; device: string; workspaces: number; cpus: number; memory_mb: number; unlimited: number }[];
}

export interface Workspace {
  id: string;
  name: string;
  device_id: string;
  device_name?: string;
  project_id: string;
  config: WSConfig;
  created_by: string;
  created_at: string;
  state: string;
  projects: number;
  pending_approvals: number;
  container?: string;
  container_id?: string;
}

export interface WSStatus {
  enabled: boolean;
  locked_by_env: boolean;
  image: string;
  workspaces: number;
}

export interface WSApproval {
  id: string;
  kind: string;
  summary: string;
  status: "pending" | "approved" | "denied" | "failed";
  result?: string;
  decided_by?: string;
  created_at: string;
  decided_at?: string;
}

export interface WSAudit {
  id: number;
  actor: string;
  action: string;
  detail: string;
  created_at: string;
}

export interface WSCreate {
  name: string;
  device_id: string;
  credential_kind: "api_key" | "oauth_token";
  credential: string;
  mode: WSMode;
  proxy_writes?: boolean;
  read_all?: boolean;
  confirm_root?: boolean;
  cpus?: number;
  memory_mb?: number;
}

export const aiApi = {
  status: () => request<WSStatus>("GET", "/api/ai-workspace"),
  setEnabled: (enabled: boolean) => request<{ enabled: boolean }>("PUT", "/api/settings/ai-workspace", { enabled }),
  list: () => request<Workspace[]>("GET", "/api/ai-workspaces"),
  get: (id: string) => request<{ workspace: Workspace; created: Project[] }>("GET", `/api/ai-workspaces/${id}`),
  create: (b: WSCreate) => request<Workspace>("POST", "/api/ai-workspaces", b),
  update: (id: string, b: Partial<WSCreate>) => request<Workspace>("PATCH", `/api/ai-workspaces/${id}`, b),
  setCluster: (id: string, b: WSCluster) => request<Workspace>("PUT", `/api/ai-workspaces/${id}/cluster`, b),
  setSSH: (id: string, b: { enabled: boolean; port: number; lan: boolean; keys: string[]; confirm_lan?: boolean }) => request<Workspace>("PUT", `/api/ai-workspaces/${id}/ssh`, b),
  getEnv: (id: string) => request<{ env: string[] }>("GET", `/api/ai-workspaces/${id}/env`),
  setEnv: (id: string, env: string[]) => request<{ env: string[] }>("PUT", `/api/ai-workspaces/${id}/env`, { env }),
  remove: (id: string) => request<void>("DELETE", `/api/ai-workspaces/${id}`),
  terminal: (id: string) => request<{ device_id: string; container: string }>("POST", `/api/ai-workspaces/${id}/terminal`),
  claude: (id: string, b: { action?: "check" | "update" | "restart"; keep_updated?: boolean; auto_relaunch?: boolean }) => request<Workspace>("POST", `/api/ai-workspaces/${id}/claude`, b),
  audit: (id: string) => request<WSAudit[]>("GET", `/api/ai-workspaces/${id}/audit`),
  approvals: (id: string) => request<WSApproval[]>("GET", `/api/ai-workspaces/${id}/approvals`),
  decide: (id: string, aid: string, decision: "approve" | "deny") => request<WSApproval>("POST", `/api/ai-workspaces/${id}/approvals/${aid}`, { decision }),
};

/** Whether the device's agent supports what workspaces need (CPU limits, private networks). */
export const deviceSupportsWorkspaces = (d: Device) => !!d.host.capabilities?.includes("workspace");
