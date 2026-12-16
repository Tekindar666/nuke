import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import { Player, type MediaItem } from "../src/media/player.js";
import { QueueStore } from "../src/media/queueStore.js";

const roots: string[] = [];
afterEach(async () => {
  await Promise.all(roots.splice(0).map((root) => rm(root, { recursive: true, force: true })));
});

function item(id: string): MediaItem {
  return {
    id,
    title: `Song ${id}`,
    durationSeconds: 120,
    url: `https://example.com/${id}`,
    filePath: `/cache/${id}.opus`,
  };
}

describe("saved queue recovery", () => {
  it("restores the current track and following queue position", async () => {
    const root = await mkdtemp(path.join(tmpdir(), "bothoven-queue-"));
    roots.push(root);
    const store = new QueueStore(path.join(root, "state", "queue.json"));
    let player!: Player;
    player = new Player([], undefined, () => {
      void store.save({ items: [...player.items()], currentIndex: player.currentIndex() });
    });

    player.enqueue(item("first"));
    player.enqueue(item("second"));
    player.next();
    await store.save({ items: [...player.items()], currentIndex: player.currentIndex() });

    const restored = await store.load();
    expect(restored).toEqual({ items: [item("first"), item("second")], currentIndex: 1 });

    // A fresh player has no active voice connection; explicit /play is needed.
    const recoveredPlayer = new Player(restored?.items, restored?.currentIndex);
    expect(recoveredPlayer.current().id).toBe("second");
    expect(await readFile(path.join(root, "state", "queue.json"), "utf8")).toContain('"currentIndex":1');
  });

  it("returns no snapshot when no queue has been saved", async () => {
    const root = await mkdtemp(path.join(tmpdir(), "bothoven-queue-"));
    roots.push(root);
    expect(await new QueueStore(path.join(root, "missing.json")).load()).toBeUndefined();
  });
});
