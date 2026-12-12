import React, { useEffect, useMemo, useRef, useState } from "react";
import { X } from "lucide-react";
import {
  checkHubHealth,
  fetchHubServices,
  refreshHubServices,
} from "../api/client";
import { healthMark, type HubHealth } from "../hub/health";
import {
  HUB_SERVICES,
  filterServices,
  mergeServices,
  serviceHref,
} from "../hub/services";
import { fmt, pt } from "../ui/strings";

export interface HubPanelProps {
  open: boolean;
  onClose: () => void;
}

/**
 * The house's services in the shared drawer slot: one text row per site, the
 * real name first, the hostname small on the right, the caption underneath.
 * Every row is a plain anchor with `target="_blank"`, so the browser (or an
 * installed PWA handing the URL to the system browser) opens a new tab.
 */
export function HubPanel({ open, onClose }: HubPanelProps) {
  const [query, setQuery] = useState("");
  const [discovered, setDiscovered] = useState<string[]>([]);
  const [discoveryOn, setDiscoveryOn] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [refreshError, setRefreshError] = useState(false);
  const [health, setHealth] = useState<HubHealth>({});
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLUListElement>(null);

  // Caddy knows which hosts exist; this file knows what they are called. The
  // fetch is best-effort and runs when the drawer opens, so a first paint never
  // waits on the other LXC.
  useEffect(() => {
    if (!open) {
      return;
    }
    let cancelled = false;
    void (async () => {
      const services = await fetchHubServices();
      if (!cancelled) {
        setDiscovered(services.hosts);
        setDiscoveryOn(services.enabled);
        setRefreshError(services.error !== null);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [open]);

  const services = useMemo(
    () => mergeServices(HUB_SERVICES, discovered),
    [discovered]
  );
  const visible = useMemo(
    () => filterServices(services, query),
    [services, query]
  );

  // Liveness runs after the list is on screen, never before: a dead site costs
  // a probe timeout, and no row should wait for it. Every host is checked once
  // per open (and once per refresh), not per keystroke — the filter only hides
  // rows, it does not change what exists.
  useEffect(() => {
    if (!open || services.length === 0) {
      return;
    }
    let cancelled = false;
    void (async () => {
      const result = await checkHubHealth(services.map((service) => service.host));
      if (!cancelled) {
        setHealth(result);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [open, services]);

  if (!open) {
    return null;
  }

  const handleKeyDown = (event: React.KeyboardEvent<HTMLElement>) => {
    if (event.key === "Escape") {
      event.stopPropagation();
      onClose();
      return;
    }
    // "/" is the filter key any list on a keyboard has taught the household to
    // expect: it focuses the box instead of typing a slash.
    if (event.key === "/" && event.target !== inputRef.current) {
      event.preventDefault();
      inputRef.current?.focus();
      return;
    }
    // Enter opens the first match; a programmatic click on an anchor from a
    // keydown is still a user gesture, so no popup blocker is involved.
    if (event.key === "Enter" && event.target === inputRef.current) {
      const first = listRef.current?.querySelector<HTMLAnchorElement>("a[href]");
      first?.click();
    }
  };

  // The 6-hour background tick is for a site added yesterday; this is for the
  // one just added. The button only exists when discovery is configured, so a
  // box with no exporter never shows a control that cannot do anything.
  const handleRefresh = () => {
    if (refreshing) {
      return;
    }
    setRefreshing(true);
    void (async () => {
      const services = await refreshHubServices();
      setRefreshing(false);
      setDiscovered(services.hosts);
      setRefreshError(services.error !== null);
    })();
  };

  const countLabel =
    visible.length === 1
      ? pt.hub.oneService
      : fmt(pt.hub.manyServices, { count: visible.length });

  return (
    <aside
      className="fixed inset-y-0 right-0 z-30 w-full sm:w-96 bg-white border-l-2 border-neutral-950 flex flex-col"
      aria-label={pt.hub.aria}
      onKeyDown={handleKeyDown}
    >
      <div className="px-5 py-4 border-b border-neutral-200 flex items-center justify-between">
        <span className="font-sans text-sm font-semibold text-neutral-950">
          {pt.hub.title}
        </span>
        <button
          onClick={onClose}
          className="min-h-[40px] min-w-[40px] flex items-center justify-center rounded-full hover:bg-neutral-100 text-neutral-700 cursor-pointer"
          aria-label={pt.hub.closeAria}
        >
          <X className="w-4 h-4" />
        </button>
      </div>

      <div className="px-5 py-3 border-b border-neutral-200">
        <div className="flex items-center gap-2">
          <input
            ref={inputRef}
            autoFocus
            type="text"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            aria-label={pt.hub.filterAria}
            placeholder={pt.hub.filter}
            className="w-full min-w-0 px-2 py-1 border border-black/20 bg-white font-mono text-[11px] text-neutral-900 placeholder:text-neutral-400 focus:outline-none focus:border-neutral-950"
          />
          {discoveryOn && (
            <button
              onClick={handleRefresh}
              disabled={refreshing}
              aria-label={pt.hub.refreshAria}
              className="shrink-0 px-2 py-1 border border-black/20 font-mono text-[10px] text-neutral-700 hover:bg-neutral-100 disabled:opacity-40 cursor-pointer"
            >
              {refreshing ? pt.hub.refreshing : `[ ${pt.hub.refresh} ]`}
            </button>
          )}
        </div>
        {refreshError && (
          <p className="mt-1 font-mono text-[10px] text-neutral-500">
            {pt.hub.refreshFailed}
          </p>
        )}
      </div>

      <ul ref={listRef} className="flex-1 overflow-y-auto">
        {visible.map((service) => {
          const mark = healthMark(health, service.host);
          return (
            <li key={service.host} className="border-b border-black/20">
              <a
                href={serviceHref(service)}
                target="_blank"
                rel="noopener noreferrer"
                className="block px-5 py-3 hover:bg-neutral-100 focus:outline-none focus-visible:bg-neutral-100"
              >
                <span className="flex items-baseline justify-between gap-3">
                  <span className="font-sans text-[13px] font-semibold text-neutral-950">
                    {service.name}
                  </span>
                  <span className="font-mono text-[10px] text-neutral-500 whitespace-nowrap">
                    {mark && (
                      <span
                        role="img"
                        aria-label={mark.label}
                        title={mark.label}
                        className="mr-1"
                      >
                        {mark.glyph}
                      </span>
                    )}
                    {service.host}
                  </span>
                </span>
                <span className="mt-0.5 block font-mono text-[10px] text-neutral-600">
                  {service.caption}
                </span>
              </a>
            </li>
          );
        })}
        {visible.length === 0 && (
          <li className="px-5 py-3 font-mono text-[10px] text-neutral-500">
            {HUB_SERVICES.length === 0 ? pt.hub.none : pt.hub.empty}
          </li>
        )}
      </ul>

      <div className="px-5 py-3 border-t border-neutral-200 font-mono text-[10px] text-neutral-500">
        {countLabel} · {pt.hub.hint}
      </div>
    </aside>
  );
}
