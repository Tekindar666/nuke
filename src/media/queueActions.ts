import type { MediaItem, Player } from "./player.js";

/** Add a resolved track and start playback only if it is still idle. */
export async function enqueueAndStartIfIdle(
  queue: Player,
  item: MediaItem,
  isActive: () => boolean,
  start: () => Promise<unknown>,
): Promise<boolean> {
  queue.enqueue(item);
  if (isActive()) return false;
  await start();
  return true;
}
