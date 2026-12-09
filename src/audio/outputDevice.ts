/**
 * Output-device selection is a browser capability, not a Flo decision: the
 * household picks where this tab's sound lands, and the choice stays in this
 * browser. Only Chromium exposes `setSinkId`, so every helper here degrades to
 * "system default" instead of failing.
 */

export const OUTPUT_DEVICE_STORAGE_KEY = "flo.outputDeviceId";

/** The empty id is the system default in the Media Capture Devices spec. */
export const SYSTEM_OUTPUT_DEVICE_ID = "";

/** One selectable output, as the settings drawer shows it. */
export interface OutputDeviceOption {
  id: string;
  label: string;
}

/**
 * Anything that can be pointed at an output device. Typed loosely because the
 * DOM lib does not always declare `AudioContext.setSinkId`, while Chromium
 * implements it; the runtime check below is the real contract.
 */
export interface OutputSink {
  setSinkId?: (id: string) => Promise<unknown>;
}

type StorageLike = Pick<Storage, "getItem" | "setItem">;

function safeLocalStorage(): StorageLike | null {
  try {
    return typeof window === "undefined" ? null : window.localStorage;
  } catch {
    return null;
  }
}

/** True when this browser can route a media element to a chosen output. */
export function supportsOutputSelection(): boolean {
  if (typeof HTMLMediaElement === "undefined") {
    return false;
  }
  return "setSinkId" in HTMLMediaElement.prototype;
}

/** The stored device id, or the system default when nothing usable is stored. */
export function readStoredOutputDevice(
  storage: StorageLike | null = safeLocalStorage()
): string {
  if (!storage) {
    return SYSTEM_OUTPUT_DEVICE_ID;
  }
  try {
    const raw = storage.getItem(OUTPUT_DEVICE_STORAGE_KEY);
    return typeof raw === "string" ? raw.trim() : SYSTEM_OUTPUT_DEVICE_ID;
  } catch {
    return SYSTEM_OUTPUT_DEVICE_ID;
  }
}

/** Remember the choice; a failed write only costs the preference. */
export function writeStoredOutputDevice(
  id: string,
  storage: StorageLike | null = safeLocalStorage()
): void {
  if (!storage) {
    return;
  }
  try {
    storage.setItem(OUTPUT_DEVICE_STORAGE_KEY, id);
  } catch {
    // Private mode or a full quota: the pick still applies for this session.
  }
}

/**
 * Audio outputs only, without duplicates. Chrome repeats the default device
 * under the empty id, which the drawer already offers as "system default".
 */
export function toOutputOptions(
  devices: ReadonlyArray<{ deviceId: string; kind: string; label: string }>
): OutputDeviceOption[] {
  const seen = new Set<string>();
  const options: OutputDeviceOption[] = [];
  for (const device of devices) {
    if (device.kind !== "audiooutput") {
      continue;
    }
    const id = device.deviceId.trim();
    if (!id || seen.has(id)) {
      continue;
    }
    seen.add(id);
    options.push({ id, label: device.label.trim() });
  }
  return options;
}

/**
 * A label the household can recognise. Browsers hide labels until the page has
 * been granted microphone or speaker permission, so a numbered fallback is the
 * normal case, not an error.
 */
export function outputOptionLabel(
  option: OutputDeviceOption,
  index: number
): string {
  return option.label || `Saída ${index + 1}`;
}

/**
 * Point a sink at `deviceId`. Returns false when the browser refused, which is
 * also what happens for an id that has since been unplugged; the caller keeps
 * playing on the previous output rather than silencing the room.
 */
export async function applyOutputDevice(
  sink: unknown,
  deviceId: string
): Promise<boolean> {
  const candidate = sink as OutputSink | null | undefined;
  if (!candidate || typeof candidate.setSinkId !== "function") {
    return false;
  }
  try {
    await candidate.setSinkId(deviceId);
    return true;
  } catch {
    return false;
  }
}
