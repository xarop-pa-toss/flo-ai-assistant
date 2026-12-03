import React, { useEffect, useMemo, useState } from "react";
import { ToolResult } from "../types";
import { fmt, pt } from "../ui/strings";

export interface ToolDetailProps {
  result: ToolResult;
}

/** Number of pretty-printed lines shown before the [ more ] toggle appears. */
const COLLAPSED_LINES = 12;

function asRecord(value: unknown): Record<string, unknown> | null {
  return typeof value === "object" && value !== null
    ? (value as Record<string, unknown>)
    : null;
}

function readImage(
  detail: unknown
): { mimeType: string; dataBase64: string } | null {
  const record = asRecord(detail);
  if (!record) {
    return null;
  }
  const mimeType = record.mimeType;
  const dataBase64 = record.dataBase64;
  if (
    typeof mimeType === "string" &&
    mimeType.startsWith("image/") &&
    typeof dataBase64 === "string" &&
    dataBase64.length > 0
  ) {
    return { mimeType, dataBase64 };
  }
  return null;
}

function formatDetail(detail: unknown): string {
  if (detail === undefined || detail === null) {
    return "";
  }
  if (typeof detail === "string") {
    return detail;
  }
  try {
    return JSON.stringify(detail, null, 2) ?? "";
  } catch {
    return String(detail);
  }
}

/**
 * One tool result in the monochrome transcript. Success and failure share the
 * same ink; only the ×/— prefix and the wording tell them apart.
 */
export function ToolDetail({ result }: ToolDetailProps) {
  const [expanded, setExpanded] = useState(false);

  // A new request id is a new entry; never inherit the previous expand state.
  useEffect(() => {
    setExpanded(false);
  }, [result.requestId]);

  const image = useMemo(() => readImage(result.detail), [result.detail]);
  const detailText = useMemo(
    () => (image ? "" : formatDetail(result.detail)),
    [image, result.detail]
  );
  const lines = useMemo(() => detailText.split("\n"), [detailText]);
  const isLong = lines.length > COLLAPSED_LINES;
  const visibleText =
    isLong && !expanded
      ? lines.slice(0, COLLAPSED_LINES).join("\n")
      : detailText;

  const isError = Boolean(result.error);
  const toolName = result.tool.trim() || pt.common.toolFallback;

  return (
    <article
      className="w-full select-text"
      aria-label={fmt(pt.tool.resultAria, { tool: toolName })}
    >
      <div className="flex items-center gap-1.5 font-mono text-[10px] uppercase tracking-wide text-neutral-500">
        <span aria-hidden="true">{isError ? "×" : "—"}</span>
        <span className="truncate">{toolName}</span>
      </div>

      <p className="mt-1 text-sm leading-relaxed text-neutral-900 break-words">
        {result.spoken.trim() ||
          (isError ? pt.tool.incomplete : pt.tool.done)}
      </p>

      {result.error && (
        <div
          role="alert"
          className="mt-2 border border-neutral-950 bg-white p-3 font-mono text-xs text-neutral-950"
        >
          <p className="leading-snug break-words">
            <span aria-hidden="true">× </span>
            {result.error.message}
          </p>
          <p className="mt-1 text-[10px] text-neutral-600 break-words">
            {[
              result.error.code
                ? `${pt.common.codeLabel}: ${result.error.code}`
                : null,
              `${pt.common.requestLabel}: ${result.requestId || "—"}`,
            ]
              .filter(Boolean)
              .join(" · ")}
          </p>
        </div>
      )}

      {image && (
        <figure className="mt-2 border border-neutral-900 bg-white p-1">
          <img
            src={`data:${image.mimeType};base64,${image.dataBase64}`}
            alt={fmt(pt.tool.imageAlt, { tool: toolName })}
            className="block w-full h-auto grayscale contrast-125"
            referrerPolicy="no-referrer"
          />
        </figure>
      )}

      {detailText.trim().length > 0 && (
        <div className="mt-2 border border-neutral-900 bg-white">
          <pre className="overflow-x-auto p-3 font-mono text-[11px] leading-relaxed text-neutral-900 whitespace-pre-wrap break-words">
            {visibleText}
          </pre>
          {isLong && (
            <div className="px-3 pb-2">
              <button
                type="button"
                onClick={() => setExpanded((prev) => !prev)}
                className="font-mono text-[10px] text-neutral-600 underline hover:text-neutral-950 cursor-pointer"
                aria-expanded={expanded}
              >
                {expanded ? pt.tool.less : pt.tool.more}
              </button>
            </div>
          )}
        </div>
      )}
    </article>
  );
}
