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
  { host: "flo.home", name: "Flo", caption: "esta casa", tag: "assistente" },
  {
    host: "music.home",
    name: "Música",
    caption: "biblioteca e playlists",
    tag: "soulbeet navidrome",
  },
  // { host: "docs.home", name: "Documentação", caption: "notas da casa", tag: "homelab" },
];

/** The URL an entry opens. Every link is absolute and opens in a new tab. */
export function serviceHref(service: HubService): string {
  return service.href ?? `https://${service.host}`;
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
