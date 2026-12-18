import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";

vi.mock("./api", async () => ({
  ...(await vi.importActual<typeof import("./api")>("./api")),
  getArtist: vi.fn(),
  getGenre: vi.fn(),
}));

import { Detail, type DetailKind } from "./Detail";
import * as api from "./api";

const mocked = vi.mocked(api);

const page = (kind: DetailKind, id: string, reloadKey = 0) => (
  <Detail
    kind={kind}
    id={id}
    authenticated={false}
    studioEnabled={false}
    imageGenEnabled={false}
    onPlay={() => {}}
    onShare={() => {}}
    renderRowActions={() => null}
    reloadKey={reloadKey}
  />
);

const artist = (id: string, name: string) => ({
  artist: { id, name, songCount: 0 },
  songs: [],
});

describe("Detail", () => {
  beforeEach(() => {
    mocked.getArtist.mockReset();
    mocked.getGenre.mockReset();
  });

  it("when the page changes, then the stale one is cleared while the new one loads", async () => {
    mocked.getArtist.mockResolvedValue(artist("a1", "Vesper Lake"));
    const { rerender } = render(page("artist", "a1"));
    await screen.findByRole("heading", { name: "Vesper Lake" });

    mocked.getArtist.mockReturnValue(new Promise(() => {}));
    rerender(page("artist", "a2"));

    expect(screen.queryByRole("heading")).not.toBeInTheDocument();
    expect(screen.getByText("Loading…")).toBeInTheDocument();
    expect(mocked.getArtist).toHaveBeenLastCalledWith("a2");
  });

  it("when a missing page is left for another, then its not-found notice goes", async () => {
    mocked.getGenre.mockRejectedValue(new Error("404"));
    const { rerender } = render(page("genre", "same"));
    await screen.findByText(/Not found/);

    // The same id under the other kind is a different page.
    mocked.getArtist.mockResolvedValue(artist("same", "Vesper Lake"));
    rerender(page("artist", "same"));

    expect(
      await screen.findByRole("heading", { name: "Vesper Lake" }),
    ).toBeInTheDocument();
  });

  it("when reloadKey is bumped, then it refetches without blanking the current view", async () => {
    mocked.getArtist.mockResolvedValue(artist("a1", "Vesper Lake"));
    const { rerender } = render(page("artist", "a1", 0));
    await screen.findByRole("heading", { name: "Vesper Lake" });

    mocked.getArtist.mockReturnValue(new Promise(() => {}));
    rerender(page("artist", "a1", 1));

    await waitFor(() => expect(mocked.getArtist).toHaveBeenCalledTimes(2));
    expect(
      screen.getByRole("heading", { name: "Vesper Lake" }),
    ).toBeInTheDocument();
  });
});
