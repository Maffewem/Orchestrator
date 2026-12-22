// Well-known apps: what the guided project form fills in for each, and what stops working when
// one is stopped. Every value stays editable, so an entry only has to be a good starting point.
// Sources are each app's own container documentation.

export type AppSetting = { key: string; value?: string; hint: string; secret?: boolean; /** The app stops without it. */ required?: boolean };

export type KnownApp = {
  id: string;
  name: string;
  about: string;
  /** Who publishes the image. */
  by: string;
  image: string;
  words: string;
  ports: { name: string; host: number; container: number; proto?: "udp" | "both" }[];
  /** Folders to keep, as [volume suffix, path in the container]. */
  data: [string, string][];
  env?: AppSetting[];
  /** Said before creating it, when the defaults aren't the whole story. */
  note?: string;
};

const TZ: AppSetting = { key: "TZ", hint: "Your time zone, such as Europe/London" };

export const APPS: KnownApp[] = [
  { id: "pihole", name: "Pi-hole", about: "Blocks ads for your whole network", by: "Pi-hole", image: "pihole/pihole:latest", words: "dns adblock ads",
    ports: [{ name: "Web page", host: 8081, container: 80 }, { name: "DNS", host: 53, container: 53, proto: "both" }], data: [["config", "/etc/pihole"]],
    env: [{ key: "FTLCONF_webserver_api_password", hint: "Password for its web page", secret: true }, { key: "FTLCONF_dns_listeningMode", value: "all", hint: "Lets it answer other devices from inside a container" }, TZ] },
  { id: "adguard", name: "AdGuard Home", about: "Blocks ads and trackers for your network", by: "AdGuard", image: "adguard/adguardhome:latest", words: "dns adblock ads",
    ports: [{ name: "First-time setup", host: 3000, container: 3000 }, { name: "Web page", host: 8081, container: 80 }, { name: "DNS", host: 53, container: 53, proto: "both" }], data: [["work", "/opt/adguardhome/work"], ["conf", "/opt/adguardhome/conf"]],
    note: "Open the first-time setup page once. The web page answers after that." },
  { id: "homeassistant", name: "Home Assistant", about: "Controls smart home devices", by: "Home Assistant", image: "ghcr.io/home-assistant/home-assistant:stable", words: "smart home automation",
    ports: [{ name: "Web page", host: 8123, container: 8123 }], data: [["config", "/config"]], env: [TZ],
    note: "Finding devices by itself needs host networking, which isn't set here. Devices you add by address work." },
  { id: "uptimekuma", name: "Uptime Kuma", about: "Tells you when a site or service goes down", by: "Uptime Kuma", image: "louislam/uptime-kuma:2", words: "monitor status alerts",
    ports: [{ name: "Web page", host: 3001, container: 3001 }], data: [["data", "/app/data"]] },
  { id: "jellyfin", name: "Jellyfin", about: "Streams your films, shows and music", by: "Jellyfin", image: "jellyfin/jellyfin:latest", words: "media video tv music plex",
    ports: [{ name: "Web page", host: 8096, container: 8096 }], data: [["config", "/config"], ["cache", "/cache"]],
    note: "Add the folder that holds your films or music under Data." },
  { id: "nextcloud", name: "Nextcloud", about: "Files, photos and calendars on your own server", by: "Docker official image", image: "nextcloud:latest", words: "files photos calendar cloud drive",
    ports: [{ name: "Web page", host: 8080, container: 80 }], data: [["html", "/var/www/html"]] },
  { id: "vaultwarden", name: "Vaultwarden", about: "Password manager that works with Bitwarden apps", by: "Vaultwarden", image: "vaultwarden/server:latest", words: "password bitwarden",
    ports: [{ name: "Web page", host: 8080, container: 80 }], data: [["data", "/data"]],
    note: "It only works fully over HTTPS, so give it a web address after creating it." },
  { id: "nodered", name: "Node-RED", about: "Connects devices and services with visual flows", by: "Node-RED", image: "nodered/node-red:latest", words: "automation iot",
    ports: [{ name: "Web page", host: 1880, container: 1880 }], data: [["data", "/data"]], env: [TZ] },
  { id: "n8n", name: "n8n", about: "Automates work between apps", by: "n8n", image: "n8nio/n8n:latest", words: "automation workflow zapier",
    ports: [{ name: "Web page", host: 5678, container: 5678 }], data: [["data", "/home/node/.n8n"]], env: [TZ] },
  { id: "grafana", name: "Grafana", about: "Dashboards and graphs", by: "Grafana Labs", image: "grafana/grafana:latest", words: "dashboard graphs metrics",
    ports: [{ name: "Web page", host: 3000, container: 3000 }], data: [["data", "/var/lib/grafana"]], env: [{ key: "GF_SECURITY_ADMIN_PASSWORD", hint: "Password for the admin user", secret: true }] },
  { id: "gitea", name: "Gitea", about: "Host your own Git repositories", by: "Gitea", image: "gitea/gitea:latest", words: "git code github",
    ports: [{ name: "Web page", host: 3000, container: 3000 }, { name: "Git over SSH", host: 2222, container: 22 }], data: [["data", "/data"]] },
  { id: "actual", name: "Actual Budget", about: "Plan and track your spending", by: "Actual Budget", image: "actualbudget/actual-server:latest", words: "money finance budget",
    ports: [{ name: "Web page", host: 5006, container: 5006 }], data: [["data", "/data"]] },
  { id: "postgres", name: "PostgreSQL", about: "Database for other apps", by: "Docker official image", image: "postgres:17", words: "database sql postgres",
    ports: [{ name: "Database", host: 5432, container: 5432 }], data: [["data", "/var/lib/postgresql/data"]], env: [{ key: "POSTGRES_PASSWORD", hint: "Password for the postgres user", secret: true, required: true }] },
  { id: "mariadb", name: "MariaDB", about: "Database for other apps", by: "Docker official image", image: "mariadb:11", words: "database sql mysql",
    ports: [{ name: "Database", host: 3306, container: 3306 }], data: [["data", "/var/lib/mysql"]], env: [{ key: "MARIADB_ROOT_PASSWORD", hint: "Password for the root user", secret: true, required: true }] },
  { id: "redis", name: "Redis", about: "Fast store that other apps use for caching", by: "Docker official image", image: "redis:7", words: "cache database",
    ports: [{ name: "Database", host: 6379, container: 6379 }], data: [["data", "/data"]],
    note: "It has no password by default, so anything on your network can use it." },
  { id: "nginx", name: "nginx", about: "Web server", by: "Docker official image", image: "nginx:stable", words: "web server",
    ports: [{ name: "Web page", host: 8080, container: 80 }], data: [] },
];

