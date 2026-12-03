import React, { useEffect, useRef, useState } from "react";
import { X } from "lucide-react";
import { ChatApiError, fetchTelemetry } from "../api/client";
import { SessionExpiredError } from "../auth/session";
import { fmt, pt } from "../ui/strings";
import {
  TelemetryDay,
  TelemetryErrorRow,
  TelemetryModelRow,
  TelemetrySummary,
  TelemetryToolRow,
} from "../types";

export interface TelemetryPanelProps {
  open: boolean;
  onClose: () => void;
  onSessionExpired?: () => void;
}

type WindowDays = 1 | 7 | 15;

const WINDOWS: WindowDays[] = [1, 7, 15];

interface PanelFailure {
  code?: string;
  message: string;
}

function formatLatency(p50: number, p95: number): string {
  return `${p50} / ${p95} ms`;
}

/**
 * Locale-independent operator timestamp: "YYYY-MM-DD HH:MM" in local time.
 * Falls back to the raw value when it cannot be parsed.
 */
function formatOperatorTimestamp(value: string): string {
  if (!value) {
    return value;
  }
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) {
    return value;
  }
  const pad = (part: number) => String(part).padStart(2, "0");
  return (
    `${parsed.getFullYear()}-${pad(parsed.getMonth() + 1)}-${pad(parsed.getDate())} ` +
    `${pad(parsed.getHours())}:${pad(parsed.getMinutes())}`
  );
}

function captionClass(): string {
  return "font-mono text-[10px] uppercase tracking-wide text-neutral-500";
}

function HeadCell({
  children,
  align = "left",
}: {
  children: React.ReactNode;
  align?: "left" | "right";
}) {
  return (
    <th
      scope="col"
      className={`py-1 pr-2 font-normal ${align === "right" ? "text-right" : "text-left"}`}
    >
      {children}
    </th>
  );
}

function EmptyRow({ span }: { span: number }) {
  return (
    <tr className="border-b border-black/20">
      <td colSpan={span} className="py-1 pr-2 text-neutral-500">
        {pt.usage.none}
      </td>
    </tr>
  );
}

function DaysTable({ rows }: { rows: TelemetryDay[] }) {
  return (
    <table className="w-full border-collapse font-mono text-[11px] text-neutral-900 tabular-nums">
      <thead>
        <tr className="border-b border-black/20 text-[10px] uppercase tracking-wide text-neutral-500">
          <HeadCell>{pt.usage.headers.day}</HeadCell>
          <HeadCell align="right">{pt.usage.headers.events}</HeadCell>
          <HeadCell align="right">{pt.usage.headers.input}</HeadCell>
          <HeadCell align="right">{pt.usage.headers.output}</HeadCell>
          <HeadCell align="right">{pt.usage.headers.latency}</HeadCell>
        </tr>
      </thead>
      <tbody>
        {rows.length === 0 ? (
          <EmptyRow span={5} />
        ) : (
          rows.map((row) => (
            <tr key={row.day} className="border-b border-black/20">
              <td className="py-1 pr-2 whitespace-nowrap">{row.day}</td>
              <td className="py-1 pr-2 text-right">{row.events}</td>
              <td className="py-1 pr-2 text-right">{row.inputTokens}</td>
              <td className="py-1 pr-2 text-right">{row.outputTokens}</td>
              <td className="py-1 pr-2 text-right whitespace-nowrap">
                {formatLatency(row.latencyP50Ms, row.latencyP95Ms)}
              </td>
            </tr>
          ))
        )}
      </tbody>
    </table>
  );
}

function ModelsTable({ rows }: { rows: TelemetryModelRow[] }) {
  return (
    <table className="w-full border-collapse font-mono text-[11px] text-neutral-900 tabular-nums">
      <thead>
        <tr className="border-b border-black/20 text-[10px] uppercase tracking-wide text-neutral-500">
          <HeadCell>{pt.usage.headers.model}</HeadCell>
          <HeadCell align="right">{pt.usage.headers.events}</HeadCell>
          <HeadCell align="right">{pt.usage.headers.input}</HeadCell>
          <HeadCell align="right">{pt.usage.headers.output}</HeadCell>
          <HeadCell align="right">{pt.usage.headers.latency}</HeadCell>
        </tr>
      </thead>
      <tbody>
        {rows.length === 0 ? (
          <EmptyRow span={5} />
        ) : (
          rows.map((row) => (
            <tr key={row.model} className="border-b border-black/20">
              <td className="py-1 pr-2 break-words">{row.model}</td>
              <td className="py-1 pr-2 text-right">{row.events}</td>
              <td className="py-1 pr-2 text-right">{row.inputTokens}</td>
              <td className="py-1 pr-2 text-right">{row.outputTokens}</td>
              <td className="py-1 pr-2 text-right whitespace-nowrap">
                {formatLatency(row.latencyP50Ms, row.latencyP95Ms)}
              </td>
            </tr>
          ))
        )}
      </tbody>
    </table>
  );
}

