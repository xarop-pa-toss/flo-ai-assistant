import { afterEach, describe, expect, it, vi } from "vitest";

import { ChatApiError, sendChatMessage } from "./client";

/**
 * These tests use a real `Response` with a real `ReadableStream`, because the
 * bug they exist for only appears when something reads the body twice: the
 * earlier unit tests hand-rolled response objects, so a `response.text()`
 * before `body.getReader()` slipped through and every streamed reply died
 * with "ReadableStreamDefaultReader constructor can only accept readable
 * streams that are not yet locked to a reader".
 */
function streamResponse(frames: unknown[], init?: ResponseInit): Response {
  const encoder = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const frame of frames) {
        controller.enqueue(
          encoder.encode(`${JSON.stringify(frame)}\n` as string)
        );
      }
      controller.close();
    },
  });
  return new Response(body, {
    status: 200,
    headers: { "Content-Type": "application/x-ndjson" },
    ...init,
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("sendChatMessage streaming", () => {
  it("streams a reply without consuming the body first", async () => {
    const seen: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async () =>
        streamResponse([
          { type: "reply", reply: "A tocar SomaFM.", requestId: "req_1" },
          { type: "audio", audioWavBase64: "UklGRg==" },
          { type: "done" },
        ])
      )
    );

    const result = await sendChatMessage([{ role: "user", content: "toca" }], {
      onReply: (reply) => seen.push(reply.reply),
    });

    expect(seen).toEqual(["A tocar SomaFM."]);
    expect(result.reply).toBe("A tocar SomaFM.");
    expect(result.audioWavBase64).toBe("UklGRg==");
    expect(result.requestId).toBe("req_1");
  });

  it("keeps a single JSON document for a non-streaming call", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(JSON.stringify({ reply: "olá", requestId: "req_2" }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          })
      )
    );

    const result = await sendChatMessage([{ role: "user", content: "olá" }]);
    expect(result.reply).toBe("olá");
  });

  it("still reads an error body when streaming was requested", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              error: { code: "bad_request", message: "tool is required" },
            }),
            { status: 400, headers: { "Content-Type": "application/json" } }
          )
      )
    );

    await expect(
      sendChatMessage([{ role: "user", content: "toca" }], { onReply: () => {} })
    ).rejects.toBeInstanceOf(ChatApiError);
  });
});
