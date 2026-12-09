import React, { useCallback, useRef, useState } from "react";
import { AuthConfig, AuthMode } from "../auth/session";
import { AvatarStage } from "./AvatarStage";
import { IdentityPicker } from "./IdentityPicker";
import { PinPad } from "./PinPad";
import { fmt, pt } from "../ui/strings";

export interface LockScreenProps {
  config: AuthConfig | null;
  loading?: boolean;
  /**
   * Optional music strip. Playback outlives a lock, so the player travels with
   * the lock screen; its volume slider stays local because no session exists
   * to persist a level against.
   */
  music?: React.ReactNode;
  error?: string | null;
  onLoginWithPin: (
    userId: string,
    pin: string,
    mode: AuthMode
  ) => Promise<boolean>;
  onEnterAsGuest: (mode: AuthMode) => Promise<boolean>;
  onRetry?: () => void;
}

export function LockScreen({
  config,
  loading = false,
  error = null,
  music = null,
  onLoginWithPin,
  onEnterAsGuest,
  onRetry,
}: LockScreenProps) {
  const [selectedUserId, setSelectedUserId] = useState<string | null>(null);
  const [mode, setMode] = useState<AuthMode>("dialogue");
  const [pending, setPending] = useState(false);

  // Decorative avatar only; no microphone or analyser is ever attached here.
  const outputAnalyserRef = useRef<AnalyserNode | null>(null);
  const micRmsRef = useRef(0);
  const noop = useCallback(() => {}, []);

  const selectedUser =
    config?.users.find((user) => user.id === selectedUserId) ?? null;

  const handleSelectUser = useCallback((userId: string) => {
    setSelectedUserId(userId);
  }, []);

  const handleSubmitPin = useCallback(
    async (pin: string) => {
      if (!selectedUserId || pending) {
        return;
      }
      setPending(true);
      try {
        await onLoginWithPin(selectedUserId, pin, mode);
      } finally {
        setPending(false);
      }
    },
    [mode, onLoginWithPin, pending, selectedUserId]
  );

  const handleGuest = useCallback(async () => {
    if (pending) {
      return;
    }
    setPending(true);
    try {
      await onEnterAsGuest(mode);
    } finally {
      setPending(false);
    }
  }, [mode, onEnterAsGuest, pending]);

  return (
    <div className="min-h-screen w-full bg-white text-neutral-950 flex flex-col items-center px-6 py-4 overflow-y-auto select-none">
      <div
        className="w-full max-w-sm flex justify-center opacity-40 mb-1"
        aria-hidden="true"
      >
        <AvatarStage
          size="compact"
          avatarMode="idle"
          connectionStatus="disconnected"
          manualFrameOverride={null}
          outputAnalyserRef={outputAnalyserRef}
          micRmsRef={micRmsRef}
          isMicActive={false}
          onToggleMic={noop}
          interactive={false}
        />
      </div>

      {music && <div className="w-full max-w-sm pb-4">{music}</div>}

      <div className="w-full max-w-sm">
        <header className="mb-5 text-center">
          <p className="font-mono text-[10px] uppercase tracking-[0.3em] text-neutral-500">
            flo
          </p>
          <h1 className="mt-2 font-sans text-xl font-semibold tracking-tight">
            {pt.lock.heading}
          </h1>
        </header>

        <div className="border-2 border-neutral-950 bg-white">
          <div className="p-4 border-b border-neutral-200">
            <IdentityPicker
              config={config}
              selectedUserId={selectedUserId}
              mode={mode}
              loading={loading}
              disabled={pending}
              onSelectUser={handleSelectUser}
              onModeChange={setMode}
              onGuest={handleGuest}
            />
          </div>
          <div className="p-4">
            <React.Fragment key={selectedUserId ?? "no-user"}>
              <PinPad
                onSubmit={handleSubmitPin}
                disabled={!selectedUser}
                busy={pending}
                caption={
                  selectedUser
                    ? fmt(pt.lock.pinFor, { name: selectedUser.displayName })
                    : pt.lock.chooseMember
                }
              />
            </React.Fragment>
          </div>
        </div>

        {error && (
          <div
            role="alert"
            className="mt-4 flex items-start gap-3 border border-neutral-900 bg-white px-4 py-2.5 text-xs font-mono text-neutral-900"
          >
            <span className="min-w-0 break-words">{error}</span>
          </div>
        )}

        {!config && !loading && onRetry && (
          <button
            type="button"
            onClick={onRetry}
            className="mt-3 font-mono text-[11px] text-neutral-900 underline hover:bg-neutral-100 cursor-pointer"
          >
            {pt.lock.retry}
          </button>
        )}
      </div>
    </div>
  );
}