function ToolsTable({ rows }: { rows: TelemetryToolRow[] }) {
  return (
    <table className="w-full border-collapse font-mono text-[11px] text-neutral-900 tabular-nums">
      <thead>
        <tr className="border-b border-black/20 text-[10px] uppercase tracking-wide text-neutral-500">
          <HeadCell>{pt.usage.headers.tool}</HeadCell>
          <HeadCell align="right">{pt.usage.headers.events}</HeadCell>
          <HeadCell align="right">{pt.usage.headers.failures}</HeadCell>
          <HeadCell align="right">{pt.usage.headers.latency}</HeadCell>
        </tr>
      </thead>
      <tbody>
        {rows.length === 0 ? (
          <EmptyRow span={4} />
        ) : (
          rows.map((row) => (
            <tr key={row.tool} className="border-b border-black/20">
              <td className="py-1 pr-2 break-words">{row.tool}</td>
              <td className="py-1 pr-2 text-right">{row.events}</td>
              <td className="py-1 pr-2 text-right">{row.failures}</td>
              <td className="py-1 pr-2 text-right whitespace-nowrap">
                {formatLatency(row.latencyP50Ms, row.latencyP95Ms)}
              </td>
            </tr>
          ))
        )}
      </tbody>
    </table>
  );
}

function ErrorsTable({ rows }: { rows: TelemetryErrorRow[] }) {
  return (
    <table className="w-full border-collapse font-mono text-[11px] text-neutral-900 tabular-nums">
      <thead>
        <tr className="border-b border-black/20 text-[10px] uppercase tracking-wide text-neutral-500">
          <HeadCell>{pt.usage.headers.code}</HeadCell>
          <HeadCell align="right">{pt.usage.headers.events}</HeadCell>
        </tr>
      </thead>
      <tbody>
        {rows.length === 0 ? (
          <EmptyRow span={2} />
        ) : (
          rows.map((row) => (
            <tr key={row.code} className="border-b border-black/20">
              <td className="py-1 pr-2 break-words">{row.code}</td>
              <td className="py-1 pr-2 text-right">{row.events}</td>
            </tr>
          ))
        )}
      </tbody>
    </table>
  );
}

/**
 * Household usage drawer in the same monochrome slot as the chat drawer. The
 * first open fetches lazily; each window is cached so switching back is quiet.
 */
