import React, { useEffect, useMemo, useRef, useState } from "react";
import { ToolResult } from "../types";
import {
  MusicListItem,
  readMusicList,
  readMusicNowPlaying,
  readSoulbeetSummary,
} from "../music/detail";
import { SessionExpiredError } from "../auth/session";
import { JsonView } from "../ui/jsonView";
import { fmt, pt } from "../ui/strings";

export interface ToolDetailProps {
  result: ToolResult;
  /** Ids the household currently has in its music favourites. */
  favouriteIds?: ReadonlySet<string>;
  /** Play a source through the shared chat handler. */
  onPlay?: (sourceId: string) => Promise<void>;
  /**
   * Add or remove a favourite. `favourite` is the row's state before the
   * click; the promise rejects so the row can revert.
   */
  onToggleFavourite?: (
    source: MusicListItem,
    favourite: boolean
  ) => Promise<void>;
  /** The session expired mid-action; let App show the lock screen. */
  onSessionExpired?: () => void;
}

/** Number of pretty-printed lines shown before the [ more ] toggle appears. */
const COLLAPSED_LINES = 12;
/** Rows a music list shows before its own [ mais ] toggle appears. */
const COLLAPSED_ROWS = 6;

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

/** Text detail keeps its line-collapse behaviour; anything structured gets a
 *  readable tree instead of a JSON blob. */
function readDetailText(detail: unknown): string {
  if (typeof detail === "string") {
    return detail;
  }
  if (detail === undefined || detail === null) {
    return "";
  }
  // A non-string scalar (a number, a boolean) still reads fine as text.
  return typeof detail === "object" ? "" : String(detail);
}

interface MusicRowsProps {
  items: MusicListItem[];
  mode: "search" | "favourites";
  favouriteIds: ReadonlySet<string>;
  hiddenIds: ReadonlySet<string>;
  pendingPlayId: string | null;
  pendingFavouriteId: string | null;
  onPlay: (item: MusicListItem) => void;
  onFavourite: (item: MusicListItem, favourite: boolean) => void;
  expanded: boolean;
  onToggleExpanded: () => void;
}

/**
 * Compact mono rows: a label, a dim `genre · mood` line, and two bracket
 * actions. The row is not a button on its own — the actions are real buttons,
 * so a keyboard user lands on the channel they mean.
 */
function MusicRows({
  items,
  mode,
  favouriteIds,
  hiddenIds,
  pendingPlayId,
  pendingFavouriteId,
  onPlay,
  onFavourite,
  expanded,
  onToggleExpanded,
}: MusicRowsProps) {
  const rows = items.filter((item) => !hiddenIds.has(item.id));
  const isLong = rows.length > COLLAPSED_ROWS;
  const visible = isLong && !expanded ? rows.slice(0, COLLAPSED_ROWS) : rows;
  // One action at a time: a second click cannot slip past a pending POST.
  const playBusy = pendingPlayId !== null;
  const favouriteBusy = pendingFavouriteId !== null;

  if (rows.length === 0) {
    return null;
  }

  return (
    <div className="mt-2 border border-neutral-900 bg-white">
      <ul aria-label={pt.music.listAria} className="divide-y divide-neutral-200">
        {visible.map((item) => {
          const favourite =
            mode === "favourites" ? true : favouriteIds.has(item.id);
          const isPlayPending = pendingPlayId === item.id;
          const isFavouritePending = pendingFavouriteId === item.id;
          const meta = [item.genre, item.mood].filter(Boolean).join(" · ");
          const why = item.why;
          return (
            <li key={item.id} className="px-3 py-2">
              <span className="block font-mono text-[11px] leading-snug text-neutral-900 break-words">
                {item.label}
              </span>
              {meta && (
                <span className="mt-0.5 block font-mono text-[10px] leading-snug text-neutral-500 break-words">
                  {meta}
                </span>
              )}
              {why && (
                <span className="mt-0.5 block font-mono text-[10px] leading-snug text-neutral-500 break-words">
                  {why}
                </span>
              )}
              <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1">
                <button
                  type="button"
                  onClick={() => onPlay(item)}
                  disabled={playBusy || isFavouritePending}
                  aria-label={fmt(pt.music.listenAria, { label: item.label })}
                  aria-busy={isPlayPending}
                  className="font-mono text-[10px] text-neutral-700 underline decoration-neutral-400 hover:text-neutral-950 disabled:text-neutral-400 disabled:no-underline cursor-pointer disabled:cursor-default"
                >
                  {isPlayPending ? pt.music.requesting : pt.music.listen}
                </button>
                <button
                  type="button"
                  onClick={() => onFavourite(item, favourite)}
                  disabled={favouriteBusy || playBusy}
                  aria-label={fmt(
                    favourite
                      ? pt.music.removeAria
                      : pt.music.favouriteAria,
                    { label: item.label }
                  )}
                  aria-busy={isFavouritePending}
                  className="font-mono text-[10px] text-neutral-700 underline decoration-neutral-400 hover:text-neutral-950 disabled:text-neutral-400 disabled:no-underline cursor-pointer disabled:cursor-default"
                >
                  {favourite ? pt.music.remove : pt.music.favourite}
                </button>
              </div>
            </li>
          );
        })}
      </ul>
      {isLong && (
        <div className="px-3 pb-2">
          <button
            type="button"
            onClick={onToggleExpanded}
            className="font-mono text-[10px] text-neutral-600 underline hover:text-neutral-950 cursor-pointer"
            aria-expanded={expanded}
          >
            {expanded ? pt.tool.less : pt.tool.more}
          </button>
        </div>
      )}
    </div>
  );
}

