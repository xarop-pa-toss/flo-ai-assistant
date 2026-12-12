import React, { useEffect, useRef, useState } from "react";
import { X } from "lucide-react";
import {
  ChatApiError,
  connectMCP,
  disconnectMCP,
  elevateSettings,
  fetchAdminState,
  fetchMCPStatus,
  fetchProviderSettings,
  fetchProviderUsage,
  saveProviderKey,
  updateProviderSettings,
} from "../api/client";
import { SessionExpiredError } from "../auth/session";
import { fmt, pt } from "../ui/strings";
import {
  MCPSettings,
  ProviderId,
  ProviderModel,
  ProviderPlan,
  ProviderSettings,
  ProviderSettingsPatch,
  ProviderUsage,
} from "../types";
import { PinPad } from "./PinPad";

export interface SettingsPanelProps {
  open: boolean;
  onClose: () => void;
  onSessionExpired?: () => void;
}

type Section = "model" | "music";

/** Failure scopes are finer than tabs: the spend table sits inside models. */
type FailureScope = Section | "usage";

interface PanelFailure {
  code?: string;
  message: string;
  scope: FailureScope;
}

const PROVIDERS: ProviderId[] = ["opencode", "gemini"];

function captionClass(): string {
  return "font-mono text-[10px] uppercase tracking-wide text-neutral-500";
}

function selectClass(): string {
  return (
    "w-full min-h-[36px] px-2 py-1 border border-black/20 bg-white font-mono " +
    "text-[11px] text-neutral-900 cursor-pointer focus:outline-none " +
    "focus:border-neutral-950"
  );
}

function miniButtonClass(): string {
  return (
    "font-mono text-[11px] px-2 py-1 border border-black/20 bg-white " +
    "text-neutral-900 hover:bg-neutral-50 cursor-pointer"
  );
}

function formatUsd(value: number): string {
  return `$${value.toFixed(2)}`;
}

function formatThousands(value: number): number {
  return Math.round(value / 1000);
}

function modelById(models: ProviderModel[], id: string | undefined): string {
  if (!id) {
    return "";
  }
  const match = models.find((model) => model.id === id);
  return match ? match.name : id;
}

