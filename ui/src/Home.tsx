import { useEffect, useState, type ReactNode } from "react";
import { getHome, listGenres, type HomeFeed, type Song } from "./api";
import { coverUrl, coverInitial } from "./cover";
import { navigate } from "./router";
import { genreLabel } from "./titleCase";
import { Glyph } from "./Glyph";
import { Hero, type GenreLink } from "./Hero";
import { Chapter } from "./Chapter";
import { HScrollRail } from "./HScrollRail";
import { Button, t, UnpublishedBadge } from "./ui";
import { usePlayer } from "./player";
import { SongCover } from "./SongCover";
import { formatDuration } from "./format";

type Props = {
  authenticated: boolean;
  onPlay: (s: Song, tail: Song[]) => void;
  onShare: (s: Song) => void;
  onUpload?: () => void;
  renderRowActions: (s: Song) => ReactNode;
  /** Bump to force a re-fetch of the feed (e.g. after an upload or publish toggle). */
  reloadKey?: number;
};

const sectionHead: React.CSSProperties = {
  display: "flex",
  alignItems: "baseline",
  justifyContent: "space-between",
  marginBottom: "0.9rem",
};

// How many genre pills a Top-ten row shows inline before collapsing the rest
// into a "+N" count. Keeps the meta line from crowding out the artist name.
const GENRE_CAP = 2;

