import React, { useId, useState } from "react";
import { RefreshCw, Star, X } from "lucide-react";
import type { MusicStatus } from "../audio/useMusicPlayer";
import type {
  MusicFavourite,
  MusicLibraryPage,
  MusicStation,
  MusicTrackRow,
} from "../api/client";
import { gainToPercent } from "../music/gain";
import { formatBytes, isAudioUploadReady } from "../music/library";
import { fmt, pt } from "../ui/strings";

export interface MusicPanelProps {
  open: boolean;
  onClose: () => void;

  // What is playing, from the one player the strip also renders.
  status: MusicStatus;
  label: string;
  artist: string;
  kind: "track" | "stream" | null;
  sourceId: string | null;
  currentGain: number;
  onGainChange: (percent: number) => void;
  onStop: () => void;

  // Stations the server may play.
  stations: MusicStation[];
  favourites: MusicFavourite[];
  stationsLoading: boolean;
  onPlayStation: (source: string) => void;
  onToggleFavourite: (source: string, favourite: boolean) => void;

  // The library, when the member may see it.
  library: MusicLibraryPage | null;
  libraryLoading: boolean;
  libraryError: string | null;
  uploading: boolean;
  onRefreshLibrary: () => void;
  onUpload: (file: File) => void;
  onDeleteTrack: (track: MusicTrackRow) => void;
  onPlayTrack: (track: MusicTrackRow) => void;
}

function sectionTitleClass(): string {
  return "font-mono text-[10px] uppercase tracking-wide text-neutral-500";
}

function rowClass(): string {
  return "flex items-start justify-between gap-3 py-2 border-b border-neutral-100 last:border-b-0";
}

function actionClass(): string {
  return (
    "font-mono text-[11px] px-2 py-1 border border-black/20 bg-white " +
    "text-neutral-900 hover:bg-neutral-50 cursor-pointer disabled:opacity-40 " +
    "disabled:cursor-default shrink-0"
  );
}

/**
 * The music drawer: the place with room for what the strip cannot hold — the
 * full title and artist, the stations, the library and the favourites. The
 * strip keeps playing and stays the always-visible control; everything here
 * goes through the same player, so there is one audio element, one gain and
 * one source of truth.
 */
