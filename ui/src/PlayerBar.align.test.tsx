import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { act, render } from "@testing-library/react";
import type { Song } from "./api";

const h = vi.hoisted(() => ({ current: null as Song | null }));
vi.mock("./player", () => ({
  player: { getAudioElement: () => null },
  usePlayer: () => ({
    current: h.current,
    queue: [],
    playing: false,
    positionMs: 0,
    durationMs: 0,
    airplayAvailable: false,
    airplayActive: false,
  }),
}));
vi.mock("./api", async () => ({
  ...(await vi.importActual<typeof import("./api")>("./api")),
  getAlign: vi.fn(),
}));

import { PlayerBar } from "./PlayerBar";
import { getAlign } from "./api";

const mockAlign = vi.mocked(getAlign);

function song(over: Partial<Song> = {}): Song {
  return {
    id: "s1",
    title: "Nightbird",
    artistName: "Vesper Lake",
    album: "",
    year: 0,
    trackNo: 0,
    trackTotal: 0,
    durationMs: 200000,
    fileSize: 0,
    createdAt: "",
    sampleRate: 0,
    channels: 0,
    bitrateKbps: 0,
    genres: [],
    coverArtId: "",
    published: true,
    lyrics: "First line of the song",
    alignmentStatus: "generating",
    ...over,
  };
}

const bar = (open: boolean) => (
  <PlayerBar
    fav={{ has: () => false, toggle: () => {} }}
    onShare={() => {}}
    alignmentEnabled
    open={open}
    lyrics={open}
    onExpand={() => {}}
    onLyricsUnavailable={() => {}}
    onClose={() => {}}
  />
);

const settle = () => act(async () => void (await Promise.resolve()));
const pass = (ms: number) =>
  act(async () => void (await vi.advanceTimersByTimeAsync(ms)));

describe("PlayerBar alignment poll", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    mockAlign.mockReset();
    mockAlign.mockResolvedValue({ status: "generating" });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("when timing is still generating, then it polls until it is ready", async () => {
    h.current = song();
    render(bar(true));
    await settle();
    const before = mockAlign.mock.calls.length;

    await pass(2000);
    expect(mockAlign).toHaveBeenCalledTimes(before + 1);

    mockAlign.mockResolvedValue({ status: "failed" });
    await pass(2000);
    const stopped = mockAlign.mock.calls.length;
    await pass(10_000);
    expect(mockAlign).toHaveBeenCalledTimes(stopped);
  });

  it("when the same track's song object is replaced, then the poll is not restarted", async () => {
    h.current = song();
    const { rerender } = render(bar(true));
    await settle();
    const before = mockAlign.mock.calls.length;

    h.current = song({ title: "Renamed" });
    rerender(bar(true));
    await settle();

    expect(mockAlign).toHaveBeenCalledTimes(before);
  });

  it("when the track changes, then the new one is asked for", async () => {
    h.current = song();
    const { rerender } = render(bar(true));
    await settle();

    h.current = song({ id: "s2" });
    rerender(bar(true));
    await settle();

    expect(mockAlign).toHaveBeenLastCalledWith("s2");
  });

  it("when the view is closed, then only a track with ready timing is fetched", async () => {
    h.current = song();
    const { rerender } = render(bar(false));
    await settle();
    expect(mockAlign).not.toHaveBeenCalled();

    h.current = song({ alignmentStatus: "ready" });
    rerender(bar(false));
    await settle();
    expect(mockAlign).toHaveBeenCalledWith("s1");
  });
});