export function searchApps(q: string): KnownApp[] {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  return APPS.filter((a) => words.every((w) => `${a.name} ${a.about} ${a.image} ${a.words}`.toLowerCase().includes(w)));
}

/** Registry, tag and digest removed, so "docker.io/pihole/pihole:2025" and "pihole/pihole" match. */
export const imageName = (image: string) =>
  image
    .toLowerCase()
    .replace(/@.*$/, "")
    .replace(/:[^/:]*$/, "")
    .replace(/^(?:index\.)?docker\.io\//, "")
    .replace(/^library\//, "");

/** What else stops working when a well-known app is stopped; null for everything else. */
export function stopWarning(image: string): string | null {
  const n = imageName(image);
  const base = n.split("/").pop() ?? "";
  if (/^(pihole|pi-hole|adguardhome|unbound|technitium|dns-server|bind9|coredns|blocky|dnsmasq)$/.test(base)) return "Devices that use it for DNS may lose internet access until it is running again.";
  if (/^(cloudflared|tailscale|wireguard|wg-easy|openvpn|headscale)$/.test(base)) return "Anything reached through its tunnel or VPN goes offline. If you are connected through it now, you may lose this dashboard too.";
  if (/^(traefik|caddy|nginx-proxy-manager|haproxy|swag)$/.test(base)) return "Every site it passes traffic to goes offline as well.";
  if (/^(postgres|postgresql|mysql|mariadb|mongo|mongodb|redis|valkey|influxdb|timescaledb|pgvector)$/.test(base)) return "Apps that keep their data in it stop working until it is running again.";
  if (/^(home-assistant|homeassistant)$/.test(base)) return "Automations and remote controls that go through it stop working.";
  if (/^(eclipse-mosquitto|mosquitto|emqx|zigbee2mqtt|zwave-js-ui)$/.test(base)) return "Smart home devices that report through it lose their connection.";
  if (/^(vaultwarden|server)$/.test(base) && n.includes("vaultwarden")) return "Password apps can't sync until it is running again.";
  return null;
}