/**
 * One tool result in the monochrome transcript. Success and failure share the
 * same ink; only the ×/— prefix and the wording tell them apart.
 */
export function ToolDetail({
  result,
  favouriteIds,
  onPlay,
  onToggleFavourite,
  onSessionExpired,
}: ToolDetailProps) {
  const [expanded, setExpanded] = useState(false);
  const [listExpanded, setListExpanded] = useState(false);
  const [pendingPlayId, setPendingPlayId] = useState<string | null>(null);
  const [pendingFavouriteId, setPendingFavouriteId] = useState<string | null>(
    null
  );
  const [hiddenIds, setHiddenIds] = useState<Set<string>>(() => new Set());
  const [notice, setNotice] = useState("");
  /** Synchronous latches: state updates cannot stop a same-tick double click. */
  const playInFlightRef = useRef(false);
  const favouriteInFlightRef = useRef<string | null>(null);

  // A new request id is a new entry; never inherit the previous action state.
  useEffect(() => {
    setExpanded(false);
    setListExpanded(false);
    setPendingPlayId(null);
    setPendingFavouriteId(null);
    setHiddenIds(new Set());
    setNotice("");
    playInFlightRef.current = false;
    favouriteInFlightRef.current = null;
  }, [result.requestId]);

  const image = useMemo(() => readImage(result.detail), [result.detail]);
  const structuredDetail = useMemo(
    () =>
      image === null &&
      result.detail !== null &&
      typeof result.detail === "object"
        ? result.detail
        : null,
    [image, result.detail]
  );
  const detailText = useMemo(
    () => (image ? "" : readDetailText(result.detail)),
    [image, result.detail]
  );
  const lines = useMemo(() => detailText.split("\n"), [detailText]);
  const isLong = lines.length > COLLAPSED_LINES;
  const visibleText =
    isLong && !expanded
      ? lines.slice(0, COLLAPSED_LINES).join("\n")
      : detailText;

  const findItems = useMemo(
    () =>
      result.tool === "music.find"
        ? readMusicList(result.detail, "results")
        : null,
    [result.tool, result.detail]
  );
  const favouriteItems = useMemo(
    () =>
      result.tool === "music.favourites"
        ? readMusicList(result.detail, "favourites")
        : null,
    [result.tool, result.detail]
  );
  const alternativeItems = useMemo(
    () =>
      result.tool === "music.play"
        ? readMusicList(result.detail, "alternatives")
        : null,
    [result.tool, result.detail]
  );
  const nowPlaying = useMemo(
    () =>
      result.tool === "music.now_playing"
        ? readMusicNowPlaying(result.detail)
        : null,
    [result.tool, result.detail]
  );
  const soulbeetRows = useMemo(
    () => readSoulbeetSummary(result.tool, result.detail),
    [result.tool, result.detail]
  );
  const hasStructured =
    findItems !== null ||
    favouriteItems !== null ||
    alternativeItems !== null ||
    nowPlaying !== null ||
    soulbeetRows !== null ||
    result.tool.startsWith("music.");

  const handlePlay = (item: MusicListItem) => {
    if (!onPlay || playInFlightRef.current) {
      return;
    }
    playInFlightRef.current = true;
    setPendingPlayId(item.id);
    setNotice("");
    void onPlay(item.id)
      .catch((err: unknown) => {
        if (err instanceof SessionExpiredError) {
          onSessionExpired?.();
          return;
        }
        setNotice(pt.music.error);
      })
      .finally(() => {
        playInFlightRef.current = false;
        setPendingPlayId(null);
      });
  };

  const handleFavourite = (item: MusicListItem, favourite: boolean) => {
    if (!onToggleFavourite || favouriteInFlightRef.current !== null) {
      return;
    }
    favouriteInFlightRef.current = item.id;
    setPendingFavouriteId(item.id);
    setNotice("");
    // Removing from the favourites list hides the row immediately; an error
    // restores it below.
    const hideRow = favourite && result.tool === "music.favourites";
    if (hideRow) {
      setHiddenIds((prev) => new Set(prev).add(item.id));
    }
    void onToggleFavourite(item, favourite)
      .catch(() => {
        if (hideRow) {
          setHiddenIds((prev) => {
            const next = new Set(prev);
            next.delete(item.id);
            return next;
          });
        }
        setNotice(pt.music.favouriteFailed);
      })
      .finally(() => {
        favouriteInFlightRef.current = null;
        setPendingFavouriteId(null);
      });
  };

  const isError = Boolean(result.error);
  const toolName = result.tool.trim() || pt.common.toolFallback;
  const safeFavouriteIds = favouriteIds ?? EMPTY_IDS;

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

      {findItems && findItems.length > 0 && (
        <MusicRows
          items={findItems}
          mode="search"
          favouriteIds={safeFavouriteIds}
          hiddenIds={hiddenIds}
          pendingPlayId={pendingPlayId}
          pendingFavouriteId={pendingFavouriteId}
          onPlay={handlePlay}
          onFavourite={handleFavourite}
          expanded={listExpanded}
          onToggleExpanded={() => setListExpanded((prev) => !prev)}
        />
      )}

      {favouriteItems && favouriteItems.length > 0 && (
        <MusicRows
          items={favouriteItems}
          mode="favourites"
          favouriteIds={safeFavouriteIds}
          hiddenIds={hiddenIds}
          pendingPlayId={pendingPlayId}
          pendingFavouriteId={pendingFavouriteId}
          onPlay={handlePlay}
          onFavourite={handleFavourite}
          expanded={listExpanded}
          onToggleExpanded={() => setListExpanded((prev) => !prev)}
        />
      )}

      {alternativeItems && alternativeItems.length > 0 && (
        <MusicRows
          items={alternativeItems}
          mode="search"
          favouriteIds={safeFavouriteIds}
          hiddenIds={hiddenIds}
          pendingPlayId={pendingPlayId}
          pendingFavouriteId={pendingFavouriteId}
          onPlay={handlePlay}
          onFavourite={handleFavourite}
          expanded={listExpanded}
          onToggleExpanded={() => setListExpanded((prev) => !prev)}
        />
      )}

      {nowPlaying &&
        (nowPlaying.unsupported ||
          nowPlaying.now !== null ||
          nowPlaying.recent.length > 0) && (
        <div className="mt-2 border border-neutral-900 bg-white p-3">
          {nowPlaying.unsupported ? (
            <p className="font-mono text-[11px] leading-snug text-neutral-600">
              {pt.music.nowPlayingUnsupported}
            </p>
          ) : (
            <>
              {nowPlaying.now && (
                <p className="font-mono text-[11px] leading-snug text-neutral-900 break-words">
                  {nowPlaying.now.artist
                    ? fmt(pt.music.nowPlaying, {
                        artist: nowPlaying.now.artist,
                        title: nowPlaying.now.title,
                      })
                    : fmt(pt.music.nowPlayingTitle, {
                        title: nowPlaying.now.title,
                      })}
                </p>
              )}
              {nowPlaying.recent.length > 0 && (
                <ul
                  aria-label={pt.music.recentAria}
                  className="mt-1 space-y-0.5"
                >
                  {nowPlaying.recent.slice(0, 5).map((played, index) => (
                    <li
                      key={`${played.artist}-${played.title}-${index}`}
                      className="font-mono text-[10px] leading-snug text-neutral-500 break-words"
                    >
                      {played.artist
                        ? `${played.artist} — ${played.title}`
                        : played.title}
                    </li>
                  ))}
                </ul>
              )}
            </>
          )}
        </div>
      )}

      {notice && (
        <p
          role="status"
          className="mt-1 font-mono text-[10px] leading-snug text-neutral-600 break-words"
        >
          {notice}
        </p>
      )}

      {soulbeetRows && soulbeetRows.length > 0 && (
        <div className="mt-2 border border-neutral-900 bg-white">
          <ul
            aria-label={pt.music.listAria}
            className="divide-y divide-neutral-200"
          >
            {soulbeetRows.map((row, index) => (
              <li key={`${row.label}-${index}`} className="px-3 py-2">
                <span className="block font-mono text-[11px] leading-snug text-neutral-900 break-words">
                  {row.label}
                </span>
                {row.meta && (
                  <span className="mt-0.5 block font-mono text-[10px] leading-snug text-neutral-500 break-words">
                    {row.meta}
                  </span>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}

      {!hasStructured && structuredDetail !== null && (
        <div className="mt-2 border border-neutral-900 bg-white p-3">
          <JsonView value={structuredDetail} />
        </div>
      )}

      {!hasStructured && structuredDetail === null && detailText.trim().length > 0 && (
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

/** Stable empty set so a missing prop never allocates on every render. */
const EMPTY_IDS: ReadonlySet<string> = new Set();
