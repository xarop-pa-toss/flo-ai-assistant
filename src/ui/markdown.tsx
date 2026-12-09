import React from "react";
import { JsonView, parseJsonDocument } from "./jsonView";

/**
 * Tiny, safe markdown subset renderer for assistant replies.
 *
 * Model output is untrusted: this module never builds HTML strings and never
 * uses `dangerouslySetInnerHTML`. Everything becomes React elements or text
 * nodes, so the browser escapes anything that looks like markup, and unknown
 * syntax stays literal text.
 */

type HeadingLevel = 1 | 2 | 3;

type Block =
  | { kind: "code"; text: string }
  | { kind: "heading"; level: HeadingLevel; text: string }
  | { kind: "list"; ordered: boolean; items: string[] }
  | { kind: "quote"; text: string }
  | { kind: "rule" }
  | { kind: "table"; header: string[]; rows: string[][] }
  | { kind: "paragraph"; text: string };

/** Splits a `| a | b |` row into trimmed cells, dropping the outer pipes. */
function tableCells(line: string): string[] {
  const trimmed = line.trim().replace(/^\|/, "").replace(/\|$/, "");
  return trimmed.split("|").map((cell) => cell.trim());
}

const FENCE = /^```(\w*)\s*$/;
const FENCE_CLOSE = /^```\s*$/;
const HEADING = /^(#{1,6})\s+(.*)$/;
const UNORDERED = /^\s*[-*]\s+(.*)$/;
const ORDERED = /^\s*\d+[.)]\s+(.*)$/;
const QUOTE = /^>\s?(.*)$/;
const RULE = /^\s*(?:-{3,}|\*{3,}|_{3,})\s*$/;
const TABLE_DIVIDER = /^\s*\|?\s*:?-{2,}:?\s*(?:\|\s*:?-{2,}:?\s*)*\|?\s*$/;
const INLINE = /`([^`]+)`|\*\*([^*]+)\*\*|\*([^*]+)\*/g;

function parseBlocks(source: string): Block[] {
  const lines = source.replace(/\r\n?/g, "\n").split("\n");
  const blocks: Block[] = [];
  let paragraph: string[] = [];

  const flush = () => {
    if (paragraph.length > 0) {
      blocks.push({ kind: "paragraph", text: paragraph.join(" ").trim() });
    }
    paragraph = [];
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];

    if (line.trim() === "") {
      flush();
      continue;
    }

    const fence = line.match(FENCE);
    if (fence) {
      flush();
      const body: string[] = [];
      for (i++; i < lines.length && !FENCE_CLOSE.test(lines[i]); i++) {
        body.push(lines[i]);
      }
      blocks.push({ kind: "code", text: body.join("\n") });
      continue;
    }

    if (RULE.test(line)) {
      flush();
      blocks.push({ kind: "rule" });
      continue;
    }

    const heading = line.match(HEADING);
    if (heading) {
      flush();
      // Levels 4-6 exist in model output but read as small headings here.
      const level = Math.min(heading[1].length, 3) as HeadingLevel;
      blocks.push({ kind: "heading", level, text: heading[2].trim() });
      continue;
    }

    const quote = line.match(QUOTE);
    if (quote) {
      flush();
      const parts: string[] = [quote[1]];
      for (; i + 1 < lines.length; i++) {
        const next = lines[i + 1].match(QUOTE);
        if (!next) break;
        parts.push(next[1]);
      }
      i--;
      blocks.push({ kind: "quote", text: parts.join(" ").trim() });
      continue;
    }

    // A table needs a header row and a divider; anything else stays prose.
    if (line.includes("|") && i + 1 < lines.length && TABLE_DIVIDER.test(lines[i + 1])) {
      flush();
      const header = tableCells(line);
      const rows: string[][] = [];
      for (i += 2; i < lines.length; i++) {
        if (lines[i].trim() === "" || !lines[i].includes("|")) break;
        rows.push(tableCells(lines[i]));
      }
      i--;
      blocks.push({ kind: "table", header, rows });
      continue;
    }

    const unordered = line.match(UNORDERED);
    const ordered = unordered ? null : line.match(ORDERED);
    if (unordered || ordered) {
      flush();
      const pattern = unordered ? UNORDERED : ORDERED;
      const items: string[] = [];
      for (; i < lines.length; i++) {
        const item = lines[i].match(pattern);
        if (!item) break;
        items.push(item[1]);
      }
      i--;
      blocks.push({ kind: "list", ordered: !unordered, items });
      continue;
    }

    paragraph.push(line.trim());
  }

  flush();
  return blocks;
}

function renderInline(text: string, keyPrefix: string): React.ReactNode[] {
  const nodes: React.ReactNode[] = [];
  const pattern = new RegExp(INLINE.source, "g");
  let last = 0;
  let match: RegExpExecArray | null;

  while ((match = pattern.exec(text)) !== null) {
    if (match.index > last) nodes.push(text.slice(last, match.index));
    const key = `${keyPrefix}-${match.index}`;
    const code = "border border-neutral-300 bg-neutral-50 px-1 py-0.5 font-mono text-[0.9em]";
    if (match[1] !== undefined) {
      nodes.push(<code key={key} className={code}>{match[1]}</code>);
    } else if (match[2] !== undefined) {
      nodes.push(<strong key={key} className="font-semibold">{match[2]}</strong>);
    } else {
      nodes.push(<em key={key}>{match[3]}</em>);
    }
    last = match.index + match[0].length;
  }

  if (last < text.length) nodes.push(text.slice(last));
  return nodes;
}

const SPACING = "mb-2 last:mb-0";
const HEADINGS: Record<HeadingLevel, string> = {
  1: `${SPACING} text-sm font-semibold leading-snug underline decoration-1`,
  2: `${SPACING} text-sm font-semibold leading-snug`,
  3: `${SPACING} text-xs font-semibold leading-snug text-neutral-700`,
};

/** Renders the supported markdown subset as React nodes. */
export function renderRichText(text: string): React.ReactNode {
  // A reply that is a JSON document is readable as a tree, not as braces.
  const document = parseJsonDocument(text);
  if (document !== undefined && typeof document === "object") {
    return <JsonView value={document} />;
  }
  return parseBlocks(text).map((block, index) => {
    const key = `block-${index}`;

    if (block.kind === "code") {
      const cls = `${SPACING} overflow-x-auto border border-neutral-900 bg-neutral-50 p-2 font-mono text-xs`;
      return (
        <pre key={key} className={cls}>
          <code className="whitespace-pre">{block.text}</code>
        </pre>
      );
    }

    if (block.kind === "heading") {
      const Tag = `h${block.level}` as "h1" | "h2" | "h3";
      return <Tag key={key} className={HEADINGS[block.level]}>{renderInline(block.text, key)}</Tag>;
    }

    if (block.kind === "rule") {
      return <hr key={key} className={`${SPACING} border-neutral-200`} />;
    }

    if (block.kind === "quote") {
      return (
        <blockquote
          key={key}
          className={`${SPACING} border-l-2 border-neutral-300 pl-3 text-neutral-700`}
        >
          {renderInline(block.text, key)}
        </blockquote>
      );
    }

    if (block.kind === "table") {
      const cell = "border-b border-neutral-200 px-2 py-1 text-left align-top";
      return (
        <div key={key} className={`${SPACING} overflow-x-auto`}>
          <table className="w-full border-collapse text-[11px]">
            <thead>
              <tr>
                {block.header.map((heading, cellIndex) => (
                  <th
                    key={`${key}-h-${cellIndex}`}
                    className={`${cell} font-mono uppercase tracking-wide text-neutral-500`}
                  >
                    {renderInline(heading, `${key}-h-${cellIndex}`)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {block.rows.map((row, rowIndex) => (
                <tr key={`${key}-r-${rowIndex}`}>
                  {block.header.map((_, cellIndex) => (
                    <td key={`${key}-c-${rowIndex}-${cellIndex}`} className={cell}>
                      {renderInline(row[cellIndex] ?? "", `${key}-c-${rowIndex}-${cellIndex}`)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      );
    }

    if (block.kind === "list") {
      const Tag = block.ordered ? "ol" : "ul";
      const bullet = block.ordered ? "list-decimal" : "list-disc";
      return (
        <Tag key={key} className={`${SPACING} pl-4 leading-snug ${bullet}`}>
          {block.items.map((item, itemIndex) => (
            <li key={`${key}-${itemIndex}`}>{renderInline(item, `${key}-${itemIndex}`)}</li>
          ))}
        </Tag>
      );
    }

    return <p key={key} className={`${SPACING} break-words`}>{renderInline(block.text, key)}</p>;
  });
}
