import { describe, expect, it } from "vitest";

import {
  OUTPUT_DEVICE_STORAGE_KEY,
  SYSTEM_OUTPUT_DEVICE_ID,
  applyOutputDevice,
  outputOptionLabel,
  readStoredOutputDevice,
  toOutputOptions,
  writeStoredOutputDevice,
} from "./outputDevice";

function fakeStorage(initial: Record<string, string> = {}) {
  const values = { ...initial };
  return {
    getItem: (key: string) => values[key] ?? null,
    setItem: (key: string, value: string) => {
      values[key] = value;
    },
    values,
  };
}

describe("toOutputOptions", () => {
  it("keeps audio outputs only, in order, without duplicates", () => {
    const options = toOutputOptions([
      { deviceId: "default", kind: "audioinput", label: "Mic" },
      { deviceId: "a", kind: "audiooutput", label: "Colunas" },
      { deviceId: "a", kind: "audiooutput", label: "Colunas" },
      { deviceId: "", kind: "audiooutput", label: "Default" },
      { deviceId: "b", kind: "audiooutput", label: "" },
    ]);
    expect(options).toEqual([
      { id: "a", label: "Colunas" },
      { id: "b", label: "" },
    ]);
  });
});

describe("outputOptionLabel", () => {
  it("falls back to a numbered name while labels are hidden", () => {
    expect(outputOptionLabel({ id: "b", label: "" }, 1)).toBe("Saída 2");
    expect(outputOptionLabel({ id: "b", label: "Fones" }, 1)).toBe("Fones");
  });
});

describe("stored output device", () => {
  it("round-trips a choice and defaults to the system output", () => {
    const storage = fakeStorage();
    expect(readStoredOutputDevice(storage)).toBe(SYSTEM_OUTPUT_DEVICE_ID);
    writeStoredOutputDevice("speaker-1", storage);
    expect(storage.values[OUTPUT_DEVICE_STORAGE_KEY]).toBe("speaker-1");
    expect(readStoredOutputDevice(storage)).toBe("speaker-1");
  });

  it("survives a storage that throws", () => {
    const hostile = {
      getItem: () => {
        throw new Error("denied");
      },
      setItem: () => {
        throw new Error("denied");
      },
    };
    expect(readStoredOutputDevice(hostile)).toBe(SYSTEM_OUTPUT_DEVICE_ID);
    expect(() => writeStoredOutputDevice("x", hostile)).not.toThrow();
  });
});

describe("applyOutputDevice", () => {
  it("reports refusal instead of throwing", async () => {
    const calls: string[] = [];
    const sink = {
      setSinkId: async (id: string) => {
        calls.push(id);
      },
    };
    await expect(applyOutputDevice(sink, "a")).resolves.toBe(true);
    expect(calls).toEqual(["a"]);

    const refusing = {
      setSinkId: async () => {
        throw new Error("NotFoundError");
      },
    };
    await expect(applyOutputDevice(refusing, "gone")).resolves.toBe(false);
  });

  it("does nothing for a sink or browser without setSinkId", async () => {
    await expect(applyOutputDevice(null, "a")).resolves.toBe(false);
    await expect(applyOutputDevice({}, "a")).resolves.toBe(false);
  });
});
