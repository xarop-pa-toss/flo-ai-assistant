import React, { useId, useState } from "react";
import { Star, X } from "lucide-react";
import type { MusicStatus } from "../audio/useMusicPlayer";
import type { MusicFavourite, MusicSourceGroup } from "../api/client";
import { gainToPercent } from "../music/gain";
import {
  buildSections,
  filterStationSections,
  type MusicSection,
} from "./musicPanelSections";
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

  // Station groups the server may play.
  groups: MusicSourceGroup[];
  favourites: MusicFavourite[];
  stationsLoading: boolean;
  error: string | null;
  onPlayStation: (source: string) => void;
  onToggleFavourite: (source: string, favourite: boolean) => void;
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

function markerClass(): string {
  return "font-mono text-[10px] text-neutral-400 w-3 shrink-0 text-center";
}

/**
 * The music drawer: the place with room for what the strip cannot hold — the
 * full title and artist, the grouped stations and the favourites. The strip
 * keeps playing and stays the always-visible control; everything here goes
 * through the same player, so there is one audio element, one gain and one
 * source of truth.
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
  groups,
  favourites,
  stationsLoading,
  error,
  onPlayStation,
  onToggleFavourite,
}: MusicPanelProps) {
  // A click is an override of the section's default expansion; until then the
  // playing source decides, so changing stations opens the right category.
  const [overrides, setOverrides] = useState<Record<string, boolean>>({});
  const [stationQuery, setStationQuery] = useState("");
  const baseId = useId();

  const sections = buildSections(groups, sourceId);
  if (!open) {
    return null;
  }

  const favouriteIds = new Set(favourites.map((entry) => entry.source));
  const playing = status === "playing";

  const searching = stationQuery.trim() !== "";
  const visibleSections = filterStationSections(sections, stationQuery);
  // A search opens every category that has a hit, regardless of earlier
  // collapse clicks; the clicks come back when the box is cleared.
  const isExpanded = (section: MusicSection): boolean =>
    searching ? section.expanded : (overrides[section.id] ?? section.expanded);

  const toggleSection = (section: MusicSection) => {
    const next = !isExpanded(section);
    setOverrides((prev) => ({ ...prev, [section.id]: next }));
  };

  // Favourites first inside each category: they are the stations the household
  // actually uses, and the ones the random-favourite tools pick from.
  const orderedStations = (section: MusicSection) => [
    ...section.sources.filter((station) => favouriteIds.has(station.id)),
    ...section.sources.filter((station) => !favouriteIds.has(station.id)),
  ];

  const renderStationRow = (station: MusicSourceGroup["sources"][number]) => {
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
  };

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

        {/* Station search: one box over both networks, fuzzy on the label. */}
        <div className="flex items-center gap-2 border-b border-neutral-200">
          <input
            type="search"
            value={stationQuery}
            onChange={(event) => setStationQuery(event.target.value)}
            placeholder={pt.music.searchStationsPlaceholder}
            aria-label={pt.music.searchStationsAria}
            className="min-h-[40px] w-full bg-transparent font-mono text-[11px] text-neutral-900 placeholder:text-neutral-400 focus:outline-none"
          />
          {stationQuery !== "" && (
            <button
              type="button"
              onClick={() => setStationQuery("")}
              aria-label={pt.music.searchStationsClearAria}
              className="min-h-[40px] shrink-0 font-mono text-[10px] text-neutral-500 hover:text-neutral-900 cursor-pointer"
            >
              {pt.music.searchStationsClear}
            </button>
          )}
        </div>

        {error && (
          <p className="font-mono text-[11px] text-neutral-700">{error}</p>
        )}

        {searching && visibleSections.length === 0 && !stationsLoading && (
          <p className="font-mono text-[11px] text-neutral-500">
            {pt.music.noStationMatches}
          </p>
        )}

        {/* Categories: the two station networks. */}
        {visibleSections.map((section) => {
          const expanded = isExpanded(section);
          const bodyId = `${baseId}-section-${section.id}`;
          const count = fmt(pt.music.stationCount, {
            total: section.sources.length,
          });
          return (
            <section key={section.id} className="flex flex-col">
              <button
                type="button"
                onClick={() => toggleSection(section)}
                aria-expanded={expanded}
                aria-controls={bodyId}
                aria-label={fmt(
                  expanded ? pt.music.collapseSection : pt.music.expandSection,
                  { label: section.label }
                )}
                className="min-h-[40px] w-full flex items-center gap-2 border-b border-neutral-200 text-left cursor-pointer"
              >
                <span aria-hidden="true" className={markerClass()}>
                  {expanded ? "−" : "+"}
                </span>
                <span className={sectionTitleClass()}>{section.label}</span>
                <span className="flex-1" />
                <span className="font-mono text-[10px] text-neutral-400 shrink-0 px-1">
                  {count}
                </span>
              </button>
              <div
                id={bodyId}
                hidden={!expanded}
                className="flex flex-col gap-1 pt-1"
              >
                {expanded && (
                  <>
                    {section.sources.length === 0 && !stationsLoading && (
                      <p className="font-mono text-[11px] text-neutral-500">
                        {pt.music.noStations}
                      </p>
                    )}
                    {stationsLoading && (
                      <span className="font-mono text-[10px] text-neutral-400">
                        {pt.music.requesting}
                      </span>
                    )}
                    {orderedStations(section).map(renderStationRow)}
                  </>
                )}
              </div>
            </section>
          );
        })}
      </div>
    </aside>
  );
}
