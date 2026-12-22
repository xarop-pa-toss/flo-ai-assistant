import React from "react";
import { X, Send, Volume2 } from "lucide-react";
import {
  AvatarFrameKey,
  ChatErrorDetail,
  Confirmation,
  Message,
} from "../types";
import { AVATAR_FRAMES } from "./AvatarStage";
import { pt } from "../ui/strings";
import type { MusicListItem } from "../music/detail";
import { ToolDetail } from "./ToolDetail";
import { ConfirmationSheet } from "./ConfirmationSheet";
import { renderRichText } from "../ui/markdown";

export interface ChatDrawerProps {
  messages: Message[];
  textInput: string;
  isSendingText: boolean;
  currentFrame: AvatarFrameKey;
  manualFrameOverride: AvatarFrameKey | null;
  messagesEndRef: React.RefObject<HTMLDivElement | null>;
  errorDetail?: ChatErrorDetail | null;
  guest?: boolean;
  confirmation?: Confirmation | null;
  confirmationPending?: boolean;
  confirmationError?: string | null;
  onDismissError?: () => void;
  onConfirmAction?: () => void;
  onCancelAction?: () => void;
  onClose: () => void;
  onSelectFrame: (frame: AvatarFrameKey | null) => void;
  onTextInputChange: (value: string) => void;
  onSubmitMessage: (e: React.FormEvent) => void;
  /** Music rows in tool results share the chat path's playback handler. */
  favouriteIds?: ReadonlySet<string>;
  onPlayMusic?: (sourceId: string) => Promise<void>;
  onToggleMusicFavourite?: (
    source: MusicListItem,
    favourite: boolean
  ) => Promise<void>;
  /** Slot for the music gain prompt, kept in flow above the confirmation. */
  notice?: React.ReactNode;
  /** A tool action found the session gone; surface the lock screen. */
  onSessionExpired?: () => void;
  /** Drops today's conversation on the server and clears the drawer. */
  onResetConversation?: () => Promise<void>;
}

