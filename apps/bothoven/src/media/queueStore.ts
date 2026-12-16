import { mkdir, readFile, rename, writeFile } from "node:fs/promises";
import path from "node:path";

import type { MediaItem } from "./player.js";

export interface QueueSnapshot {
  items: MediaItem[];
  currentIndex: number | undefined;
}

export class QueueStore {
  #pendingSave: Promise<void> = Promise.resolve();

  constructor(private readonly filePath: string) {}

  async load(): Promise<QueueSnapshot | undefined> {
    let contents: string;
    try {
      contents = await readFile(this.filePath, "utf8");
    } catch (error) {
      if (isMissingFile(error)) return undefined;
      throw error;
    }

    const data: unknown = JSON.parse(contents);
    if (!isSnapshot(data)) {
      throw new Error(`Invalid saved queue state in ${this.filePath}`);
    }
    return data;
  }

  flush(): Promise<void> {
    return this.#pendingSave;
  }

  save(snapshot: QueueSnapshot): Promise<void> {
    const contents = JSON.stringify(snapshot);
    this.#pendingSave = this.#pendingSave.catch(() => {}).then(async () => {
      const directory = path.dirname(this.filePath);
      await mkdir(directory, { recursive: true });
      const temporaryPath = `${this.filePath}.tmp`;
      await writeFile(temporaryPath, contents, "utf8");
      await rename(temporaryPath, this.filePath);
    });
    return this.#pendingSave;
  }
}

function isSnapshot(value: unknown): value is QueueSnapshot {
  if (!value || typeof value !== "object") return false;
  const snapshot = value as Record<string, unknown>;
  if (!Array.isArray(snapshot.items)) return false;
  if (snapshot.items.length === 0) {
    if (snapshot.currentIndex !== undefined) return false;
  } else if (
    !Number.isInteger(snapshot.currentIndex) ||
    (snapshot.currentIndex as number) < 0 ||
    (snapshot.currentIndex as number) >= snapshot.items.length
  ) {
    return false;
  }
  return snapshot.items.every(isMediaItem);
}

function isMediaItem(value: unknown): value is MediaItem {
  if (!value || typeof value !== "object") return false;
  const item = value as Record<string, unknown>;
  return (
    typeof item.id === "string" &&
    typeof item.title === "string" &&
    typeof item.durationSeconds === "number" &&
    typeof item.url === "string" &&
    typeof item.filePath === "string"
  );
}

function isMissingFile(error: unknown): boolean {
  return (
    error instanceof Error &&
    "code" in error &&
    error.code === "ENOENT"
  );
}
