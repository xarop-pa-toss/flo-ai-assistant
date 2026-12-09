import React from "react";

/**
 * A readable view of a JSON value.
 *
 * Tool details and, occasionally, model replies arrive as JSON. Printing that
 * blob is unreadable in a chat bubble, so objects become key/value rows and
 * arrays become bullets, both indented by depth. Nothing here builds HTML;
 * every value is a React text node.
 */

const MAX_ARRAY_ITEMS = 20;
const MAX_DEPTH = 3;

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/**
 * Returns the parsed document when the whole text is a JSON object or array.
 *
 * Requiring the braces and a successful parse keeps ordinary prose that
 * happens to start with `{` on the markdown path.
 */
export function parseJsonDocument(text: string): unknown {
  const trimmed = text.trim();
  if (trimmed.length < 2) {
    return undefined;
  }
  const first = trimmed[0];
  if (first !== "{" && first !== "[") {
    return undefined;
  }
  try {
    return JSON.parse(trimmed) as unknown;
  } catch {
    return undefined;
  }
}

function scalarClass(value: unknown): string {
  if (typeof value === "number" || typeof value === "boolean") {
    return "font-mono text-[11px] text-neutral-700";
  }
  return "text-neutral-900 break-words";
}

function JsonValue({
  value,
  depth,
}: {
  value: unknown;
  depth: number;
}): React.ReactElement {
  if (value === null) {
    return <span className="font-mono text-[11px] text-neutral-400">null</span>;
  }
  if (Array.isArray(value)) {
    if (value.length === 0) {
      return <span className="font-mono text-[11px] text-neutral-400">[]</span>;
    }
    if (depth >= MAX_DEPTH) {
      return (
        <span className="font-mono text-[11px] text-neutral-500">
          [{value.length} items]
        </span>
      );
    }
    const shown = value.slice(0, MAX_ARRAY_ITEMS);
    return (
      <ul className="flex flex-col gap-1 pl-3 border-l border-neutral-200">
        {shown.map((item, index) => (
          <li key={index} className="leading-snug">
            {typeof item === "object" && item !== null ? (
              <JsonValue value={item} depth={depth + 1} />
            ) : (
              <span className={scalarClass(item)}>{String(item)}</span>
            )}
          </li>
        ))}
        {value.length > shown.length && (
          <li className="font-mono text-[10px] text-neutral-400">
            +{value.length - shown.length}
          </li>
        )}
      </ul>
    );
  }
  if (isPlainObject(value)) {
    const entries = Object.entries(value);
    if (entries.length === 0) {
      return <span className="font-mono text-[11px] text-neutral-400">{"{}"}</span>;
    }
    if (depth >= MAX_DEPTH) {
      return (
        <span className="font-mono text-[11px] text-neutral-500">
          {"{" + entries.length + " fields}"}
        </span>
      );
    }
    return (
      <dl className="flex flex-col gap-1">
        {entries.map(([key, entryValue]) => (
          <div key={key} className="flex gap-2 leading-snug">
            <dt className="font-mono text-[10px] uppercase tracking-wide text-neutral-500 shrink-0 pt-[2px]">
              {key}
            </dt>
            <dd className="min-w-0 flex-1">
              {typeof entryValue === "object" && entryValue !== null ? (
                <JsonValue value={entryValue} depth={depth + 1} />
              ) : (
                <span className={scalarClass(entryValue)}>
                  {entryValue === undefined ? "—" : String(entryValue)}
                </span>
              )}
            </dd>
          </div>
        ))}
      </dl>
    );
  }
  return <span className={scalarClass(value)}>{String(value)}</span>;
}

/** Renders any JSON-compatible value readably. */
export function JsonView({ value }: { value: unknown }): React.ReactElement {
  return (
    <div className="text-[12px] text-neutral-900">
      <JsonValue value={value} depth={0} />
    </div>
  );
}
