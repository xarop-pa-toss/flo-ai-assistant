import React from "react";
import { AuthConfig, AuthMode } from "../auth/session";

export interface IdentityPickerProps {
  config: AuthConfig | null;
  selectedUserId: string | null;
  mode: AuthMode;
  loading?: boolean;
  disabled?: boolean;
  onSelectUser: (userId: string) => void;
  onModeChange: (mode: AuthMode) => void;
  onGuest: () => void;
}

const MODE_HINTS: Record<AuthMode, string> = {
  dialogue:
    "One person at a time; Flo asks who is speaking before acting.",
  open: "Everyone can talk; each person authorizes their own private actions.",
};

export function IdentityPicker({
  config,
  selectedUserId,
  mode,
  loading = false,
  disabled = false,
  onSelectUser,
  onModeChange,
  onGuest,
}: IdentityPickerProps) {
  return (
    <section className="space-y-4" aria-label="Choose who is signing in">
      <div className="flex items-baseline justify-between gap-3">
        <h2 className="font-mono text-[10px] uppercase tracking-[0.2em] text-neutral-500">
          Household
        </h2>
        {config && (
          <span className="font-mono text-[10px] text-neutral-400">
            {config.ttlMinutes} min session
          </span>
        )}
      </div>

      {loading ? (
        <p className="font-mono text-xs text-neutral-500">
          checking session…
        </p>
      ) : !config ? (
        <p className="font-mono text-xs text-neutral-500">
          Household list unavailable. Try again.
        </p>
      ) : config.users.length === 0 ? (
        <p className="font-mono text-xs text-neutral-500">
          No household members are configured.
        </p>
      ) : (
        <div className="space-y-2">
          {config.users.map((user) => {
            const selected = user.id === selectedUserId;
            return (
              <button
                key={user.id}
                type="button"
                onClick={() => onSelectUser(user.id)}
                disabled={disabled}
                aria-pressed={selected}
                className={`w-full flex items-center justify-between gap-3 border px-4 py-3 text-left transition-colors cursor-pointer disabled:opacity-40 disabled:cursor-default ${
                  selected
                    ? "border-neutral-950 bg-neutral-950 text-white"
                    : "border-neutral-900 bg-white text-neutral-950 hover:bg-neutral-50"
                }`}
              >
                <span className="font-sans text-sm font-semibold">
                  {user.displayName}
                </span>
                <span
                  className={`font-mono text-[10px] uppercase tracking-wide ${
                    selected ? "text-neutral-300" : "text-neutral-500"
                  }`}
                >
                  {user.role}
                </span>
              </button>
            );
          })}
        </div>
      )}

      {config?.guestAllowed && (
        <button
          type="button"
          onClick={onGuest}
          disabled={disabled}
          className="w-full flex items-center justify-between gap-3 border border-neutral-900 bg-white px-4 py-3 text-left text-neutral-950 transition-colors hover:bg-neutral-50 cursor-pointer disabled:opacity-40 disabled:cursor-default"
        >
          <span className="font-sans text-sm">Continue as guest</span>
          <span className="font-mono text-[10px] text-neutral-500">
            limited · no history
          </span>
        </button>
      )}

      <div className="space-y-2">
        <span className="font-mono text-[10px] uppercase tracking-[0.2em] text-neutral-500">
          Mode
        </span>
        <div
          role="group"
          aria-label="Conversation mode"
          className="grid grid-cols-2 gap-2"
        >
          {(["dialogue", "open"] as const).map((value) => {
            const selected = mode === value;
            return (
              <button
                key={value}
                type="button"
                onClick={() => onModeChange(value)}
                disabled={disabled}
                aria-pressed={selected}
                className={`border px-3 py-2 font-mono text-[11px] uppercase tracking-wide transition-colors cursor-pointer disabled:opacity-40 disabled:cursor-default ${
                  selected
                    ? "border-neutral-950 bg-neutral-950 text-white"
                    : "border-neutral-300 bg-white text-neutral-700 hover:border-neutral-950"
                }`}
              >
                {value}
              </button>
            );
          })}
        </div>
        <p className="font-mono text-[10px] leading-relaxed text-neutral-500">
          {MODE_HINTS[mode]}
        </p>
      </div>
    </section>
  );
}
