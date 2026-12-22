// Where each settings section lives and the words that find it. Section ids are used in links
// (/settings#domains), so they must not change.

export type SettingsId =
  | "appearance" | "temperature" | "security" | "https" | "sso" | "aiworkspace" | "github" | "cloudflare" | "cfdeploy"
  | "ssl" | "domains" | "agents" | "backups" | "images" | "graphs" | "serverbackup" | "mainserver" | "join";

export type SettingsGroup = { id: string; name: string; about: string; sections: SettingsId[] };

export const settingsGroups: SettingsGroup[] = [
  { id: "signing-in", name: "Signing in", about: "Who can get in, and how", sections: ["security", "https", "sso"] },
  { id: "connections", name: "Connections", about: "GitHub and Cloudflare", sections: ["github", "cloudflare", "cfdeploy"] },
  { id: "addresses", name: "Web addresses", about: "Your domain and certificates", sections: ["domains", "ssl"] },
  { id: "backup", name: "Backups", about: "Protect this server and your data", sections: ["serverbackup", "backups"] },
  { id: "devices", name: "Devices", about: "Adding, connecting and temperature", sections: ["join", "agents", "temperature"] },
  { id: "storage", name: "Storage and history", about: "How long images and graphs are kept", sections: ["images", "graphs"] },
  { id: "look", name: "Appearance", about: "Light or dark, and technical details", sections: ["appearance"] },
  { id: "advanced", name: "Advanced", about: "Move the server, AI workspaces", sections: ["mainserver", "aiworkspace"] },
];

/**
 * Search words for each section: its own terms plus what someone would type who doesn't know them.
 * Typed by section so a new one without words fails the build.
 */
export const settingsWords: Record<SettingsId, string> = {
  appearance: "appearance theme dark light night colour color look technical details advanced logs expert developer all options",
  temperature: "temperature heat hot warm cool overheating fan thermal warning critical alert degrees celsius",
  security: "security session lifetime password length https redirect sign in login log out signed logout stay",
  https: "https tls certificate lets encrypt dashboard hsts secure padlock not secure warning browser",
  sso: "sso single sign-on oidc cloudflare access google github login sign in accounts",
  aiworkspace: "ai workspaces workspace claude assistant beta code terminal",
  github: "github token key webhook repositories repository code push private connect deploy automatically",
  cloudflare: "cloudflare dns token zone records address domain connect",
  cfdeploy: "cloudflare pages workers deploy account id wrangler website hosting",
  ssl: "ssl https certificates certificate caddy secure padlock challenge ports",
  domains: "domains base domain wildcard address url website name link",
  agents: "server address agents ip url discovery offline recover network moved router connection",
  backups: "backup password encrypt lock protect private key",
  images: "image retention docker prune build cache keep versions disk space full storage clean clear free old",
  graphs: "graph history retention metrics cpu memory temperature sd card storage downsample days charts statistics space",
  serverbackup: "server backup restore database schedule download save copy lost recover cloud drive s3",
  mainserver: "main server move migrate promote device new server hand over standby replace upgrade",
  join: "join token tokens temporary enrolment enrol devices register card disk add new pi raspberry code",
};

const names: Record<SettingsId, string> = {
  appearance: "Appearance", temperature: "Device temperature", security: "Sign-in security", https: "Dashboard HTTPS", sso: "Single sign-on", aiworkspace: "AI workspaces",
  github: "GitHub", cloudflare: "Cloudflare", cfdeploy: "Cloudflare Pages and Workers", ssl: "SSL", domains: "Domains", agents: "Server connectivity", backups: "Backup password",
  images: "Image retention", graphs: "Graph history", serverbackup: "Server backup", mainserver: "Server migration", join: "Join tokens",
};

/** Words that carry no meaning in "how do I change my password". */
const FILLER = new Set(["a", "an", "the", "my", "your", "i", "to", "do", "how", "is", "it", "in", "on", "of", "for", "and", "or", "change", "set", "setting", "settings", "too", "with", "where", "can"]);

/** Every meaningful word typed must begin a word of the section, so "hot" finds temperature and not "photo". */
export function matchesSetting(id: SettingsId, query: string): boolean {
  const typed = query.toLowerCase().split(/[^a-z0-9]+/).filter(Boolean);
  const words = typed.filter((w) => !FILLER.has(w));
  const have = `${names[id]} ${settingsWords[id]}`.toLowerCase().split(/[^a-z0-9]+/);
  const stem = (w: string) => (w.length > 4 ? w.replace(/(ing|ed|es|s)$/, "") : w);
  return (words.length ? words : typed).every((w) => have.some((h) => h.startsWith(w) || h.startsWith(stem(w))));
}

/** The group a link's hash belongs to: either a section id or group-<id>. */
export function groupFor(hash: string): SettingsGroup | undefined {
  const id = hash.replace(/^#/, "");
  return settingsGroups.find((g) => `group-${g.id}` === id || (g.sections as string[]).includes(id));
}

export const groupLink = (g: SettingsGroup) => `/settings#${g.sections.length === 1 ? g.sections[0] : `group-${g.id}`}`;