export function Home({
  authenticated,
  onPlay,
  onShare,
  onUpload,
  renderRowActions,
  reloadKey,
}: Props) {
  const { current, playing } = usePlayer();
  const [feed, setFeed] = useState<HomeFeed | null>(null);
  // Genre name→id map, used to turn the featured song's genre names into links.
  // Fetched once (genres change rarely); a failure just leaves genres un-linked.
  const [genreIds, setGenreIds] = useState<Map<string, string>>(new Map());
  useEffect(() => {
    getHome()
      .then(setFeed)
      .catch(() => setFeed(null));
  }, [reloadKey]);
  useEffect(() => {
    listGenres()
      .then((gs) =>
        setGenreIds(new Map(gs.map((g) => [g.name.toLowerCase(), g.id]))),
      )
      .catch(() => {});
  }, [reloadKey]);

  if (!feed) return <p style={{ color: "var(--color-muted)" }}>Loading</p>;

  const isEmpty =
    !feed.hero &&
    feed.topTen.length === 0 &&
    feed.recentlyAdded.length === 0 &&
    feed.genres.length === 0 &&
    feed.playlists.length === 0;

  if (isEmpty) {
    return (
      <div
        style={{
          textAlign: "center",
          padding: "6rem 1rem",
          color: "var(--color-muted)",
        }}
      >
        {authenticated ? (
          <>
            <h2 style={{ ...t.title, color: "var(--color-ink)" }}>
              Your library is empty
            </h2>
            <p>Upload your first songs to get started.</p>
            {onUpload && (
              <Button onClick={onUpload} style={{ marginTop: "0.5rem" }}>
                <Glyph name="upload" size={18} /> Upload music
              </Button>
            )}
          </>
        ) : (
          <>
            <h2 style={{ ...t.title, color: "var(--color-ink)" }}>
              Nothing here yet
            </h2>
            <p>Check back soon.</p>
          </>
        )}
      </div>
    );
  }

  const topTail = (i: number) => feed.topTen.slice(i + 1);

  // The genre pills trailing a Top-ten row's artist. Each links to its genre page
  // when the id resolved (plain pill otherwise, matching the Hero eyebrow), capped
  // at GENRE_CAP; the rest are simply dropped (no "+N" marker — the count read as
  // noise on a row that is already dense). Renders nothing when the song has no genre.
  const renderGenreChips = (song: Song) => {
    if (song.genres.length === 0) return null;
    const shown = song.genres.slice(0, GENRE_CAP);
    return (
      // Wrapper is display:contents so the chips stay flex children of the meta
      // line on tablet+/desktop; on phones .top-genres is hidden (the row is too
      // narrow — the pills would otherwise crowd out the artist name).
      <span className="top-genres">
        <span
          aria-hidden="true"
          style={{ color: "var(--color-border)", flex: "none" }}
        >
          ·
        </span>
        {shown.map((name) => {
          const id = genreIds.get(name.toLowerCase());
          return id ? (
            <a
              key={name}
              className="genre-chip"
              href={`/genre/${id}`}
              onClick={(e) => {
                e.preventDefault();
                e.stopPropagation();
                navigate(`/genre/${id}`);
              }}
            >
              {genreLabel(name)}
            </a>
          ) : (
            <span key={name} className="genre-chip static">
              {genreLabel(name)}
            </span>
          );
        })}
      </span>
    );
  };

  const toGenreLinks = (s: Song): GenreLink[] =>
    s.genres.map((name) => ({
      name,
      id: genreIds.get(name.toLowerCase()) ?? null,
    }));

  // The hero cycles the top three most-played songs. With no plays yet it keeps
  // the old single-slide fallback to the newest upload (not "ranked", so its
  // eyebrow stays "Featured song" rather than asserting a #1 it never earned).
  const ranked = feed.topTen.length > 0;
  const heroItems = (
    ranked ? feed.topTen.slice(0, 3) : feed.recentlyAdded.slice(0, 1)
  ).map((song) => ({
    song,
    genres: toGenreLinks(song),
    ranked,
  }));

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: "3rem" }}>
      <Hero
        hero={feed.hero}
        items={heroItems}
        currentId={current?.id ?? null}
        playing={playing}
        onPlay={(s) => onPlay(s, [])}
        onShare={onShare}
      />

      {feed.topTen.length > 0 && (
        <section>
          <div style={sectionHead}>
            <h3 style={{ margin: 0, ...t.title }}>Top ten played</h3>
          </div>
          {/* Two columns once the viewport can carry them (see .top-chart), read
              top-to-bottom per column: 1-5 down the left, 6-10 down the right.
              The row count is handed to CSS because grid-auto-flow: column needs
              an explicit track count to know where to break, and only React
              knows how many entries came back. Below four entries a split reads
              as a stray short column, so the class stays off. */}
          <div
            className={feed.topTen.length >= 4 ? "top-chart" : undefined}
            style={
              {
                "--top-rows": Math.ceil(feed.topTen.length / 2),
              } as React.CSSProperties
            }
          >
            {feed.topTen.map((s, i) => (
              <div key={s.id} className="top-row">
                <span
                  className="rank-num top-rank"
                  style={{
                    fontFamily: "var(--font-serif)",
                    fontSize: "var(--text-display)",
                    lineHeight: 1,
                    color:
                      i < 3
                        ? "var(--color-accent-strong)"
                        : "var(--color-muted)",
                    textAlign: "right",
                  }}
                >
                  {String(i + 1)}
                </span>
                <button
                  onClick={() => onPlay(s, topTail(i))}
                  aria-label={`Play ${s.title}`}
                  style={{
                    padding: 0,
                    border: "none",
                    background: "none",
                    cursor: "pointer",
                  }}
                >
                  <SongCover song={s} size={52} radius={8} imgSize="thumb" />
                </button>
                <div style={{ minWidth: 0 }}>
                  <button
                    onClick={() => onPlay(s, topTail(i))}
                    style={{
                      display: "block",
                      width: "100%",
                      padding: 0,
                      border: "none",
                      background: "none",
                      cursor: "pointer",
                      textAlign: "left",
                      minWidth: 0,
                    }}
                  >
                    <div
                      style={{
                        overflow: "hidden",
                        textOverflow: "ellipsis",
                        whiteSpace: "nowrap",
                        color:
                          current?.id === s.id
                            ? "var(--color-accent-strong)"
                            : undefined,
                      }}
                    >
                      {s.title}
                    </div>
                  </button>
                  {/* Meta line: artist (still a play target) trailed by the genre pills. */}
                  <div
                    className="row-meta"
                    style={{
                      display: "flex",
                      alignItems: "center",
                      gap: "0.4rem",
                      minWidth: 0,
                    }}
                  >
                    <button
                      onClick={() => onPlay(s, topTail(i))}
                      style={{
                        ...t.label,
                        padding: 0,
                        border: "none",
                        background: "none",
                        cursor: "pointer",
                        textAlign: "left",
                        minWidth: 0,
                        flexShrink: 1,
                        overflow: "hidden",
                        textOverflow: "ellipsis",
                        whiteSpace: "nowrap",
                      }}
                    >
                      {s.artistName}
                    </button>
                    <UnpublishedBadge
                      show={authenticated && !s.published}
                      placement="meta"
                    />
                    {renderGenreChips(s)}
                  </div>
                </div>
                {/* Length, not plays: the chart never puts a count on a song.
                    0 is the server's "unknown", so it renders nothing. */}
                <span className="rank-num top-dur" style={t.label}>
                  {s.durationMs > 0 ? formatDuration(s.durationMs) : ""}
                </span>
                <span
                  style={{
                    display: "flex",
                    alignItems: "center",
                    gap: "0.35rem",
                  }}
                >
                  {renderRowActions(s)}
                </span>
              </div>
            ))}
          </div>
        </section>
      )}

      {feed.recentlyAdded.length > 0 && (
        <section>
          <div style={sectionHead}>
            <h3 style={{ margin: 0, ...t.title }}>Recently added</h3>
            {authenticated && (
              <a
                onClick={() => navigate("/library")}
                style={{
                  color: "var(--color-muted)",
                  fontSize: "var(--text-ui)",
                  cursor: "pointer",
                }}
              >
                Your library →
              </a>
            )}
          </div>
          <HScrollRail innerStyle={{ gap: "1.25rem" }} coverSize={168}>
            {feed.recentlyAdded.map((s, i) => (
              <button
                key={s.id}
                className="tile"
                onClick={() => onPlay(s, feed.recentlyAdded.slice(i + 1))}
                style={{
                  background: "none",
                  border: "none",
                  padding: 0,
                  cursor: "pointer",
                  width: 168,
                  flexShrink: 0,
                  textAlign: "left",
                }}
              >
                <SongCover
                  song={s}
                  size={168}
                  radius={12}
                  imgSize="card"
                  fallbackFontSize="2.2rem"
                  barsScale={2}
                >
                  <span
                    className="playfab"
                    style={{
                      position: "absolute",
                      right: 10,
                      bottom: 10,
                      width: 38,
                      height: 38,
                      borderRadius: 999,
                      background: "var(--color-accent-strong)",
                      color: "var(--color-ink)",
                      display: "grid",
                      placeItems: "center",
                    }}
                  >
                    <Glyph name="play" size={18} />
                  </span>
                </SongCover>
                <div
                  style={{
                    marginTop: "0.5rem",
                    overflow: "hidden",
                    textOverflow: "ellipsis",
                    whiteSpace: "nowrap",
                  }}
                >
                  {s.title}
                </div>
                <div
                  style={{
                    ...t.label,
                    overflow: "hidden",
                    textOverflow: "ellipsis",
                    whiteSpace: "nowrap",
                  }}
                >
                  {s.artistName}
                </div>
              </button>
            ))}
          </HScrollRail>
        </section>
      )}

      {feed.genres.map((chapter) => (
        <Chapter key={chapter.id} chapter={chapter} onPlay={onPlay} />
      ))}

      {feed.playlists.length > 0 && (
        <section>
          <div style={sectionHead}>
            <h3 style={{ margin: 0, ...t.title }}>Playlists</h3>
            {authenticated && (
              <a
                onClick={() => navigate("/playlists")}
                style={{
                  color: "var(--color-muted)",
                  fontSize: "var(--text-ui)",
                  cursor: "pointer",
                }}
              >
                Your library →
              </a>
            )}
          </div>
          <div
            style={{
              display: "grid",
              gridTemplateColumns: "repeat(auto-fill, minmax(160px, 1fr))",
              gap: "1rem",
            }}
          >
            {feed.playlists.map((pl) => (
              <button
                key={pl.id}
                onClick={() => navigate(`/playlist/${pl.id}`)}
                style={{
                  background: "var(--color-panel)",
                  border: "1px solid var(--color-border)",
                  borderRadius: 12,
                  padding: "0.75rem",
                  cursor: "pointer",
                  textAlign: "left",
                }}
              >
                <div
                  style={{
                    aspectRatio: "1",
                    borderRadius: 8,
                    overflow: "hidden",
                    background: "var(--color-active)",
                    display: "grid",
                    placeItems: "center",
                    marginBottom: "0.6rem",
                  }}
                >
                  {pl.coverArtId ? (
                    <img
                      src={coverUrl(pl.coverArtId, "card")}
                      alt=""
                      style={{
                        width: "100%",
                        height: "100%",
                        objectFit: "cover",
                      }}
                    />
                  ) : (
                    <span
                      style={{
                        fontFamily: "var(--font-serif)",
                        fontSize: "2rem",
                        color: "var(--color-muted)",
                      }}
                    >
                      {coverInitial(pl.name)}
                    </span>
                  )}
                </div>
                <div
                  style={{
                    color: "var(--color-ink)",
                    overflow: "hidden",
                    textOverflow: "ellipsis",
                    whiteSpace: "nowrap",
                  }}
                >
                  {pl.name}
                </div>
                <div style={t.label}>
                  {pl.songCount} {pl.songCount === 1 ? "song" : "songs"}
                </div>
              </button>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}
