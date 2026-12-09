import React, { useCallback, useEffect, useState } from "react";
import { X } from "lucide-react";
import { pt } from "../ui/strings";
import {
  OutputDeviceOption,
  SYSTEM_OUTPUT_DEVICE_ID,
  outputOptionLabel,
  supportsOutputSelection,
  toOutputOptions,
} from "../audio/outputDevice";

export interface SoundPanelProps {
  open: boolean;
  onClose: () => void;
  /** The output this browser is using; the empty id is the system default. */
  deviceId: string;
  onSelect: (deviceId: string) => void;
}

/**
 * Where this tab's sound goes. The choice belongs to the device that is
 * playing, not to the household account, so it lives here instead of the
 * owner settings and is stored in this browser only.
 */
export function SoundPanel({ open, onClose, deviceId, onSelect }: SoundPanelProps) {
  const supported = supportsOutputSelection();
  const [devices, setDevices] = useState<OutputDeviceOption[]>([]);
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);

  const refresh = useCallback(() => {
    const media = typeof navigator === "undefined" ? undefined : navigator.mediaDevices;
    if (!media || typeof media.enumerateDevices !== "function") {
      setFailure(pt.sound.unavailable);
      return;
    }
    setLoading(true);
    setFailure(null);
    void media
      .enumerateDevices()
      .then((list) => {
        setDevices(toOutputOptions(list));
      })
      .catch(() => {
        setFailure(pt.sound.unavailable);
      })
      .finally(() => {
        setLoading(false);
      });
  }, []);

  // Devices come and go while the panel is open: a headset paired mid-chat is
  // exactly when the household looks for this list.
  useEffect(() => {
    if (!open) {
      return;
    }
    refresh();
    const media = typeof navigator === "undefined" ? undefined : navigator.mediaDevices;
    if (!media || typeof media.addEventListener !== "function") {
      return;
    }
    media.addEventListener("devicechange", refresh);
    return () => media.removeEventListener("devicechange", refresh);
  }, [open, refresh]);

  if (!open) {
    return null;
  }

  return (
    <aside
      className="fixed inset-y-0 right-0 z-30 w-full sm:w-96 bg-white border-l-2 border-neutral-950 flex flex-col"
      aria-label={pt.sound.aria}
    >
      <div className="px-5 py-4 border-b border-neutral-200 flex items-center justify-between">
        <span className="font-sans text-sm font-semibold text-neutral-950">
          {pt.sound.title}
        </span>
        <button
          onClick={onClose}
          className="min-h-[40px] min-w-[40px] flex items-center justify-center rounded-full hover:bg-neutral-100 text-neutral-700 cursor-pointer"
          aria-label={pt.sound.closeAria}
        >
          <X size={18} />
        </button>
      </div>

      <div className="flex-1 overflow-y-auto px-5 py-4 flex flex-col gap-3">
        {!supported ? (
          <p className="font-mono text-[11px] text-neutral-700 leading-relaxed">
            {pt.sound.unsupported}
          </p>
        ) : (
          <>
            <label
              className="font-mono text-[10px] uppercase tracking-wide text-neutral-500"
              htmlFor="flo-output-device"
            >
              {pt.sound.deviceLabel}
            </label>
            <select
              id="flo-output-device"
              className="w-full min-h-[36px] px-2 py-1 border border-black/20 bg-white font-mono text-[11px] text-neutral-900 cursor-pointer focus:outline-none focus:border-neutral-950"
              value={deviceId}
              onChange={(event) => onSelect(event.target.value)}
            >
              <option value={SYSTEM_OUTPUT_DEVICE_ID}>{pt.sound.systemDefault}</option>
              {devices.map((device, index) => (
                <option key={device.id} value={device.id}>
                  {outputOptionLabel(device, index)}
                </option>
              ))}
            </select>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={refresh}
                disabled={loading}
                className="font-mono text-[11px] px-2 py-1 border border-black/20 bg-white text-neutral-900 hover:bg-neutral-50 cursor-pointer disabled:opacity-50"
              >
                {loading ? pt.sound.refreshing : pt.sound.refresh}
              </button>
            </div>
            {failure && (
              <p className="font-mono text-[11px] text-neutral-700 leading-relaxed">
                {failure}
              </p>
            )}
            <p className="font-mono text-[11px] text-neutral-500 leading-relaxed">
              {pt.sound.hint}
            </p>
          </>
        )}
      </div>
    </aside>
  );
}
