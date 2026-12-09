import React, { useId, useRef, useState } from "react";
import { ChevronDown, ChevronUp, RefreshCw } from "lucide-react";
import type { MusicStatus } from "../audio/useMusicPlayer";
import type {
  MusicFavourite,
  MusicLibraryPage,
  MusicTrackRow,
} from "../api/client";
import { gainToPercent } from "../music/gain";
import { flattenLibraryTracks, formatBytes, isAudioUploadReady } from "../music/library";
import { fmt, pt } from "../ui/strings";

export interface MusicPlayerProps {
  status: MusicStatus;
  /** Station or track caption; falls back to the tool's own label. */
  label: string;
  /** Track artist, when the source reported one; the station line when not. */
  artist?: string;
  /** Fraction 0..1, mirrored from the player's applied volume. */
  currentGain: number;
  /** A whole percentage 0..100 from the slider. */
  onGainChange: (percent: number) => void;
  onStop: () => void;

  // The library panel is optional: the lock screen mounts the strip with the
  // original props only, and no chevron appears there because nothing can be
  // fetched without a member session.
  library?: MusicLibraryPage | null;
  favourites?: MusicFavourite[];
  libraryLoading?: boolean;
  libraryError?: string | null;
  uploading?: boolean;
  onRefreshLibrary?: () => void;
  onUpload?: (file: File) => void;
  onDeleteTrack?: (track: MusicTrackRow) => void;
  onPlayTrack?: (track: MusicTrackRow) => void;
  onToggleFavourite?: (fav: MusicFavourite) => void;
  onRemoveFavourite?: (fav: MusicFavourite) => void;
  /** Configured stream id of what is playing, or null for a library file. */
  currentSource?: string | null;
}

const ACCEPT_AUDIO =
  "audio/*,.mp3,.m4a,.aac,.ogg,.oga,.opus,.flac,.wav";

/** Chips and icon buttons stay at the 40 px tap target floor. */
const TAP = "min-h-[40px] min-w-[40px]";

/**
 * The music strip: what is playing, the volume the server owns and a stop
 * control. It stays monochrome and mono-spaced like the rest of the stage, and
 * the slider is a controlled input so a spoken "aumenta o volume" moves it
 * without a reload.
 *
 * When `onRefreshLibrary` is supplied (authorized sessions only) a chevron
 * expands a small library manager underneath the strip: upload, play, favourite
 * and — when `library.canManage` — delete a track behind an inline confirm.
 */
