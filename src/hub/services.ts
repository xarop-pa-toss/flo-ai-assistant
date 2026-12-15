/**
 * The house's services.
 *
 * This file *is* the hub: a hand-written list, one row per `*.home` site
 * behind the existing Caddy on the other LXC. It is a file on purpose — adding
 * a service already means editing the Caddyfile, and the caption ("films and
 * shows") cannot be guessed from a hostname, so there is no import to keep in
 * sync and nothing to break when Caddy restarts.
 *
 * Bootstrap the hosts once, on the Caddy LXC (Caddy runs in a container):
 *   docker exec caddy grep -oE '[a-z0-9-]+\.home' /etc/caddy/Caddyfile | sort -u
 * then write one caption per row here.
 *
 * Keeping up with that file by hand is optional: when FLO_HUB_SERVICES_URL
 * points at the hostname list cron publishes on the Caddy box, the drawer
 * appends whatever it does not recognise (see mergeServices). Captions still
 * only come from here.
 */
export interface HubService {
  /** Hostname behind Caddy; the link defaults to https://<host>. */
  host: string;
  /** What the household calls it, shown first. */
  name: string;
  /** One short caption, lowercase, no full stop. */
  caption: string;
  /** Optional full URL when the link is not the site root, or not https. */
  href?: string;
  /** Optional grouping word; searched, but not displayed on its own. */
  tag?: string;
}

export const HUB_SERVICES: readonly HubService[] = [
  { host: "flo.home", name: "Flo", caption: "o assistente da casa", tag: "assistente voz chat" },
  {
    host: "music.home",
    name: "Música",
    caption: "biblioteca e playlists",
    tag: "soulbeet navidrome",
  },
  { host: "fotos.home", name: "Fotos", caption: "fotos e vídeos", tag: "immich photos" },
  { host: "ha.home", name: "Home Assistant", caption: "automação da casa", tag: "homeassistant ha" },
  { host: "navidrome.home", name: "Navidrome", caption: "biblioteca de música", tag: "música subsonic" },
  { host: "soulseek.home", name: "Soulseek", caption: "partilha de música", tag: "slskd soulseek" },
  { host: "gitea.home", name: "Gitea", caption: "repositórios git", tag: "git code" },
  { host: "proxmox.home", name: "Proxmox", caption: "servidor e máquinas virtuais", tag: "apollo lxc" },
  { host: "portainer.home", name: "Portainer", caption: "gestão de containers", tag: "docker" },
  { host: "dockge.home", name: "Dockge", caption: "stacks de containers", tag: "docker compose" },
  { host: "adguard.home", name: "AdGuard Home", caption: "DNS e filtragem de anúncios", tag: "adguard dns" },
  { host: "kuma.home", name: "Uptime Kuma", caption: "monitorização dos serviços", tag: "uptime kuma" },
  { host: "homelable.home", name: "Homelab", caption: "gestão da homelab", tag: "homelab mcp" },
];

/** The URL an entry opens. Every link is absolute and opens in a new tab. */
export function serviceHref(service: HubService): string {
  return service.href ?? `https://${service.host}`;
}

/** "photos.home" -> "Photos": the best a hostname alone can give a row. */
function hostName(host: string): string {
  const label = host.split(".")[0] ?? host;
  return label.charAt(0).toUpperCase() + label.slice(1);
}

/**
 * Fold the published hostnames into the hand-written list.
 *
 * Caddy is the authority on what exists; this file is the authority on what it
 * is called. A host that is already listed keeps its caption and position. A
 * host Caddy publishes but nobody described yet is appended alphabetically, so
 * it is reachable immediately and obviously in need of a caption.
 */
export function mergeServices(
  services: readonly HubService[],
  hosts: readonly string[]
): HubService[] {
  const merged = [...services];
  const known = new Set(services.map((service) => service.host.toLowerCase()));
  const discovered: HubService[] = [];
  for (const raw of hosts) {
    const host = raw.trim().toLowerCase();
    if (!host || known.has(host)) {
      continue;
    }
    known.add(host);
    discovered.push({
      host,
      name: hostName(host),
      caption: "descoberto no caddy",
      tag: "caddy",
    });
  }
  discovered.sort((a, b) => a.host.localeCompare(b.host));
  return [...merged, ...discovered];
}

/** Strip accents so "musica" finds "Música" on a phone keyboard. */
function fold(value: string): string {
  return value
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase();
}

/**
 * Every whitespace-separated token must match the name, host, caption, tag or
 * URL, in any order. An empty query keeps the list's own order, which is the
 * operator's ordering.
 */
export function filterServices(
  services: readonly HubService[],
  query: string
): HubService[] {
  const tokens = fold(query).split(/\s+/).filter(Boolean);
  if (tokens.length === 0) {
    return [...services];
  }
  return services.filter((service) => {
    const haystack = fold(
      [
        service.name,
        service.host,
        service.caption,
        service.tag ?? "",
        serviceHref(service),
      ].join(" ")
    );
    return tokens.every((token) => haystack.includes(token));
  });
}
