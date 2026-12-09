import React, { useEffect, useId, useRef, useState } from "react";
import { pt } from "../ui/strings";
import { topControlItems, type TopControlId } from "../ui/topControls";

interface TopControlsMenuProps {
  isGuest: boolean;
  isOwner: boolean;
  /** The drawer currently occupying the slot, if any; shown as selected. */
  active: TopControlId | null;
  onSelect: (id: TopControlId) => void;
}

/**
 * The single top-bar entry point. It keeps the same small mono caption as the
 * buttons it replaced, and only lists the actions this user may perform.
 */
export function TopControlsMenu({
  isGuest,
  isOwner,
  active,
  onSelect,
}: TopControlsMenuProps) {
  const [open, setOpen] = useState(false);
  const containerRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuId = useId();
  const items = topControlItems({ isGuest, isOwner });

  const closeMenu = (returnFocus: boolean) => {
    setOpen(false);
    if (returnFocus) {
      triggerRef.current?.focus();
    }
  };

  // A click anywhere outside the control dismisses the menu without moving
  // focus; the trigger keeps its own focus ring.
  useEffect(() => {
    if (!open) {
      return;
    }
    const handlePointerDown = (event: PointerEvent) => {
      const node = containerRef.current;
      if (node && event.target instanceof Node && !node.contains(event.target)) {
        setOpen(false);
      }
    };
    document.addEventListener("pointerdown", handlePointerDown);
    return () => document.removeEventListener("pointerdown", handlePointerDown);
  }, [open]);

  // Opening with the keyboard (or the mouse) lands on the first entry so Tab
  // and Enter work immediately.
  useEffect(() => {
    if (!open) {
      return;
    }
    const first = containerRef.current?.querySelector<HTMLButtonElement>(
      '[role="menuitem"]'
    );
    first?.focus();
  }, [open]);

  const handleKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape" && open) {
      event.stopPropagation();
      closeMenu(true);
    }
  };

  // Tabbing past the last entry leaves the menu; dismiss it so it cannot stay
  // painted over the stage with no focus inside.
  const handleBlur = (event: React.FocusEvent<HTMLDivElement>) => {
    const next = event.relatedTarget;
    if (!next || !event.currentTarget.contains(next as Node)) {
      setOpen(false);
    }
  };

  return (
    <div
      ref={containerRef}
      className="relative"
      onKeyDown={handleKeyDown}
      onBlur={handleBlur}
    >
      <button
        ref={triggerRef}
        type="button"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-controls={open ? menuId : undefined}
        aria-label={pt.controls.menuAria}
        onClick={() => setOpen((prev) => !prev)}
        className={`font-mono text-[11px] text-neutral-900 px-2 py-1 cursor-pointer ${
          open ? "bg-neutral-100" : "hover:bg-neutral-100"
        }`}
      >
        {pt.controls.menu}
      </button>
      {open && (
        <div
          id={menuId}
          role="menu"
          aria-label={pt.controls.menuAria}
          className="absolute right-0 top-full mt-1 z-50 min-w-[9rem] flex flex-col border border-neutral-900 bg-white"
        >
          {items.map((item) => {
            const selected = active === item.id;
            return (
              <button
                key={item.id}
                type="button"
                role="menuitem"
                aria-label={pt.controls[item.ariaKey]}
                aria-current={selected ? "true" : undefined}
                onClick={() => {
                  setOpen(false);
                  onSelect(item.id);
                }}
                className={`text-left font-mono text-[11px] text-neutral-900 px-2 py-1 cursor-pointer ${
                  selected ? "bg-neutral-100" : "hover:bg-neutral-100"
                }`}
              >
                {pt.controls[item.labelKey]}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