export function MusicPlayer({
  status,
  label,
  artist,
  currentGain,
  onGainChange,
  onStop,
  library = null,
  favourites = [],
  libraryLoading = false,
  libraryError = null,
  uploading = false,
  onRefreshLibrary,
  onUpload,
  onDeleteTrack,
  onPlayTrack,
  onToggleFavourite,
  onRemoveFavourite,
  currentSource = null,
}: MusicPlayerProps) {
  const percent = gainToPercent(currentGain);
  const [expanded, setExpanded] = useState(false);
  const [confirmingId, setConfirmingId] = useState<string | null>(null);
  const uploadRef = useRef<HTMLInputElement | null>(null);
  const panelId = useId();

  const canExpand = typeof onRefreshLibrary === "function";
  const rows = flattenLibraryTracks(library);
  const canManage = library?.canManage === true;
  const uploadReady =
    canManage &&
    !uploading &&
    isAudioUploadReady(library?.uploadMaxBytes ?? 0);
  const favouriteSources = new Set(favourites.map((fav) => fav.source));

  const handleUploadChange = (event: React.ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    // Reset first so picking the same file twice still fires a change.
    event.target.value = "";
    if (file && onUpload) {
      onUpload(file);
    }
  };

  // The first expand is what asks App to load the page; a later retry comes
  // from the refresh button, so a failed load never loops on its own.
  const handleToggleExpanded = () => {
    const next = !expanded;
    setExpanded(next);
    setConfirmingId(null);
    if (next && library === null && !libraryLoading) {
      onRefreshLibrary?.();
    }
  };

  return (
    <div className="w-full">
      <div
        role="group"
        aria-label={pt.music.label}
        className="w-full border border-neutral-900 bg-white px-4 py-2 font-mono text-[11px] text-neutral-900 flex items-center gap-3"
      >
        <span className="text-[10px] uppercase tracking-wide text-neutral-500 shrink-0">
          {pt.music.label}
        </span>
        <span
          className="flex-1 min-w-0 flex flex-col leading-tight gap-0.5"
          title={[label || pt.music.label, artist].filter(Boolean).join(" · ")}
        >
          <span className="line-clamp-2 break-words">
            {label || pt.music.label}
          </span>
          {artist && (
            <span className="truncate text-[10px] text-neutral-500">
              {artist}
            </span>
          )}
        </span>
        {currentSource && onToggleFavourite && (
          <button
            type="button"
            onClick={() =>
              onToggleFavourite({
                source: currentSource,
                label: label || currentSource,
              })
            }
            aria-pressed={favouriteSources.has(currentSource)}
            aria-label={fmt(
              favouriteSources.has(currentSource)
                ? pt.music.removeAria
                : pt.music.favouriteAria,
              { label: label || currentSource }
            )}
            className={`border border-neutral-900 bg-white text-neutral-900 hover:bg-neutral-100 cursor-pointer shrink-0 flex items-center justify-center ${TAP}`}
          >
            <span aria-hidden="true">
              {favouriteSources.has(currentSource) ? "♥" : "♡"}
            </span>
          </button>
        )}
        <input
          type="range"
          min={0}
          max={100}
          step={5}
          value={percent}
          disabled={status === "loading"}
          onChange={(event) => onGainChange(Number(event.target.value))}
          aria-label={pt.music.volumeAria}
          aria-valuetext={fmt(pt.music.volumeValue, { percent })}
          className="w-24 sm:w-32 shrink-0 accent-neutral-900 disabled:opacity-50"
        />
        <span className="w-8 text-right shrink-0">{percent}%</span>
        <button
          type="button"
          onClick={onStop}
          aria-label={pt.music.stopAria}
          className={`border border-neutral-900 bg-white px-2 py-1 font-mono text-[11px] text-neutral-900 hover:bg-neutral-100 cursor-pointer shrink-0 ${TAP}`}
        >
          {pt.music.stop}
        </button>
        {canExpand && (
          <button
            type="button"
            onClick={handleToggleExpanded}
            aria-expanded={expanded}
            aria-controls={panelId}
            aria-label={expanded ? pt.music.collapse : pt.music.expand}
            title={expanded ? pt.music.collapse : pt.music.expand}
            className={`border border-neutral-900 bg-white text-neutral-900 hover:bg-neutral-100 cursor-pointer shrink-0 flex items-center justify-center ${TAP}`}
          >
            {expanded ? (
              <ChevronUp className="w-4 h-4" aria-hidden="true" />
            ) : (
              <ChevronDown className="w-4 h-4" aria-hidden="true" />
            )}
          </button>
        )}
      </div>

      {canExpand && expanded && (
        <div
          id={panelId}
          className="w-full border border-t-0 border-neutral-900 bg-white px-4 py-3 font-mono text-[11px] text-neutral-900 flex flex-col gap-3"
        >
          <div className="flex items-center justify-between gap-3">
            <span className="text-[10px] uppercase tracking-wide text-neutral-500">
              {fmt(pt.music.libraryCount, { total: library?.total ?? 0 })}
            </span>
            <div className="flex items-center gap-2">
              <input
                ref={uploadRef}
                type="file"
                accept={ACCEPT_AUDIO}
                disabled={!uploadReady}
                onChange={handleUploadChange}
                aria-label={pt.music.upload}
                className="sr-only"
              />
              <button
                type="button"
                disabled={!uploadReady}
                onClick={() => uploadRef.current?.click()}
                className={`border border-neutral-900 bg-white px-2 text-neutral-900 hover:bg-neutral-100 cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed ${TAP}`}
              >
                {uploading ? pt.music.uploading : pt.music.upload}
              </button>
              <button
                type="button"
                onClick={onRefreshLibrary}
                aria-label={pt.music.refresh}
                title={pt.music.refresh}
                className={`border border-neutral-900 bg-white text-neutral-900 hover:bg-neutral-100 cursor-pointer flex items-center justify-center ${TAP}`}
              >
                <RefreshCw className="w-4 h-4" aria-hidden="true" />
              </button>
            </div>
          </div>

          {libraryError && (
            <p role="alert" className="text-neutral-700">
              {libraryError}
            </p>
          )}

          <ul
            aria-busy={libraryLoading}
            className="flex flex-col divide-y divide-neutral-200 max-h-64 overflow-y-auto"
          >
            {rows.map((track) => {
              return (
                <li
                  key={track.id}
                  className="py-1 flex items-center gap-2 min-h-[44px]"
                >
                  <div className="flex-1 min-w-0">
                    <p className="font-semibold truncate" title={track.title}>
                      {track.title}
                    </p>
                    {track.artist && (
                      <p className="text-[10px] text-neutral-500 truncate">
                        {track.artist}
                      </p>
                    )}
                  </div>
                  <span className="text-neutral-500 shrink-0">
                    {formatBytes(track.sizeBytes)}
                  </span>
                  {onPlayTrack && (
                    <button
                      type="button"
                      onClick={() => onPlayTrack(track)}
                      aria-label={fmt(pt.music.listenAria, {
                        label: track.title,
                      })}
                      className={`border border-neutral-900 bg-white text-neutral-900 hover:bg-neutral-100 cursor-pointer flex items-center justify-center ${TAP}`}
                    >
                      <span aria-hidden="true">▸</span>
                    </button>
                  )}
                  {canManage && onDeleteTrack && (
                    confirmingId === track.id ? (
                      <span className="flex items-center gap-1 shrink-0">
                        <span className="text-neutral-500">
                          {pt.music.deleteConfirm}
                        </span>
                        <button
                          type="button"
                          onClick={() => {
                            setConfirmingId(null);
                            onDeleteTrack(track);
                          }}
                          className={`border border-neutral-900 bg-neutral-900 text-white px-2 hover:bg-neutral-800 cursor-pointer ${TAP}`}
                        >
                          {pt.music.confirmYes}
                        </button>
                        <button
                          type="button"
                          onClick={() => setConfirmingId(null)}
                          className={`border border-neutral-900 bg-white px-2 hover:bg-neutral-100 cursor-pointer ${TAP}`}
                        >
                          {pt.music.confirmNo}
                        </button>
                      </span>
                    ) : (
                      <button
                        type="button"
                        onClick={() => setConfirmingId(track.id)}
                        aria-label={fmt(pt.music.deleteAria, {
                          title: track.title,
                        })}
                        className={`border border-neutral-900 bg-white text-neutral-900 hover:bg-neutral-100 cursor-pointer shrink-0 ${TAP}`}
                      >
                        {pt.music.delete}
                      </button>
                    )
                  )}
                </li>
              );
            })}
          </ul>
          {!libraryLoading && rows.length === 0 && (
            <p className="text-neutral-500">{pt.music.empty}</p>
          )}

          <div className="flex flex-wrap items-center gap-2">
            <span className="text-[10px] uppercase tracking-wide text-neutral-500">
              {pt.music.favourites}
            </span>
            {favourites.length === 0 ? (
              <span className="text-neutral-500">(nada)</span>
            ) : (
              favourites.map((fav) => (
                <button
                  key={fav.source}
                  type="button"
                  onClick={() => onRemoveFavourite?.(fav)}
                  aria-label={fmt(pt.music.removeAria, { label: fav.label })}
                  className={`border border-neutral-900 bg-white px-2 text-neutral-900 hover:bg-neutral-100 cursor-pointer flex items-center gap-1 ${TAP}`}
                >
                  <span className="max-w-[12rem] truncate">{fav.label}</span>
                  <span aria-hidden="true">✕</span>
                </button>
              ))
            )}
          </div>
        </div>
      )}
    </div>
  );
}
