import { getAccessToken } from "./auth.js";

type SpotifyArtist = { name: string };
type SpotifyTrack = {
  name: string;
  artists: SpotifyArtist[];
  album: { name: string };
  duration_ms: number;
  external_urls: { spotify: string };
  uri: string;
};
type PlaylistTrackItem = {
  is_local: boolean;
  track: SpotifyTrack | null;
};
type PlaylistTracksPage = {
  items: PlaylistTrackItem[];
  next: string | null;
};
export type SpotifyPlaylist = {
  name: string;
  owner: { display_name: string | null };
  tracks: { items: PlaylistTrackItem[] };
};
type PlaylistsParams = {
  playlistId: string;
  fields?: string;
};

const SPOTIFY_API = "https://api.spotify.com/v1/";

export const getPlaylist = async (
  params: PlaylistsParams,
): Promise<SpotifyPlaylist> => {
  const query = new URLSearchParams();
  if (params.fields) query.set("fields", params.fields);
  const url = `${SPOTIFY_API}playlists/${encodeURIComponent(params.playlistId)}${query.size ? `?${query}` : ""}`;
  const data = await spotifyGet<
    SpotifyPlaylist & { tracks: PlaylistTracksPage }
  >(url);
  const items = [...data.tracks.items];
  let next = data.tracks.next;

  while (next) {
    const page = await spotifyGet<PlaylistTracksPage>(next);
    items.push(...page.items);
    next = page.next;
  }

  return { ...data, tracks: { items } };
};

async function spotifyGet<T>(url: string): Promise<T> {
  const parsed = new URL(url);
  if (
    parsed.origin !== new URL(SPOTIFY_API).origin ||
    !parsed.pathname.startsWith("/v1/")
  ) {
    throw new Error("Spotify returned an invalid playlist page URL");
  }
  const token = await getAccessToken();
  const res = await fetch(parsed, {
    method: "GET",
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!res.ok) {
    const body = await res.text().catch(() => "");
    throw new Error(
      `Spotify playlist request failed: ${res.status} ${res.statusText} ${body}`.trim(),
    );
  }
  return (await res.json()) as T;
}
