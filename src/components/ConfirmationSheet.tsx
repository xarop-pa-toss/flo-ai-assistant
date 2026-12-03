import React, { useEffect, useRef } from "react";
import { Confirmation } from "../types";
import { pt } from "../ui/strings";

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
 * Escape cancels while focus is inside the sheet; confirming needs a
 * deliberate tab/click. Nothing here submits on a timer.
 */
export function ConfirmationSheet({
  confirmation,
  pending = false,
  error = null,
  onConfirm,
  onCancel,
}: ConfirmationSheetProps) {
  const sheetRef = useRef<HTMLElement>(null);
  const cancelRef = useRef<HTMLButtonElement>(null);
  const titleId = `confirm-${confirmation.requestId || "tool"}`;

  // Return focus to whatever opened the sheet (usually the composer).
  useEffect(() => {
    const previous =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    return () => {
      if (previous && document.contains(previous)) {
        previous.focus();
      }
    };
  }, []);

  // Focus the non-destructive control. Never autofocus confirm.
  useEffect(() => {
    cancelRef.current?.focus();
  }, [confirmation.requestId]);

  // While a decision is in flight both buttons are disabled; keep focus on the
  // sheet so Escape still cancels instead of falling to the page body.
  useEffect(() => {
    if (pending) {
      sheetRef.current?.focus();
    }
  }, [pending]);

  const handleKeyDown = (event: React.KeyboardEvent<HTMLElement>) => {
    if (event.key === "Escape") {
      // Scoped to the sheet: Escape typed in the composer never reaches this
      // handler, so it cannot cancel a pending destructive action.
      event.preventDefault();
      event.stopPropagation();
      if (!pending) {
        onCancel();
      }
      return;
    }

    if (event.key !== "Tab") {
      if (
        (event.key === "Enter" || event.key === " ") &&
        event.target === sheetRef.current
      ) {
        // The sheet container itself is never an action target.
        event.preventDefault();
      }
      return;
    }

    const root = sheetRef.current;
    if (!root) {
      return;
    }
    const focusable = root.querySelectorAll<HTMLElement>(
      'button:not([disabled]), [href], input:not([disabled]), ' +
        'select:not([disabled]), textarea:not([disabled]), ' +
        '[tabindex]:not([tabindex="-1"])'
    );
    if (focusable.length === 0) {
      event.preventDefault();
      root.focus();
      return;
    }

    const first = focusable[0];
    const last = focusable[focusable.length - 1];
    const active = document.activeElement;
    if (event.shiftKey) {
      if (active === first || !root.contains(active)) {
        event.preventDefault();
        last.focus();
      }
    } else if (active === last || !root.contains(active)) {
      event.preventDefault();
      first.focus();
    }
  };

  return (
    <section
      ref={sheetRef}
      role="alertdialog"
      aria-modal="true"
      aria-labelledby={titleId}
      aria-busy={pending}
      tabIndex={-1}
      onKeyDown={handleKeyDown}
      className="mx-4 mb-3 border border-neutral-950 bg-white p-3 select-text focus:outline-none"
    >
      <p className="font-mono text-[10px] uppercase tracking-wide text-neutral-500">
        <span aria-hidden="true">— </span>
        {pt.confirmation.required}
        {confirmation.tool ? ` · ${confirmation.tool}` : null}
      </p>

      <p
        id={titleId}
        className="mt-1.5 text-sm leading-relaxed text-neutral-950 break-words"
      >
        {confirmation.prompt.trim() || pt.confirmation.fallbackPrompt}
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
            {pt.common.requestLabel}: {confirmation.requestId || "—"}
          </p>
        </div>
      )}

      <div className="mt-3 flex flex-wrap items-center justify-between gap-2">
        <span
          className="font-mono text-[10px] text-neutral-500"
          aria-live="polite"
        >
          {pending ? pt.confirmation.sending : pt.confirmation.hint}
        </span>
        <div className="flex items-center gap-2">
          <button
            ref={cancelRef}
            type="button"
            onClick={onCancel}
            disabled={pending}
            className={buttonClass}
          >
            {pt.confirmation.cancel}
          </button>
          <button
            type="button"
            onClick={onConfirm}
            disabled={pending}
            className={buttonClass}
          >
            {pt.confirmation.confirm}
          </button>
        </div>
      </div>
    </section>
  );
}
