import React, { useCallback, useEffect, useState } from "react";
import { Check, Delete } from "lucide-react";
import { fmt, pt } from "../ui/strings";

export interface PinPadProps {
  /** Called only on an explicit submit with 4–12 digits. */
  onSubmit: (pin: string) => void;
  disabled?: boolean;
  busy?: boolean;
  caption?: string;
}

const MIN_PIN_LENGTH = 4;
const MAX_PIN_LENGTH = 12;
const DIGITS = ["1", "2", "3", "4", "5", "6", "7", "8", "9"];

const keyClass =
  "h-14 border border-neutral-900 bg-white font-mono text-lg text-neutral-950 " +
  "transition-colors hover:bg-neutral-50 active:bg-neutral-950 active:text-white " +
  "disabled:opacity-30 disabled:hover:bg-white disabled:active:bg-white " +
  "disabled:active:text-neutral-950 cursor-pointer disabled:cursor-default " +
  "flex items-center justify-center";

export function PinPad({
  onSubmit,
  disabled = false,
  busy = false,
  caption,
}: PinPadProps) {
  const [pin, setPin] = useState("");
  const isBlocked = disabled || busy;

  const appendDigit = useCallback(
    (digit: string) => {
      if (isBlocked) {
        return;
      }
      setPin((prev) => (prev.length >= MAX_PIN_LENGTH ? prev : prev + digit));
    },
    [isBlocked]
  );

  const removeDigit = useCallback(() => {
    if (isBlocked) {
      return;
    }
    setPin((prev) => prev.slice(0, -1));
  }, [isBlocked]);

  const submit = useCallback(() => {
    if (isBlocked || pin.length < MIN_PIN_LENGTH) {
      return;
    }
    onSubmit(pin);
    setPin("");
  }, [isBlocked, onSubmit, pin]);

  // Keyboard support for the lock screen: digits, backspace, explicit Enter.
  useEffect(() => {
    if (isBlocked) {
      return;
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) {
        return;
      }
      const target = event.target;
      if (target instanceof HTMLElement) {
        const tag = target.tagName;
        if (tag === "INPUT" || tag === "TEXTAREA" || target.isContentEditable) {
          return;
        }
      }
      if (/^[0-9]$/.test(event.key)) {
        event.preventDefault();
        appendDigit(event.key);
        return;
      }
      if (event.key === "Backspace") {
        event.preventDefault();
        removeDigit();
        return;
      }
      if (event.key === "Enter") {
        event.preventDefault();
        submit();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [appendDigit, isBlocked, removeDigit, submit]);

  return (
    <div>
      <div className="flex flex-col items-center gap-1.5" aria-live="polite">
        <div className="h-6 flex items-center gap-1.5" aria-hidden="true">
          {pin.length === 0 ? (
            <span className="font-mono text-[11px] text-neutral-400">
              {pt.pin.empty}
            </span>
          ) : (
            pin.split("").map((_, index) => (
              <span
                key={index}
                className="inline-block h-2 w-2 rounded-full bg-neutral-950"
              />
            ))
          )}
        </div>
        <p className="font-mono text-[10px] uppercase tracking-wide text-neutral-500">
          {caption ?? pt.pin.caption}
        </p>
        <p className="sr-only">
          {fmt(pt.pin.progress, {
            entered: pin.length,
            total: MAX_PIN_LENGTH,
          })}
        </p>
      </div>

      <div className="mt-4 grid grid-cols-3 gap-2" role="group" aria-label={pt.pin.keypadAria}>
        {DIGITS.map((digit) => (
          <button
            key={digit}
            type="button"
            onClick={() => appendDigit(digit)}
            disabled={isBlocked}
            aria-label={fmt(pt.pin.digitAria, { digit })}
            className={keyClass}
          >
            {digit}
          </button>
        ))}
        <button
          type="button"
          onClick={removeDigit}
          disabled={isBlocked || pin.length === 0}
          aria-label={pt.pin.deleteAria}
          className={keyClass}
        >
          <Delete className="w-4 h-4" />
        </button>
        <button
          type="button"
          onClick={() => appendDigit("0")}
          disabled={isBlocked}
          aria-label={fmt(pt.pin.digitAria, { digit: 0 })}
          className={keyClass}
        >
          0
        </button>
        <button
          type="button"
          onClick={submit}
          disabled={isBlocked || pin.length < MIN_PIN_LENGTH}
          aria-label={pt.pin.submitAria}
          className={keyClass}
        >
          {busy ? (
            <span className="font-mono text-xs">...</span>
          ) : (
            <Check className="w-4 h-4" />
          )}
        </button>
      </div>
    </div>
  );
}
