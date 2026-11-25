import { describe, expect, it, vi } from "vitest";

import { enqueueAndStartIfIdle } from "../src/media/queueActions.js";
import { Player, type MediaItem } from "../src/media/player.js";

const item: MediaItem = {
  id: "track",
  title: "Track",
  durationSeconds: 120,
  url: "https://example.com/track",
  filePath: "/cache/track.opus",
};

describe("enqueue auto-start", () => {
  it("starts playback when the queue was idle", async () => {
    const queue = new Player();
    const start = vi.fn(async () => undefined);

    await enqueueAndStartIfIdle(queue, item, () => false, start);

    expect(queue.current()).toEqual(item);
    expect(start).toHaveBeenCalledOnce();
  });

  it("adds a track without interrupting active playback", async () => {
    const queue = new Player();
    const start = vi.fn(async () => undefined);

    await enqueueAndStartIfIdle(queue, item, () => true, start);

    expect(queue.items()).toEqual([item]);
    expect(start).not.toHaveBeenCalled();
  });
});