export function MusicPanel({
  open,
  onClose,
  status,
  label,
  artist,
  kind,
  sourceId,
  currentGain,
  onGainChange,
  onStop,
  stations,
  favourites,
  stationsLoading,
  onPlayStation,
  onToggleFavourite,
  library,
  libraryLoading,
  libraryError,
  uploading,
  onRefreshLibrary,
  onUpload,
  onDeleteTrack,
  onPlayTrack,
}: MusicPanelProps) {
  const [confirmingId, setConfirmingId] = useState<string | null>(null);
  const fileInputId = useId();

  if (!open) {
    return null;
  }

  const favouriteIds = new Set(favourites.map((entry) => entry.source));
  const playing = status === "playing";
  const canManage = library?.canManage ?? false;
  const uploadsReady = isAudioUploadReady(library?.uploadMaxBytes);

  // Favourites first: they are the stations the household actually uses, and
  // the ones the random-favourite tools pick from.
  const orderedStations = [
    ...stations.filter((station) => favouriteIds.has(station.id)),
    ...stations.filter((station) => !favouriteIds.has(station.id)),
  ];

  return (
    <aside
      className="fixed inset-y-0 right-0 z-30 w-full sm:w-[26rem] bg-white border-l-2 border-neutral-950 flex flex-col"
      aria-label={pt.music.panelAria}
    >
      <div className="px-5 py-4 border-b border-neutral-200 flex items-center justify-between">
        <span className="font-sans text-sm font-semibold text-neutral-950">
          {pt.music.panelTitle}
        </span>
        <button
          onClick={onClose}
          className="min-h-[40px] min-w-[40px] flex items-center justify-center rounded-full hover:bg-neutral-100 text-neutral-700 cursor-pointer"
          aria-label={pt.music.panelCloseAria}
        >
          <X size={18} />
        </button>
      </div>

      <div className="flex-1 overflow-y-auto px-5 py-4 flex flex-col gap-6">
        {/* Now playing, with room for the whole title and artist. */}
        <section className="flex flex-col gap-2">
          <span className={sectionTitleClass()}>{pt.music.nowPlayingHeading}</span>
          {playing || status === "error" ? (
            <>
              <p className="font-sans text-lg font-semibold text-neutral-950 leading-snug break-words">
                {label || pt.music.untitled}
              </p>
              <p className="font-mono text-[11px] text-neutral-500 break-words">
                {artist || (kind === "stream" ? pt.music.stationCaption : "")}
              </p>
              <div className="flex items-center gap-3">
                <input
                  type="range"
                  min={0}
                  max={100}
                  step={1}
                  value={gainToPercent(currentGain)}
                  onChange={(event) => onGainChange(Number(event.target.value))}
                  aria-label={pt.music.volumeAria}
                  className="flex-1 h-1 accent-neutral-950 cursor-pointer"
                />
                <span className="font-mono text-[11px] text-neutral-700 w-10 text-right">
                  {gainToPercent(currentGain)}%
                </span>
              </div>
              <div className="flex items-center gap-2">
                {sourceId && (
                  <button
                    type="button"
                    onClick={() =>
                      onToggleFavourite(sourceId, favouriteIds.has(sourceId))
                    }
                    aria-pressed={favouriteIds.has(sourceId)}
                    aria-label={
                      favouriteIds.has(sourceId)
                        ? pt.music.remove
                        : pt.music.favourite
                    }
                    className={actionClass()}
                  >
                    <Star
                      size={12}
                      className="inline-block align-[-1px]"
                      fill={favouriteIds.has(sourceId) ? "currentColor" : "none"}
                    />
                  </button>
                )}
                <button type="button" onClick={onStop} className={actionClass()}>
                  {pt.music.stop}
                </button>
              </div>
            </>
          ) : (
            <p className="font-mono text-[11px] text-neutral-500">
              {pt.music.nothingPlaying}
            </p>
          )}
        </section>

        {/* Stations. */}
        <section className="flex flex-col gap-2">
          <div className="flex items-center justify-between">
            <span className={sectionTitleClass()}>
              {fmt(pt.music.stationsHeading, { total: stations.length })}
            </span>
            {stationsLoading && (
              <span className="font-mono text-[10px] text-neutral-400">
                {pt.music.requesting}
              </span>
            )}
          </div>
          {orderedStations.length === 0 && !stationsLoading && (
            <p className="font-mono text-[11px] text-neutral-500">
              {pt.music.noStations}
            </p>
          )}
          {orderedStations.map((station) => {
            const favourite = favouriteIds.has(station.id);
            const current = sourceId === station.id;
            return (
              <div key={station.id} className={rowClass()}>
                <div className="min-w-0 flex flex-col gap-0.5">
                  <span className="font-sans text-[13px] text-neutral-950 break-words">
                    {station.label}
                  </span>
                  {current && (
                    <span className="font-mono text-[10px] text-neutral-500">
                      {pt.music.currentStation}
                    </span>
                  )}
                </div>
                <div className="flex items-center gap-1">
                  <button
                    type="button"
                    onClick={() => onPlayStation(station.id)}
                    className={actionClass()}
                    aria-label={fmt(pt.music.listenAria, { label: station.label })}
                  >
                    {pt.music.listen}
                  </button>
                  <button
                    type="button"
                    onClick={() => onToggleFavourite(station.id, favourite)}
                    aria-pressed={favourite}
                    aria-label={fmt(
                      favourite ? pt.music.removeAria : pt.music.favouriteAria,
                      { label: station.label }
                    )}
                    className={actionClass()}
                  >
                    <Star
                      size={12}
                      className="inline-block align-[-1px]"
                      fill={favourite ? "currentColor" : "none"}
                    />
                  </button>
                </div>
              </div>
            );
          })}
        </section>

        {/* Library. */}
        <section className="flex flex-col gap-2">
          <div className="flex items-center justify-between gap-2">
            <span className={sectionTitleClass()}>
              {fmt(pt.music.libraryCount, { total: library?.total ?? 0 })}
            </span>
            <div className="flex items-center gap-1">
              <button
                type="button"
                onClick={onRefreshLibrary}
                disabled={libraryLoading}
                className={actionClass()}
                aria-label={pt.music.refresh}
              >
                <RefreshCw size={12} className="inline-block align-[-1px]" />
              </button>
              {canManage && (
                <>
                  <input
                    id={fileInputId}
                    type="file"
                    accept="audio/*"
                    className="hidden"
                    disabled={uploading || !uploadsReady}
                    onChange={(event) => {
                      const file = event.target.files?.[0];
                      event.target.value = "";
                      if (file) {
                        onUpload(file);
                      }
                    }}
                  />
                  <label
                    htmlFor={fileInputId}
                    className={
                      uploading || !uploadsReady
                        ? `${actionClass()} opacity-40`
                        : actionClass()
                    }
                  >
                    {uploading ? pt.music.uploading : pt.music.upload}
                  </label>
                </>
              )}
            </div>
          </div>
          {libraryError && (
            <p className="font-mono text-[11px] text-neutral-700">{libraryError}</p>
          )}
          {library && library.tracks.length === 0 && !libraryLoading && (
            <p className="font-mono text-[11px] text-neutral-500">
              {pt.music.empty}
            </p>
          )}
          {library?.tracks.map((track) => (
            <div key={track.id} className={rowClass()}>
              <div className="min-w-0 flex flex-col gap-0.5">
                <span className="font-sans text-[13px] text-neutral-950 break-words">
                  {track.title}
                </span>
                <span className="font-mono text-[10px] text-neutral-500">
                  {[track.artist, formatBytes(track.sizeBytes)]
                    .filter(Boolean)
                    .join(" · ")}
                </span>
              </div>
              <div className="flex items-center gap-1">
                <button
                  type="button"
                  onClick={() => onPlayTrack(track)}
                  className={actionClass()}
                  aria-label={fmt(pt.music.listenAria, { label: track.title })}
                >
                  {pt.music.listen}
                </button>
                {canManage && (
                  confirmingId === track.id ? (
                    <>
                      <button
                        type="button"
                        onClick={() => {
                          setConfirmingId(null);
                          onDeleteTrack(track);
                        }}
                        className={actionClass()}
                      >
                        {pt.music.confirmYes}
                      </button>
                      <button
                        type="button"
                        onClick={() => setConfirmingId(null)}
                        className={actionClass()}
                      >
                        {pt.music.confirmNo}
                      </button>
                    </>
                  ) : (
                    <button
                      type="button"
                      onClick={() => setConfirmingId(track.id)}
                      className={actionClass()}
                      aria-label={fmt(pt.music.deleteAria, { title: track.title })}
                    >
                      {pt.music.delete}
                    </button>
                  )
                )}
              </div>
            </div>
          ))}
        </section>
      </div>
    </aside>
  );
}
