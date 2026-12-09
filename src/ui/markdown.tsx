import React from "react";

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
  | { kind: "paragraph"; text: string };

const FENCE = /^```(\w*)\s*$/;
const FENCE_CLOSE = /^```\s*$/;
const HEADING = /^(#{1,3})\s+(.*)$/;
const UNORDERED = /^\s*[-*]\s+(.*)$/;
const ORDERED = /^\s*\d+[.)]\s+(.*)$/;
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

    const heading = line.match(HEADING);
    if (heading) {
      flush();
      const level = heading[1].length as HeadingLevel;
      blocks.push({ kind: "heading", level, text: heading[2].trim() });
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