export function TelemetryPanel({
  open,
  onClose,
  onSessionExpired,
}: TelemetryPanelProps) {
  const [days, setDays] = useState<WindowDays>(7);
  const [summary, setSummary] = useState<TelemetrySummary | null>(null);
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<PanelFailure | null>(null);
  const cacheRef = useRef<Map<WindowDays, TelemetrySummary>>(new Map());
  const onSessionExpiredRef = useRef(onSessionExpired);

  useEffect(() => {
    onSessionExpiredRef.current = onSessionExpired;
  }, [onSessionExpired]);

  useEffect(() => {
    if (!open) {
      return;
    }

    const cached = cacheRef.current.get(days);
    if (cached) {
      setSummary(cached);
      setFailure(null);
      setLoading(false);
      return;
    }

    let cancelled = false;
    setLoading(true);
    setFailure(null);

    void (async () => {
      try {
        const data = await fetchTelemetry(days);
        if (cancelled) {
          return;
        }
        cacheRef.current.set(days, data);
        setSummary(data);
      } catch (err: unknown) {
        if (cancelled) {
          return;
        }
        if (err instanceof ChatApiError) {
          setFailure({ code: err.code, message: err.message });
        } else if (err instanceof SessionExpiredError) {
          setFailure({ code: err.code, message: err.message });
          // Ask the app to re-check the cookie session instead of stranding
          // the operator on a stale usage screen.
          onSessionExpiredRef.current?.();
        } else {
          setFailure({
            message: err instanceof Error ? err.message : pt.usage.fallbackError,
          });
        }
      } finally {
        if (!cancelled) {
          setLoading(false);
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [days, open]);

  if (!open) {
    return null;
  }

  const guestForbidden = failure?.code === "guest_forbidden";

  return (
    <aside
      className="fixed inset-y-0 right-0 z-30 w-full sm:w-96 bg-white border-l-2 border-neutral-950 flex flex-col"
      aria-label={pt.usage.aria}
    >
      <div className="px-5 py-4 border-b border-neutral-200 flex items-center justify-between">
        <span className="font-sans text-sm font-semibold text-neutral-950">
          {pt.usage.title}
        </span>
        <button
          onClick={onClose}
          className="min-h-[40px] min-w-[40px] flex items-center justify-center rounded-full hover:bg-neutral-100 text-neutral-700 cursor-pointer"
          aria-label={pt.usage.closeAria}
        >
          <X className="w-4 h-4" />
        </button>
      </div>

      <div className="px-5 py-3 border-b border-neutral-200 flex items-center gap-2">
        {WINDOWS.map((value) => {
          const selected = value === days;
          return (
            <button
              key={value}
              type="button"
              onClick={() => setDays(value)}
              aria-pressed={selected}
              className={`font-mono text-[11px] px-2 py-1 border cursor-pointer ${
                selected
                  ? "border-neutral-950 bg-neutral-950 text-white"
                  : "border-black/20 bg-white text-neutral-900 hover:bg-neutral-50"
              }`}
            >
              {fmt(pt.usage.window, { days: value })}
            </button>
          );
        })}
      </div>

      <div className="flex-1 overflow-y-auto p-5 space-y-5 select-text">
        {loading && (
          <p className="font-mono text-xs text-neutral-500">
            {pt.usage.loading}
          </p>
        )}

        {!loading && guestForbidden && (
          <p className="font-mono text-xs text-neutral-600 leading-relaxed">
            {pt.usage.guestForbidden}
          </p>
        )}

        {!loading && !guestForbidden && failure && (
          <div className="space-y-1">
            <p className="font-mono text-xs text-neutral-900">
              {pt.usage.unavailable}
            </p>
            <p className="font-mono text-[10px] text-neutral-500 break-words">
              {[failure.code, failure.message].filter(Boolean).join(" · ")}
            </p>
          </div>
        )}

        {!loading && !failure && summary && (
          <>
            <section aria-label={pt.usage.totalsAria} className="space-y-1">
              <p className="font-mono text-[11px] text-neutral-900">
                {fmt(pt.usage.totals, {
                  total: summary.totalEvents,
                  household: summary.householdEvents,
                  guests: summary.guestEvents,
                })}
              </p>
              <p className="font-mono text-[10px] text-neutral-500 break-words">
                {fmt(pt.usage.windowLine, {
                  days: summary.windowDays,
                  start: formatOperatorTimestamp(summary.windowStart),
                })}
              </p>
            </section>

            <section aria-label={pt.usage.perDayAria}>
              <h2 className={captionClass()}>{pt.usage.headers.day}</h2>
              <DaysTable rows={summary.days} />
            </section>

            <section aria-label={pt.usage.perModelAria}>
              <h2 className={captionClass()}>{pt.usage.headers.model}</h2>
              <ModelsTable rows={summary.models} />
            </section>

            <section aria-label={pt.usage.perToolAria}>
              <h2 className={captionClass()}>{pt.usage.headers.tool}</h2>
              <ToolsTable rows={summary.tools} />
            </section>

            <section aria-label={pt.usage.errorsAria}>
              <h2 className={captionClass()}>{pt.usage.errorsHeading}</h2>
              <ErrorsTable rows={summary.errors} />
            </section>

            <p className="font-mono text-[10px] text-neutral-500 break-words">
              {fmt(pt.usage.generated, {
                timestamp: formatOperatorTimestamp(summary.generatedAt),
              })}
            </p>
          </>
        )}
      </div>
    </aside>
  );
}