export function ChatDrawer({
  messages,
  textInput,
  isSendingText,
  currentFrame,
  manualFrameOverride,
  messagesEndRef,
  errorDetail = null,
  guest = false,
  confirmation = null,
  confirmationPending = false,
  confirmationError = null,
  onDismissError,
  onConfirmAction,
  onCancelAction,
  onClose,
  onSelectFrame,
  onTextInputChange,
  onSubmitMessage,
  favouriteIds,
  onPlayMusic,
  onToggleMusicFavourite,
  notice = null,
  onSessionExpired,
  onResetConversation,
}: ChatDrawerProps) {
  const [confirmingReset, setConfirmingReset] = React.useState(false);
  const [resetting, setResetting] = React.useState(false);

  const handleResetClick = () => {
    if (!onResetConversation || resetting) {
      return;
    }
    if (!confirmingReset) {
      setConfirmingReset(true);
      return;
    }
    setConfirmingReset(false);
    setResetting(true);
    void onResetConversation().finally(() => setResetting(false));
  };

  return (
    <aside className="fixed inset-y-0 right-0 z-30 w-full sm:w-96 bg-white border-l-2 border-neutral-950 flex flex-col justify-between">
      {/* Drawer Header */}
      <div className="px-5 py-4 border-b border-neutral-200 flex items-center justify-between gap-2">
        <span className="font-sans text-sm font-semibold text-neutral-950">
          {pt.chat.title}
        </span>
        <div className="flex items-center gap-1">
          {!guest && onResetConversation && (
            <button
              onClick={handleResetClick}
              disabled={resetting}
              className="min-h-[40px] px-2 flex items-center justify-center rounded-full font-mono text-xs text-neutral-700 hover:bg-neutral-100 cursor-pointer disabled:opacity-50"
              aria-label={pt.chat.resetAria}
              title={pt.chat.resetHint}
            >
              {resetting
                ? "…"
                : confirmingReset
                  ? pt.chat.resetConfirm
                  : pt.chat.reset}
            </button>
          )}
          <button
            onClick={onClose}
            className="min-h-[40px] min-w-[40px] flex items-center justify-center rounded-full hover:bg-neutral-100 text-neutral-700 cursor-pointer"
            aria-label={pt.chat.closeAria}
          >
            <X className="w-4 h-4" />
          </button>
        </div>
      </div>

      {/* Guest sessions never load saved history. */}
      {guest && (
        <div className="px-5 py-2 border-b border-neutral-200 font-mono text-[10px] text-neutral-500">
          {pt.chat.guestNotice}
        </div>
      )}

      {/*
        Expression set tester: every frame the avatar loaded, for inspecting the
        choppy animation by hand. It is a developer surface, not a reading
        surface, so it starts folded away — the transcript needs the height.
      */}
      <details className="group border-b border-neutral-200 bg-neutral-50/60">
        <summary className="px-5 py-2.5 flex items-center justify-between cursor-pointer select-none list-none [&::-webkit-details-marker]:hidden">
          <span className="text-xs font-medium text-neutral-600 flex items-center gap-1.5">
            <span
              aria-hidden="true"
              className="inline-block transition-transform group-open:rotate-90"
            >
              ▸
            </span>
            {pt.chat.framesHeading}
          </span>
          {manualFrameOverride && (
            <button
              onClick={(event) => {
                event.preventDefault();
                onSelectFrame(null);
              }}
              className="text-xs font-mono underline text-neutral-900 cursor-pointer"
            >
              {pt.chat.autoAnimate}
            </button>
          )}
        </summary>
        <div className="px-5 pb-3 pt-1 grid grid-cols-3 gap-1.5">
          {(Object.keys(AVATAR_FRAMES) as AvatarFrameKey[]).map((key) => {
            const isSelected =
              manualFrameOverride === key ||
              (!manualFrameOverride && currentFrame === key);
            return (
              <button
                key={key}
                onClick={() =>
                  onSelectFrame(manualFrameOverride === key ? null : key)
                }
                className={`px-2 py-1.5 text-[11px] font-mono border text-left truncate transition-colors cursor-pointer whitespace-nowrap ${
                  isSelected
                    ? "border-neutral-950 bg-neutral-950 text-white"
                    : "border-neutral-300 bg-white text-neutral-700 hover:border-neutral-950"
                }`}
              >
                {AVATAR_FRAMES[key].label}
              </button>
            );
          })}
        </div>
      </details>

      {/* Minimal Transcript Feed */}
      <div className="flex-1 overflow-y-auto p-5 space-y-4 select-text">
        {messages.length === 0 ? (
          <p className="text-xs text-neutral-400 font-sans leading-relaxed">
            {pt.chat.empty}
          </p>
        ) : (
          messages.map((msg) => {
            if (msg.role === "tool") {
              return (
                <div key={msg.id} className="w-full min-w-0">
                  {msg.toolResult ? (
                    <ToolDetail
                      result={msg.toolResult}
                      favouriteIds={favouriteIds}
                      onPlay={onPlayMusic}
                      onToggleFavourite={onToggleMusicFavourite}
                      onSessionExpired={onSessionExpired}
                    />
                  ) : (
                    <p className="font-mono text-xs text-neutral-600 break-words">
                      {msg.content}
                    </p>
                  )}
                </div>
              );
            }
            return (
              <div
                key={msg.id}
                className={`flex flex-col ${
                  msg.role === "user" ? "items-end" : "items-start"
                }`}
              >
                <div className="flex items-center gap-1.5 mb-1 text-[11px] text-neutral-400">
                  <span>
                    {msg.role === "user" ? pt.common.you : pt.common.flo}
                  </span>
                  <span aria-hidden="true">·</span>
                  <span className="font-mono">{msg.timestamp}</span>
                </div>
                <div
                  className={`max-w-[85%] px-3.5 py-2.5 text-sm leading-relaxed border ${
                    msg.role === "user"
                      ? "bg-neutral-950 text-white border-neutral-950"
                      : "bg-white text-neutral-900 border-neutral-900"
                  }`}
                >
                  {msg.role === "user" ? msg.content : renderRichText(msg.content)}
                </div>
              </div>
            );
          })
        )}
        <div ref={messagesEndRef} />
      </div>

      {/* Typed Error Detail Card */}
      {errorDetail && (
        <div
          role="alert"
          className="mx-4 mb-3 p-3 border border-neutral-950 bg-white text-neutral-950 font-mono text-xs flex items-start justify-between gap-2 select-text"
        >
          <div className="min-w-0 space-y-1">
            <p className="leading-snug break-words">{errorDetail.message}</p>
            {errorDetail.spoken &&
              errorDetail.spoken.trim() !== errorDetail.message && (
                <p className="leading-snug break-words">{errorDetail.spoken}</p>
              )}
            {(errorDetail.code || errorDetail.requestId) && (
              <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[10px] text-neutral-600">
                {errorDetail.code && (
                  <span>
                    {pt.common.codeLabel}: {errorDetail.code}
                  </span>
                )}
                {errorDetail.requestId && (
                  <span>
                    {pt.common.requestLabel}: {errorDetail.requestId}
                  </span>
                )}
              </div>
            )}
          </div>
          {onDismissError && (
            <button
              type="button"
              onClick={onDismissError}
              className="p-1 hover:bg-neutral-100 text-neutral-900 shrink-0 cursor-pointer"
              aria-label={pt.chat.dismissError}
            >
              <X className="w-3.5 h-3.5" />
            </button>
          )}
        </div>
      )}

      {/* Gain prompt in flow above the sheet: it can never cover the modal. */}
      {notice}

      {/* Destructive-action confirmation, inline above the composer */}
      {confirmation && (
        <ConfirmationSheet
          confirmation={confirmation}
          pending={confirmationPending}
          error={confirmationError}
          onConfirm={onConfirmAction ?? (() => {})}
          onCancel={onCancelAction ?? (() => {})}
        />
      )}

      {/* Minimal Text Input Form */}
      <form
        onSubmit={onSubmitMessage}
        className="p-4 border-t border-neutral-200 bg-white flex items-center gap-2"
      >
        <input
          type="text"
          value={textInput}
          onChange={(e) => onTextInputChange(e.target.value)}
          placeholder={pt.chat.placeholder}
          disabled={isSendingText}
          className="flex-1 min-w-0 px-3.5 py-2.5 text-sm border border-neutral-900 bg-white text-neutral-950 focus:outline-none"
        />
        <button
          type="submit"
          disabled={isSendingText || !textInput.trim()}
          aria-label={pt.chat.sendAria}
          className="min-h-[42px] min-w-[42px] px-3.5 py-2.5 border border-neutral-950 bg-neutral-950 text-white disabled:opacity-30 flex items-center justify-center cursor-pointer shrink-0"
        >
          {isSendingText ? (
            <Volume2 className="w-4 h-4 animate-pulse" />
          ) : (
            <Send className="w-4 h-4" />
          )}
        </button>
      </form>
    </aside>
  );
}
