import React, { useEffect, useRef } from "react";
import { Confirmation } from "../types";

export interface ConfirmationSheetProps {
  confirmation: Confirmation;
  pending?: boolean;
  error?: string | null;
  onConfirm: () => void;
  onCancel: () => void;
}

const buttonClass =
  "px-3 py-2 font-mono text-xs border border-neutral-950 bg-white text-neutral-950 " +
  "hover:bg-neutral-50 focus:outline-none focus-visible:bg-neutral-950 " +
  "focus-visible:text-white disabled:opacity-40 disabled:hover:bg-white " +
  "disabled:cursor-default cursor-pointer whitespace-nowrap";

/**
 * Inline confirmation above the composer. Cancel is focused on open and
 * Escape always cancels; confirming needs a deliberate tab/click. Nothing
 * here submits on a timer.
 */
export function ConfirmationSheet({
  confirmation,
  pending = false,
  error = null,
  onConfirm,
  onCancel,
}: ConfirmationSheetProps) {
  const cancelRef = useRef<HTMLButtonElement>(null);
  const titleId = `confirm-${confirmation.requestId || "tool"}`;

  // Focus the non-destructive control. Never autofocus confirm.
  useEffect(() => {
    cancelRef.current?.focus();
  }, [confirmation.requestId]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") {
        return;
      }
      event.preventDefault();
      if (!pending) {
        onCancel();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [onCancel, pending]);

  return (
    <section
      role="group"
      aria-labelledby={titleId}
      aria-busy={pending}
      className="mx-4 mb-3 border border-neutral-950 bg-white p-3 select-text"
    >
      <p className="font-mono text-[10px] uppercase tracking-wide text-neutral-500">
        <span aria-hidden="true">— </span>
        confirmation required
        {confirmation.tool ? ` · ${confirmation.tool}` : null}
      </p>

      <p
        id={titleId}
        className="mt-1.5 text-sm leading-relaxed text-neutral-950 break-words"
      >
        {confirmation.prompt.trim() || "Proceed with this action?"}
      </p>

      {error && (
        <div
          role="alert"
          className="mt-2 border border-neutral-950 bg-white p-2.5 font-mono text-[11px] text-neutral-950"
        >
          <p className="leading-snug break-words">
            <span aria-hidden="true">× </span>
            {error}
          </p>
          <p className="mt-1 text-[10px] text-neutral-600 break-words">
            req: {confirmation.requestId || "—"}
          </p>
        </div>
      )}

      <div className="mt-3 flex flex-wrap items-center justify-between gap-2">
        <span
          className="font-mono text-[10px] text-neutral-500"
          aria-live="polite"
        >
          {pending ? "sending · waiting for Flo" : "esc cancels · tab to confirm"}
        </span>
        <div className="flex items-center gap-2">
          <button
            ref={cancelRef}
            type="button"
            onClick={onCancel}
            disabled={pending}
            className={buttonClass}
          >
            [ cancel ]
          </button>
          <button
            type="button"
            onClick={onConfirm}
            disabled={pending}
            className={buttonClass}
          >
            [ confirm ]
          </button>
        </div>
      </div>
    </section>
  );
}
