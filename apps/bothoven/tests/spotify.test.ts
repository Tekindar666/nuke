import { afterEach, describe, expect, it, vi } from "vitest";

const envNames = [
  "DISCORD_TOKEN",
  "DISCORD_APPLICATION_ID",
  "DISCORD_GUILD_ID",
  "SPOTIFY_CLIENT_ID",
  "SPOTIFY_CLIENT_SECRET",
] as const;
const originalEnv = Object.fromEntries(envNames.map((name) => [name, process.env[name]]));
for (const name of envNames) process.env[name] = `test-${name.toLowerCase()}`;

afterEach(() => {
  vi.unstubAllGlobals();
  for (const name of envNames) {
    const value = originalEnv[name];
    if (value === undefined) delete process.env[name];
    else process.env[name] = value;
  }
});

describe("Spotify playlist import", () => {
  it("follows every tracks.next page in playlist order", async () => {
    const requests: string[] = [];
    const fetchMock = vi.fn(async (input: URL | RequestInfo) => {
      const url = String(input);
      requests.push(url);
      if (url.includes("accounts.spotify.com")) {
        return new Response(JSON.stringify({ access_token: "token", token_type: "Bearer", expires_in: 3600 }), { status: 200 });
      }
      if (url.includes("/playlists/playlist-id")) {
        return new Response(JSON.stringify({
          name: "Long list",
          owner: { display_name: "Tester" },
          tracks: { items: [{ track: { name: "One", artists: [{ name: "A" }] } }], next: "https://api.spotify.com/v1/pages/2" },
        }), { status: 200 });
      }
      if (url.endsWith("/pages/2")) {
        return new Response(JSON.stringify({
          items: [{ track: { name: "Two", artists: [{ name: "B" }] } }],
          next: "https://api.spotify.com/v1/pages/3",
        }), { status: 200 });
      }
      return new Response(JSON.stringify({ items: [{ track: null }], next: null }), { status: 200 });
    });
    vi.stubGlobal("fetch", fetchMock);

    const { getPlaylist } = await import("../src/spotify/getPlaylist.js");
    const playlist = await getPlaylist({ playlistId: "playlist-id", fields: "name,tracks(items,next)" });

    expect(playlist.tracks.items.map((entry) => entry.track?.name ?? null)).toEqual(["One", "Two", null]);
    expect(requests.filter((url) => url.includes("api.spotify.com"))).toHaveLength(3);
  });
});