function planById(plans: ProviderPlan[], id: string): ProviderPlan | undefined {
  return plans.find((plan) => plan.id === id);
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

function Gauge({
  label,
  used,
  limit,
}: {
  label: string;
  used: number;
  limit: number;
}) {
  const percent =
    limit > 0
      ? Math.min(100, Math.max(0, Math.round((used / limit) * 100)))
      : 0;
  return (
    <div className="space-y-1">
      <div className="flex items-baseline justify-between gap-2">
        <span className={captionClass()}>{label}</span>
        <span className="font-mono text-[10px] text-neutral-900 tabular-nums">
          {fmt(pt.settings.gaugeValue, {
            used: formatUsd(used),
            limit: formatUsd(limit),
            percent,
          })}
        </span>
      </div>
      <div
        className="h-1.5 w-full bg-neutral-200"
        role="progressbar"
        aria-label={fmt(pt.settings.gaugeAria, { label })}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
      >
        <div className="h-full bg-neutral-950" style={{ width: `${percent}%` }} />
      </div>
    </div>
  );
}

function UsageTable({ usage }: { usage: ProviderUsage }) {
  return (
    <table className="w-full border-collapse font-mono text-[11px] text-neutral-900 tabular-nums">
      <thead>
        <tr className="border-b border-black/20 text-[10px] uppercase tracking-wide text-neutral-500">
          <HeadCell>{pt.settings.headers.day}</HeadCell>
          <HeadCell>{pt.settings.headers.model}</HeadCell>
          <HeadCell align="right">{pt.settings.headers.requests}</HeadCell>
          <HeadCell align="right">{pt.settings.headers.cost}</HeadCell>
        </tr>
      </thead>
      <tbody>
        {usage.rows.length === 0 ? (
          <tr className="border-b border-black/20">
            <td colSpan={4} className="py-1 pr-2 text-neutral-500">
              {pt.settings.none}
            </td>
          </tr>
        ) : (
          usage.rows.map((row, index) => (
            <tr
              key={`${row.day}:${row.model}:${index}`}
              className="border-b border-black/20"
            >
              <td className="py-1 pr-2 whitespace-nowrap">{row.day}</td>
              <td className="py-1 pr-2 break-words">{row.model}</td>
              <td className="py-1 pr-2 text-right">{row.requests}</td>
              <td className="py-1 pr-2 text-right whitespace-nowrap">
                {formatUsd(row.costUsd)}
              </td>
            </tr>
          ))
        )}
      </tbody>
      <tfoot>
        <tr className="border-t-2 border-neutral-950 text-[11px]">
          <td className="py-1 pr-2" colSpan={2}>
            {pt.settings.headers.total}
          </td>
          <td className="py-1 pr-2 text-right">{usage.totals.requests}</td>
          <td className="py-1 pr-2 text-right whitespace-nowrap">
            {formatUsd(usage.totals.costUsd)}
          </td>
        </tr>
      </tfoot>
    </table>
  );
}

/**
 * Owner-only settings drawer. Shared right-hand slot with chat and usage; the
 * provider call is loaded when the panel mounts and the usage call when its
 * section is first shown. Both are owner+PIN-elevated server-side, so a
 * `elevation_required` failure swaps the body for a PIN step and the failed
 * call is retried once after unlocking.
 */
export function SettingsPanel({
  open,
  onClose,
  onSessionExpired,
}: SettingsPanelProps) {
  const [section, setSection] = useState<Section>("model");
  const [settings, setSettings] = useState<ProviderSettings | null>(null);
  const [usage, setUsage] = useState<ProviderUsage | null>(null);
  const [mcp, setMcp] = useState<MCPSettings | null>(null);
  const [mcpLoading, setMcpLoading] = useState(false);
  const [mcpBusy, setMcpBusy] = useState<"connect" | "disconnect" | null>(null);
  const [mcpNotice, setMcpNotice] = useState<string | null>(null);
  const [mcpToken, setMcpToken] = useState(0);
  const [settingsLoading, setSettingsLoading] = useState(false);
  const [usageLoading, setUsageLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<PanelFailure | null>(null);
  const [needsElevation, setNeedsElevation] = useState(false);
  const [adminPinSet, setAdminPinSet] = useState<boolean | null>(null);
  const [choosingPin, setChoosingPin] = useState(false);
  const [chosenPin, setChosenPin] = useState<string | null>(null);
  const [elevationBusy, setElevationBusy] = useState(false);
  const [elevationError, setElevationError] = useState<string | null>(null);
  const [settingsToken, setSettingsToken] = useState(0);
  const [usageToken, setUsageToken] = useState(0);
  const [keyEditing, setKeyEditing] = useState(false);
  const [keyDraft, setKeyDraft] = useState("");
  const [keySaving, setKeySaving] = useState(false);
  const [keyNotice, setKeyNotice] = useState<string | null>(null);
  const retryRef = useRef<(() => void) | null>(null);
  const onSessionExpiredRef = useRef(onSessionExpired);

  useEffect(() => {
    onSessionExpiredRef.current = onSessionExpired;
  }, [onSessionExpired]);

  useEffect(() => {
    if (!open || needsElevation) {
      return;
    }

    let cancelled = false;
    setSettingsLoading(true);

    void (async () => {
      try {
        const data = await fetchProviderSettings();
        if (cancelled) {
          return;
        }
        setSettings(data);
        setFailure(null);
      } catch (err: unknown) {
        if (cancelled) {
          return;
        }
        if (err instanceof ChatApiError && err.code === "elevation_required") {
          retryRef.current = () => setSettingsToken((token) => token + 1);
          setNeedsElevation(true);
          setFailure(null);
        } else if (err instanceof SessionExpiredError) {
          setFailure({ code: err.code, message: err.message, scope: "model" });
          onSessionExpiredRef.current?.();
        } else if (err instanceof ChatApiError) {
          setFailure({ code: err.code, message: err.message, scope: "model" });
        } else {
          setFailure({
            message:
              err instanceof Error ? err.message : pt.settings.fallbackError,
            scope: "model",
          });
        }
      } finally {
        if (!cancelled) {
          setSettingsLoading(false);
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [open, needsElevation, settingsToken]);

  useEffect(() => {
    if (!open || needsElevation || section !== "model") {
      return;
    }

    let cancelled = false;
    setUsageLoading(true);

    void (async () => {
      try {
        const data = await fetchProviderUsage();
        if (cancelled) {
          return;
        }
        setUsage(data);
        setFailure(null);
      } catch (err: unknown) {
        if (cancelled) {
          return;
        }
        if (err instanceof ChatApiError && err.code === "elevation_required") {
          retryRef.current = () => setUsageToken((token) => token + 1);
          setNeedsElevation(true);
          setFailure(null);
        } else if (err instanceof SessionExpiredError) {
          setFailure({ code: err.code, message: err.message, scope: "usage" });
          onSessionExpiredRef.current?.();
        } else if (err instanceof ChatApiError) {
          setFailure({ code: err.code, message: err.message, scope: "usage" });
        } else {
          setFailure({
            message:
              err instanceof Error ? err.message : pt.settings.fallbackError,
            scope: "usage",
          });
        }
      } finally {
        if (!cancelled) {
          setUsageLoading(false);
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [open, needsElevation, section, usageToken]);

  useEffect(() => {
    if (!open || needsElevation || section !== "music") {
      return;
    }

    // The consent tab returns to "/?mcp=connected|error". Read the coarse
    // outcome once, then strip it so a reload does not repeat the notice.
    const outcome = new URLSearchParams(window.location.search).get("mcp");
    if (outcome) {
      setMcpNotice(
        outcome === "connected" ? pt.settings.music.connectedNotice : pt.settings.music.errorNotice
      );
      const url = new URL(window.location.href);
      url.searchParams.delete("mcp");
      window.history.replaceState({}, "", url.toString());
    }

    let cancelled = false;
    setMcpLoading(true);

    void (async () => {
      try {
        const data = await fetchMCPStatus();
        if (cancelled) {
          return;
        }
        setMcp(data);
        setFailure(null);
      } catch (err: unknown) {
        if (cancelled) {
          return;
        }
        if (err instanceof ChatApiError && err.code === "elevation_required") {
          retryRef.current = () => setMcpToken((token) => token + 1);
          setNeedsElevation(true);
          setFailure(null);
        } else if (err instanceof SessionExpiredError) {
          setFailure({ code: err.code, message: err.message, scope: "music" });
          onSessionExpiredRef.current?.();
        } else if (err instanceof ChatApiError) {
          setFailure({ code: err.code, message: err.message, scope: "music" });
        } else {
          setFailure({
            message:
              err instanceof Error ? err.message : pt.settings.fallbackError,
            scope: "music",
          });
        }
      } finally {
        if (!cancelled) {
          setMcpLoading(false);
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [open, needsElevation, section, mcpToken]);

  if (!open) {
    return null;
  }

  const reportSettingsFailure = (err: unknown, retry: () => void) => {
    if (err instanceof ChatApiError && err.code === "elevation_required") {
      retryRef.current = retry;
      setNeedsElevation(true);
      setFailure(null);
      return;
    }
    if (err instanceof SessionExpiredError) {
      setFailure({ code: err.code, message: err.message, scope: "model" });
      onSessionExpiredRef.current?.();
      return;
    }
    if (err instanceof ChatApiError) {
      setFailure({ code: err.code, message: err.message, scope: "model" });
      return;
    }
    setFailure({
      message: err instanceof Error ? err.message : pt.settings.fallbackError,
      scope: "model",
    });
  };

  const applyPatch = (patch: ProviderSettingsPatch) => {
    setSaving(true);
    void (async () => {
      try {
        const data = await updateProviderSettings(patch);
        setSettings(data);
        setFailure(null);
      } catch (err: unknown) {
        reportSettingsFailure(err, () => applyPatch(patch));
      } finally {
        setSaving(false);
      }
    })();
  };

  const submitKey = (key: string) => {
    if (!key.trim()) {
      return;
    }
    setKeySaving(true);
    setKeyNotice(null);
    void (async () => {
      try {
        await saveProviderKey(key.trim());
        setSettings((prev) =>
          prev ? { ...prev, keyConfigured: true } : prev
        );
        setKeyDraft("");
        setKeyEditing(false);
        setKeyNotice(pt.settings.keySaved);
        setFailure(null);
      } catch (err: unknown) {
        reportSettingsFailure(err, () => submitKey(key));
      } finally {
        setKeySaving(false);
      }
    })();
  };

  const reportMCPFailure = (err: unknown, retry: () => void) => {
    if (err instanceof ChatApiError && err.code === "elevation_required") {
      retryRef.current = retry;
      setNeedsElevation(true);
      setFailure(null);
      return;
    }
    if (err instanceof SessionExpiredError) {
      setFailure({ code: err.code, message: err.message, scope: "music" });
      onSessionExpiredRef.current?.();
      return;
    }
    setFailure({
      message: err instanceof Error ? err.message : pt.settings.fallbackError,
      scope: "music",
    });
  };

  const startMCPConnect = () => {
    setMcpBusy("connect");
    setMcpNotice(null);
    // Opened inside the click so the consent tab is not treated as a popup
    // blocked by the browser.
    const tab = window.open("about:blank", "_blank");
    void (async () => {
      try {
        const url = await connectMCP();
        if (tab) {
          tab.location.href = url;
          setMcpNotice(pt.settings.music.opened);
        } else {
          window.location.assign(url);
        }
        setFailure(null);
      } catch (err: unknown) {
        tab?.close();
        reportMCPFailure(err, startMCPConnect);
      } finally {
        setMcpBusy(null);
      }
    })();
  };

  const dropMCPLink = () => {
    setMcpBusy("disconnect");
    setMcpNotice(null);
    void (async () => {
      try {
        await disconnectMCP();
        setMcp((prev) =>
          prev
            ? {
                ...prev,
                connected: false,
                needsAuth: false,
                scope: undefined,
                expiresAt: undefined,
                lastError: undefined,
              }
            : prev
        );
        setFailure(null);
      } catch (err: unknown) {
        reportMCPFailure(err, dropMCPLink);
      } finally {
        setMcpBusy(null);
      }
    })();
  };

  useEffect(() => {
    if (!needsElevation) {
      return;
    }
    let cancelled = false;
    void (async () => {
      try {
        const state = await fetchAdminState();
        if (!cancelled) {
          setAdminPinSet(state.adminPinSet);
        }
      } catch {
        // An unreadable state must not block the unlock: fall back to asking for
        // an existing PIN, which is the safe half of the two behaviours.
        if (!cancelled) {
          setAdminPinSet(true);
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [needsElevation]);

  const handleElevate = (pin: string) => {
    if (adminPinSet === false) {
      if (!choosingPin) {
        setChosenPin(pin);
        setChoosingPin(true);
        setElevationError(null);
        return;
      }
      if (chosenPin !== pin) {
        setChosenPin(null);
        setChoosingPin(false);
        setElevationError(pt.settings.elevation.mismatch);
        return;
      }
    }

    setElevationBusy(true);
    setElevationError(null);
    void (async () => {
      try {
        await elevateSettings(pin, adminPinSet === false ? pin : undefined);
        setNeedsElevation(false);
        setAdminPinSet(true);
        setChoosingPin(false);
        setChosenPin(null);
        const retry = retryRef.current;
        retryRef.current = null;
        retry?.();
      } catch (err: unknown) {
        if (err instanceof ChatApiError && err.code === "invalid_admin_pin") {
          setElevationError(pt.errors.invalidPin);
        } else if (
          err instanceof ChatApiError &&
          err.code === "admin_pin_invalid"
        ) {
          setElevationError(pt.settings.elevation.pinInvalid);
        } else if (
          err instanceof ChatApiError &&
          err.code === "too_many_attempts"
        ) {
          setElevationError(pt.errors.tooMany);
        } else if (err instanceof SessionExpiredError) {
          setElevationError(err.message);
          onSessionExpiredRef.current?.();
        } else if (err instanceof ChatApiError) {
          setElevationError(err.message);
        } else {
          setElevationError(
            err instanceof Error ? err.message : pt.settings.elevation.failed
          );
        }
      } finally {
        setElevationBusy(false);
      }
    })();
  };

  const choosingFirstPIN = adminPinSet === false;
  const elevationHeading = choosingFirstPIN
    ? choosingPin
      ? pt.settings.elevation.confirmHeading
      : pt.settings.elevation.setHeading
    : pt.settings.elevation.heading;
  const elevationHint = choosingFirstPIN
    ? choosingPin
      ? pt.settings.elevation.confirmHint
      : pt.settings.elevation.setHint
    : pt.settings.elevation.hint;
  const elevationCaption = choosingFirstPIN
    ? choosingPin
      ? pt.settings.elevation.confirmCaption
      : pt.settings.elevation.setCaption
    : pt.settings.elevation.caption;

  const chatModels = settings
    ? settings.models.filter((model) => model.toolsSupported)
    : [];

  const geminiModelOptions = (settings?.geminiModels ?? []).map((model) => ({
    id: model.id,
    label: model.name,
  }));
  const openCodeModelOptions = chatModels.map((model) => ({
    id: model.id,
    label: fmt(pt.settings.modelOption, {
      name: model.name,
      price: fmt(pt.settings.monthly, {
        amount: formatUsd(model.monthlyUsd),
      }),
      context: formatThousands(model.contextLimit),
    }),
  }));
  const modelsForProvider = (provider: ProviderId) =>
    provider === "gemini" ? geminiModelOptions : openCodeModelOptions;
  const audienceRows = settings
    ? settings.functions
        .filter((row) => row.choiceOf === "provider")
        .map((row) => ({
          id: row.id,
          provider: row.provider,
          model: row.model,
          pinned: row.pinned === true,
        }))
    : [];
  const geminiOptions = settings?.geminiModels ?? [];
  const geminiFunctions = settings
    ? settings.functions.filter((row) => row.choiceOf === "gemini")
    : [];
  const functionLabel = (id: string) =>
    (
      pt.settings.functionLabels as unknown as Record<string, string>
    )[id] ?? id;

  const modelSelect = (
    key: string,
    label: string,
    aria: string,
    value: string,
    options: { id: string; label: string }[],
    onChange: (value: string) => void,
    emptyLabel?: string,
  ) => (
    <label key={key} className="block space-y-1">
      <span className={captionClass()}>{label}</span>
      <select
        aria-label={aria}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        disabled={saving}
        className={selectClass()}
      >
        {emptyLabel !== undefined && <option value="">{emptyLabel}</option>}
        {value !== "" && !options.some((option) => option.id === value) && (
          <option value={value}>{value}</option>
        )}
        {options.map((option) => (
          <option key={option.id} value={option.id}>
            {option.label}
          </option>
        ))}
      </select>
    </label>
  );

  const failureBlock = (scope: FailureScope) =>
    failure && failure.scope === scope ? (
      <div className="space-y-1">
        <p className="font-mono text-xs text-neutral-900">
          {pt.settings.unavailable}
        </p>
        <p className="font-mono text-[10px] text-neutral-500 break-words">
          {[failure.code, failure.message].filter(Boolean).join(" · ")}
        </p>
      </div>
    ) : null;

  return (
    <aside
      className="fixed inset-y-0 right-0 z-30 w-full sm:w-96 bg-white border-l-2 border-neutral-950 flex flex-col"
      aria-label={pt.settings.aria}
    >
      <div className="px-5 py-4 border-b border-neutral-200 flex items-center justify-between">
        <span className="font-sans text-sm font-semibold text-neutral-950">
          {pt.settings.title}
        </span>
        <button
          onClick={onClose}
          className="min-h-[40px] min-w-[40px] flex items-center justify-center rounded-full hover:bg-neutral-100 text-neutral-700 cursor-pointer"
          aria-label={pt.settings.closeAria}
        >
          <X className="w-4 h-4" />
        </button>
      </div>

      <div
        className="px-5 py-3 border-b border-neutral-200 flex items-center gap-2"
        role="group"
        aria-label={pt.settings.sectionsAria}
      >
        {(["model", "music"] as Section[]).map((value) => {
          const selected = value === section;
          return (
            <button
              key={value}
              type="button"
              onClick={() => setSection(value)}
              aria-pressed={selected}
              className={`font-mono text-[11px] px-2 py-1 border cursor-pointer ${
                selected
                  ? "border-neutral-950 bg-neutral-950 text-white"
                  : "border-black/20 bg-white text-neutral-900 hover:bg-neutral-50"
              }`}
            >
              {value === "model"
                ? pt.settings.sectionModel
                : pt.settings.sectionMusic}
            </button>
          );
        })}
      </div>

      <div className="flex-1 overflow-y-auto p-5 space-y-5 select-text">
        {needsElevation && (
          <section
            aria-label={elevationHeading}
            className="space-y-3"
          >
            <h2 className="font-sans text-sm font-semibold text-neutral-950">
              {elevationHeading}
            </h2>
            <p className="font-mono text-[10px] text-neutral-500 leading-relaxed">
              {elevationHint}
            </p>
            <PinPad
              onSubmit={handleElevate}
              busy={elevationBusy}
              caption={elevationCaption}
            />
            {elevationBusy && (
              <p className="font-mono text-[10px] text-neutral-500">
                {pt.settings.elevation.busy}
              </p>
            )}
            {elevationError && (
              <p role="alert" className="font-mono text-[11px] text-neutral-900">
                {elevationError}
              </p>
            )}
          </section>
        )}

        {!needsElevation && section === "model" && (
          <>
            {(settingsLoading || (!settings && !failure)) && (
              <p className="font-mono text-xs text-neutral-500">
                {pt.settings.loading}
              </p>
            )}

            {!settingsLoading && failureBlock("model")}

            {!settingsLoading &&
              (!failure || failure.scope !== "model") &&
              settings && (
              <>
                {settings.fallbackState.active && (
                  <div
                    role="status"
                    className="border border-neutral-950 px-3 py-2 space-y-1"
                  >
                    <p className="font-mono text-[11px] text-neutral-900 break-words">
                      {fmt(pt.settings.fallbackBanner, {
                        from: modelById(
                          settings.models,
                          settings.fallbackState.from
                        ),
                        to: modelById(
                          settings.models,
                          settings.fallbackState.to
                        ),
                      })}
                    </p>
                    {settings.fallbackState.reason && (
                      <p className="font-mono text-[10px] text-neutral-500 break-words">
                        {fmt(pt.settings.fallbackReason, {
                          reason: settings.fallbackState.reason,
                        })}
                      </p>
                    )}
                  </div>
                )}

                <fieldset className="space-y-1" disabled={saving}>
                  <legend className={captionClass()}>
                    {pt.settings.providerHeading}
                  </legend>
                  {PROVIDERS.map((id) => (
                    <label
                      key={id}
                      className="flex items-center gap-2 font-mono text-[11px] text-neutral-900 cursor-pointer"
                    >
                      <input
                        type="radio"
                        name="flo-provider"
                        value={id}
                        checked={settings.provider === id}
                        onChange={() => applyPatch({ provider: id })}
                        aria-label={pt.settings.providers[id]}
                        className="accent-neutral-950"
                      />
                      <span>{pt.settings.providers[id]}</span>
                    </label>
                  ))}
                </fieldset>

                <label className="block space-y-1">
                  <span className={captionClass()}>
                    {pt.settings.planHeading}
                  </span>
                  <select
                    aria-label={pt.settings.planAria}
                    value={settings.plan}
                    onChange={(event) => {
                      const plan = planById(settings.plans, event.target.value);
                      if (plan) {
                        applyPatch({ plan: plan.id });
                      }
                    }}
                    disabled={saving}
                    className={selectClass()}
                  >
                    {settings.plans.map((plan) => (
                      <option key={plan.id} value={plan.id}>
                        {fmt(pt.settings.planOption, {
                          name: plan.label,
                          price: fmt(pt.settings.monthly, {
                            amount: formatUsd(plan.monthlyUsd),
                          }),
                        })}
                      </option>
                    ))}
                  </select>
                </label>

                {audienceRows.map((row) => (
                  <div key={row.id} className="space-y-2">
                    <label className="block space-y-1">
                      <span className={captionClass()}>
                        {fmt(pt.settings.providerRow, {
                          function: functionLabel(row.id),
                        })}
                      </span>
                      <select
                        aria-label={fmt(pt.settings.providerRowAria, {
                          function: functionLabel(row.id),
                        })}
                        value={row.pinned ? row.provider : ""}
                        onChange={(event) =>
                          applyPatch({
                            functionProviders: {
                              [row.id]: event.target.value,
                            },
                          })
                        }
                        disabled={saving}
                        className={selectClass()}
                      >
                        <option value="">
                          {fmt(pt.settings.providerDefault, {
                            provider: settings.provider,
                          })}
                        </option>
                        <option value="gemini">
                          {pt.settings.providerGemini}
                        </option>
                        <option value="opencode">
                          {pt.settings.providerOpenCode}
                        </option>
                      </select>
                    </label>
                    {modelSelect(
                      row.id,
                      pt.settings.modelHeading,
                      fmt(pt.settings.modelRowAria, {
                        function: functionLabel(row.id),
                      }),
                      row.model,
                      modelsForProvider(row.provider),
                      (value) =>
                        applyPatch({ functions: { [row.id]: value } })
                    )}
                  </div>
                ))}

                <section className="space-y-2">
                  <h2 className={captionClass()}>
                    {pt.settings.functionsHeading}
                  </h2>
                  <p className="font-mono text-[10px] text-neutral-500 leading-relaxed">
                    {pt.settings.functionsHint}
                  </p>
                  {settings.geminiCatalogError && (
                    <p className="font-mono text-[10px] text-neutral-500 break-words">
                      {fmt(pt.settings.geminiCatalogError, {
                        message: settings.geminiCatalogError,
                      })}
                    </p>
                  )}
                  {geminiFunctions.map((row) =>
                    modelSelect(
                      row.id,
                      functionLabel(row.id),
                      fmt(pt.settings.functionAria, {
                        function: functionLabel(row.id),
                      }),
                      row.model,
                      geminiOptions.map((model) => ({
                        id: model.id,
                        label: model.name,
                      })),
                      (value) =>
                        applyPatch({ functions: { [row.id]: value } }),
                      fmt(pt.settings.functionDefault, {
                        model: row.defaultModel,
                      })
                    )
                  )}
                </section>

                <section className="space-y-2">
                  <h2 className={captionClass()}>
                    {pt.settings.keyHeading}
                  </h2>
                  {settings.keyConfigured && !keyEditing ? (
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-mono text-[11px] text-neutral-900">
                        {pt.settings.keyConfigured}
                      </span>
                      <button
                        type="button"
                        onClick={() => {
                          setKeyNotice(null);
                          setKeyEditing(true);
                        }}
                        className={miniButtonClass()}
                      >
                        {pt.settings.keyReplace}
                      </button>
                    </div>
                  ) : (
                    <form
                      className="space-y-2"
                      onSubmit={(event) => {
                        event.preventDefault();
                        submitKey(keyDraft);
                      }}
                    >
                      <input
                        type="password"
                        value={keyDraft}
                        onChange={(event) => setKeyDraft(event.target.value)}
                        placeholder={pt.settings.keyPlaceholder}
                        aria-label={pt.settings.keyAria}
                        autoComplete="off"
                        spellCheck={false}
                        className="w-full min-h-[36px] px-2 py-1 border border-black/20 bg-white font-mono text-[11px] text-neutral-900 placeholder:text-neutral-400 focus:outline-none focus:border-neutral-950"
                      />
                      <button
                        type="submit"
                        disabled={keySaving || keyDraft.trim().length === 0}
                        className={`${miniButtonClass()} disabled:opacity-40 disabled:cursor-default`}
                      >
                        {keySaving ? pt.settings.keySaving : pt.settings.keySave}
                      </button>
                    </form>
                  )}
                  {keyNotice && (
                    <p className="font-mono text-[10px] text-neutral-500">
                      {keyNotice}
                    </p>
                  )}
                </section>

                <section className="space-y-1">
                  <h2 className={captionClass()}>
                    {pt.settings.fallbackHeading}
                  </h2>
                  <ul className="font-mono text-[11px] text-neutral-900 space-y-0.5">
                    {settings.fallback.map((id) => (
                      <li key={id} className="break-words">
                        {modelById(settings.models, id)}
                      </li>
                    ))}
                  </ul>
                  <p className="font-mono text-[10px] text-neutral-500 leading-relaxed">
                    {pt.settings.fallbackHint}
                  </p>
                </section>
              </>
            )}
          </>
        )}

        {!needsElevation && section === "model" && (
          <>
            {(usageLoading || (!usage && !failure)) && (
              <p className="font-mono text-xs text-neutral-500">
                {pt.settings.loading}
              </p>
            )}

            {!usageLoading && failureBlock("usage")}

            {!usageLoading && failure?.scope === "usage" && (
              <button
                type="button"
                onClick={() => setUsageToken((token) => token + 1)}
                aria-label={pt.settings.usageRefreshAria}
                className={miniButtonClass()}
              >
                {pt.settings.usageRefresh}
              </button>
            )}

            {!usageLoading &&
              (!failure || failure.scope !== "usage") &&
              usage && (
              <>
                <section className="space-y-3">
                  <p className="font-mono text-[11px] text-neutral-900">
                    {fmt(pt.settings.planLine, {
                      plan: usage.plan,
                      amount: formatUsd(usage.monthlyUsd),
                    })}
                  </p>
                  <Gauge
                    label={pt.settings.gaugeFiveHour}
                    used={usage.windows.fiveHour.used}
                    limit={usage.windows.fiveHour.limit}
                  />
                  <Gauge
                    label={pt.settings.gaugeWeek}
                    used={usage.windows.week.used}
                    limit={usage.windows.week.limit}
                  />
                  <Gauge
                    label={pt.settings.gaugeMonth}
                    used={usage.windows.month.used}
                    limit={usage.windows.month.limit}
                  />
                </section>

                <section
                  aria-label={pt.settings.usageRowsAria}
                  className="space-y-1"
                >
                  <div className="flex items-center justify-between gap-2">
                    <h2 className={captionClass()}>
                      {pt.settings.usageHeading}
                    </h2>
                    <button
                      type="button"
                      onClick={() => setUsageToken((token) => token + 1)}
                      aria-label={pt.settings.usageRefreshAria}
                      className={miniButtonClass()}
                    >
                      {pt.settings.usageRefresh}
                    </button>
                  </div>
                  <UsageTable usage={usage} />
                </section>

                <p className="font-mono text-[10px] text-neutral-500 break-words">
                  {fmt(pt.settings.asOf, {
                    timestamp: formatOperatorTimestamp(usage.asOf),
                  })}
                </p>
              </>
            )}
          </>
        )}

        {!needsElevation && section === "music" && (
          <>
            {(mcpLoading || (!mcp && !failure)) && (
              <p className="font-mono text-xs text-neutral-500">
                {pt.settings.loading}
              </p>
            )}

            {!mcpLoading && failureBlock("music")}

            {!mcpLoading && failure?.scope === "music" && (
              <button
                type="button"
                onClick={() => setMcpToken((token) => token + 1)}
                className={miniButtonClass()}
              >
                {pt.settings.music.refresh}
              </button>
            )}

            {!mcpLoading &&
              (!failure || failure.scope !== "music") &&
              mcp && (
              <section className="space-y-3">
                <h2 className={captionClass()}>{pt.settings.music.heading}</h2>
                {!mcp.configured ? (
                  <p className="font-mono text-[11px] text-neutral-500 leading-relaxed">
                    {pt.settings.music.off}
                  </p>
                ) : (
                  <>
                    <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 font-mono text-[11px] text-neutral-900">
                      <dt className={captionClass()}>
                        {pt.settings.music.endpoint}
                      </dt>
                      <dd className="break-words">
                        {mcp.serverUrl ?? pt.settings.none}
                      </dd>
                      <dt className={captionClass()}>
                        {pt.settings.music.state}
                      </dt>
                      <dd>
                        {mcp.connected
                          ? pt.settings.music.connected
                          : pt.settings.music.disconnected}
                      </dd>
                      {mcp.scope && (
                        <>
                          <dt className={captionClass()}>
                            {pt.settings.music.scope}
                          </dt>
                          <dd className="break-words">{mcp.scope}</dd>
                        </>
                      )}
                      {mcp.expiresAt && (
                        <>
                          <dt className={captionClass()}>
                            {pt.settings.music.expires}
                          </dt>
                          <dd>{formatOperatorTimestamp(mcp.expiresAt)}</dd>
                        </>
                      )}
                    </dl>

                    {mcp.needsAuth && (
                      <p className="font-mono text-[11px] text-neutral-900 leading-relaxed">
                        {pt.settings.music.needsAuth}
                      </p>
                    )}

                    {mcp.lastError && (
                      <p className="font-mono text-[10px] text-neutral-500 break-words">
                        {pt.settings.music.lastError}: {mcp.lastError}
                      </p>
                    )}

                    <div className="flex items-center gap-2">
                      {mcp.connected ? (
                        <button
                          type="button"
                          onClick={dropMCPLink}
                          disabled={mcpBusy !== null}
                          className={miniButtonClass()}
                        >
                          {mcpBusy === "disconnect"
                            ? pt.settings.music.disconnecting
                            : pt.settings.music.disconnect}
                        </button>
                      ) : (
                        <button
                          type="button"
                          onClick={startMCPConnect}
                          disabled={mcpBusy !== null}
                          className={
                            "font-mono text-[11px] px-2 py-1 border border-neutral-950 " +
                            "bg-neutral-950 text-white hover:bg-neutral-800 " +
                            "disabled:opacity-50 cursor-pointer"
                          }
                        >
                          {mcpBusy === "connect"
                            ? pt.settings.music.connecting
                            : pt.settings.music.connect}
                        </button>
                      )}
                      <button
                        type="button"
                        onClick={() => {
                          setMcpNotice(null);
                          setMcpToken((token) => token + 1);
                        }}
                        disabled={mcpBusy !== null}
                        className={miniButtonClass()}
                      >
                        {pt.settings.music.refresh}
                      </button>
                    </div>

                    {mcpNotice && (
                      <p
                        role="status"
                        className="font-mono text-[10px] text-neutral-500 leading-relaxed"
                      >
                        {mcpNotice}
                      </p>
                    )}
                  </>
                )}
              </section>
            )}
          </>
        )}
      </div>
    </aside>
  );
}
