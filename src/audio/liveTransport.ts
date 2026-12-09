import type { LiveSessionStatus } from "../hooks/useLiveSession";

/**
 * Which Live errors end the session, and which only need reporting.
 *
 * The transport and the display status are two different things: an error the
 * user should see (a malformed frame, a tool failure) must not stop the
 * microphone from streaming, or Flo goes deaf while the socket is still open.
 * Only codes that mean "this session is over" are terminal.
 */

const TERMINAL_CODES: ReadonlySet<string> = new Set([
  "session_expired",
  "unauthorized",
  "unauthenticated",
  "forbidden",
  "device_mismatch",
  "live_not_configured",
]);

/** True when the server will not accept any more frames on this socket. */
export function isTerminalLiveCode(code: string | undefined): boolean {
  if (!code) {
    return false;
  }
  return TERMINAL_CODES.has(code);
}

/**
 * The status after an error frame.
 *
 * A non-terminal code keeps the session "live": the socket still carries
 * audio, and the caller shows the error as a notice.
 */
export function statusAfterLiveError(
  previous: LiveSessionStatus,
  code: string | undefined
): LiveSessionStatus {
  if (isTerminalLiveCode(code)) {
    return "error";
  }
  return previous === "idle" || previous === "closed" ? previous : "live";
}

/**
 * The status after any frame the server did send.
 *
 * Receiving audio or a transcript proves the transport is healthy, so a
 * session that was marked "error" for a non-terminal reason recovers instead
 * of staying deaf.
 */
export function statusAfterFrame(previous: LiveSessionStatus): LiveSessionStatus {
  return previous === "error" ? "live" : previous;
}
