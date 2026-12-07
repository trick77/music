package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	id3v2 "github.com/bogem/id3v2/v2"
	"github.com/trick77/music/internal/align"
	"github.com/trick77/music/internal/config"
	"github.com/trick77/music/internal/library"
	"github.com/trick77/music/internal/media"
	"github.com/trick77/music/internal/metadata"
	"github.com/trick77/music/internal/store"
)

// fakeAligner returns a canned result or an error.
type fakeAligner struct {
	res *align.Result
	err error
}

func (f fakeAligner) Align(_ context.Context, audio io.Reader, _, _ string) (*align.Result, error) {
	_, _ = io.Copy(io.Discard, audio) // drain like the real client
	return f.res, f.err
}

// alignTestHandler builds an in-package handler with a seeded song and a fake aligner.
func alignTestHandler(t *testing.T, a aligner) (*songHandlers, string) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	repo := library.NewRepo(st.DB())
	ms, err := media.New(t.TempDir())
	if err != nil {
		t.Fatalf("media.New: %v", err)
	}
	// Seed a song with a real (tiny) file so h.media.Open succeeds.
	f, _ := ms.Create("songs/x.mp3")
	io.WriteString(f, "AUDIO")
	f.Close()
	song, err := repo.Create(context.Background(), library.NewID(), library.CreateSongParams{
		Title: "T", ArtistName: "A", FilePath: "songs/x.mp3", ContentHash: "h", Lyrics: "hi there",
	})
	if err != nil {
		t.Fatalf("seed song: %v", err)
	}
	h := &songHandlers{cfg: config.Config{AuthMode: config.AuthModeDev}, repo: repo, media: ms, aligner: a}
	h.initAlignQueue() // Phase 3: single serial worker drains the queue
	return h, song.ID
}

// seedAlignableSong adds another song backed by a real tiny file to h's repo and
// returns its id, for tests that need multiple concurrent enqueues.
func seedAlignableSong(t *testing.T, h *songHandlers, n int) string {
	t.Helper()
	rel := "songs/x" + string(rune('0'+n)) + ".mp3"
	f, err := h.media.Create(rel)
	if err != nil {
		t.Fatalf("media.Create: %v", err)
	}
	io.WriteString(f, "AUDIO")
	f.Close()
	song, err := h.repo.Create(context.Background(), library.NewID(), library.CreateSongParams{
		Title: "T" + rel, ArtistName: "A", FilePath: rel, ContentHash: "h" + rel, Lyrics: "hi there",
	})
	if err != nil {
		t.Fatalf("seed song: %v", err)
	}
	return song.ID
}

// hangGuard bounds every wait on an event. It only ends a run that hangs, so it is
// far above anything a loaded machine needs.
const hangGuard = 30 * time.Second

// waitFor polls cond up to hangGuard, failing the test if it never becomes true.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(hangGuard)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("condition not met within %s", hangGuard)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitDone waits for a detached job to report completion on ch.
func waitDone(t *testing.T, ch <-chan string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(hangGuard):
		t.Fatalf("background job did not complete within %s", hangGuard)
	}
}

// serialSpyAligner records the Align calls and their max concurrency, and blocks
// each call until it receives one token from release.
type serialSpyAligner struct {
	mu       sync.Mutex
	inFlight int
	maxSeen  int
	lyrics   []string // one entry per call, in call order
	release  chan struct{}
}

// counts returns the calls in flight now and the most ever seen at once.
func (s *serialSpyAligner) counts() (inFlight, maxSeen int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inFlight, s.maxSeen
}

// releaseOne lets exactly one blocked Align call finish.
func (s *serialSpyAligner) releaseOne(t *testing.T) {
	t.Helper()
	select {
	case s.release <- struct{}{}:
	case <-time.After(hangGuard):
		t.Fatalf("no Align call to release within %s", hangGuard)
	}
}

func (s *serialSpyAligner) Align(_ context.Context, audio io.Reader, _, lyrics string) (*align.Result, error) {
	_, _ = io.Copy(io.Discard, audio)
	s.mu.Lock()
	s.lyrics = append(s.lyrics, lyrics)
	s.inFlight++
	if s.inFlight > s.maxSeen {
		s.maxSeen = s.inFlight
	}
	s.mu.Unlock()
	<-s.release
	s.mu.Lock()
	s.inFlight--
	s.mu.Unlock()
	return &align.Result{Engine: "stub", Lines: []align.Line{}}, nil
}

// newTriggerHandler builds a handler wired for upload/patch trigger tests: a stub
// aligner, the serial queue, media + repo, and the dev auth mode. maxBytes is set
// so h.upload accepts multipart bodies.
func newTriggerHandler(t *testing.T, a aligner) *songHandlers {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	ms, err := media.New(t.TempDir())
	if err != nil {
		t.Fatalf("media.New: %v", err)
	}
	h := &songHandlers{
		cfg:      config.Config{AuthMode: config.AuthModeDev},
		repo:     library.NewRepo(st.DB()),
		media:    ms,
		maxBytes: 50 << 20,
		aligner:  a,
	}
	h.initAlignQueue()
	return h
}

// mp3WithLyrics copies the sample fixture into a temp file and bakes USLT lyrics,
// returning the bytes — a deterministic "file already carries lyrics" upload.
func mp3WithLyrics(t *testing.T, lyrics string) []byte {
	t.Helper()
	dst := t.TempDir() + "/withlyrics.mp3"
	if err := metadata.StampTags("../metadata/testdata/sample.mp3", dst, metadata.WriteableTags{
		Title: "Test Song", Artist: "Test Artist", Lyrics: lyrics,
	}); err != nil {
		t.Fatalf("stamp lyrics: %v", err)
	}
	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read stamped: %v", err)
	}
	return b
}

func uploadTo(t *testing.T, h *songHandlers, filename string, data []byte) string {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", filename)
	fw.Write(data)
	mw.Close()
	req := httptest.NewRequest("POST", "/api/songs", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rr := httptest.NewRecorder()
	h.upload(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("upload = %d, body=%s", rr.Code, rr.Body.String())
	}
	var song struct {
		ID string `json:"id"`
	}
	json.Unmarshal(rr.Body.Bytes(), &song)
	return song.ID
}

func patchLyrics(t *testing.T, h *songHandlers, id, lyrics string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"title": "Test Song", "lyrics": lyrics})
	req := httptest.NewRequest("PATCH", "/api/songs/"+id, bytes.NewReader(body))
	req.SetPathValue("id", id)
	rr := httptest.NewRecorder()
	h.patch(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("patch = %d, body=%s", rr.Code, rr.Body.String())
	}
}

func TestImport_TriggersAlignmentWhenEmbeddedLyrics(t *testing.T) {
	spy := &serialSpyAligner{release: make(chan struct{})}
	h := newTriggerHandler(t, spy)
	id := uploadTo(t, h, "withlyrics.mp3", mp3WithLyrics(t, "la la la\nsecond line"))
	waitFor(t, func() bool {
		a, _ := h.repo.GetAlignment(context.Background(), id)
		return a != nil && a.Status == "generating"
	})
}

func TestImport_NoTriggerWhenNoLyrics(t *testing.T) {
	spy := &serialSpyAligner{release: make(chan struct{})}
	h := newTriggerHandler(t, spy)
	data, _ := os.ReadFile("../metadata/testdata/sample.mp3") // no USLT
	id := uploadTo(t, h, "sample.mp3", data)
	time.Sleep(120 * time.Millisecond)
	if a, _ := h.repo.GetAlignment(context.Background(), id); a != nil {
		t.Fatalf("expected no alignment row, got status=%q", a.Status)
	}
}

func TestSave_TriggersOnChangedNonEmptyLyrics(t *testing.T) {
	spy := &serialSpyAligner{release: make(chan struct{})}
	h := newTriggerHandler(t, spy)
	data, _ := os.ReadFile("../metadata/testdata/sample.mp3")
	id := uploadTo(t, h, "sample.mp3", data) // no lyrics -> no trigger yet
	patchLyrics(t, h, id, "la la la\nsecond line")
	waitFor(t, func() bool {
		a, _ := h.repo.GetAlignment(context.Background(), id)
		return a != nil && a.Status == "generating"
	})
}

func TestSave_NoTriggerWhenUnchangedOrCleared(t *testing.T) {
	spy := &serialSpyAligner{release: make(chan struct{})}
	h := newTriggerHandler(t, spy)
	var id string
	status := func() string {
		a, _ := h.repo.GetAlignment(context.Background(), id)
		if a == nil {
			return ""
		}
		return a.Status
	}
	const imported, changed = "la la la\nsecond line", "new words"
	id = uploadTo(t, h, "withlyrics.mp3", mp3WithLyrics(t, imported))
	spy.releaseOne(t) // let the import job finish -> ready
	waitFor(t, func() bool { return status() == "ready" })

	// A trigger claims the row before patch returns, and the spy holds its job, so
	// a wrong one shows as "generating" here however late the worker picks it up.
	patchLyrics(t, h, id, imported)
	if s := status(); s != "ready" {
		t.Fatalf("unchanged lyrics should not re-trigger, status=%q", s)
	}
	patchLyrics(t, h, id, "")
	if s := status(); s != "ready" {
		t.Fatalf("clearing lyrics must not trigger alignment, status=%q", s)
	}

	// A real change goes through the same serial worker, behind anything queued
	// before it: only the import and this one may have reached the aligner.
	patchLyrics(t, h, id, changed)
	spy.releaseOne(t)
	waitFor(t, func() bool { return status() == "ready" })
	spy.mu.Lock()
	defer spy.mu.Unlock()
	if want := []string{imported, changed}; !slices.Equal(spy.lyrics, want) {
		t.Fatalf("aligned lyrics = %q, want %q", spy.lyrics, want)
	}
}

func TestDownload_baksSYLTWhenAligned(t *testing.T) {
	h := newTriggerHandler(t, nil) // no aligner needed; we seed a ready row directly
	ctx := context.Background()
	data, _ := os.ReadFile("../metadata/testdata/sample.mp3")
	id := uploadTo(t, h, "sample.mp3", data)

	// Seed a ready alignment row (as the worker would).
	if _, err := h.repo.StartAlignment(ctx, id); err != nil {
		t.Fatal(err)
	}
	lines := `[{"text":"hi there","start":1,"end":2,"words":[{"w":"hi","start":1.0,"end":1.4,"conf":0.9},{"w":"there","start":1.4,"end":2.0,"conf":0.9}]}]`
	if err := h.repo.MarkAlignmentReady(ctx, id, "stub", lines); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/api/songs/"+id+"/download", nil)
	req.SetPathValue("id", id)
	rr := httptest.NewRecorder()
	h.download(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("download = %d, body=%s", rr.Code, rr.Body.String())
	}

	// The downloaded copy must carry a SYLT frame.
	out := t.TempDir() + "/dl.mp3"
	if err := os.WriteFile(out, rr.Body.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	tag, err := id3v2.Open(out, id3v2.Options{Parse: true})
	if err != nil {
		t.Fatalf("downloaded file did not parse: %v", err)
	}
	defer tag.Close()
	if frames := tag.GetFrames("SYLT"); len(frames) != 1 {
		t.Fatalf("want 1 SYLT frame in download, got %d", len(frames))
	}
}

func TestSummarizeAlignment(t *testing.T) {
	res := &align.Result{Engine: "e", Lines: []align.Line{
		{Words: []align.Word{{W: "a", Start: 20.0, End: 20.4, Conf: 0.9}, {W: "b", Start: 20.4, End: 21.0, Conf: 0.2}}},
		{Words: []align.Word{{W: "c", Start: 50.0, End: 51.5, Conf: 0.8}}},
	}}
	st := summarizeAlignment(res)
	if st.words != 3 {
		t.Fatalf("words = %d, want 3", st.words)
	}
	if st.lowConf != 1 {
		t.Fatalf("lowConf = %d, want 1", st.lowConf)
	}
	if got := st.spanSeconds(); got != 31.5 { // 51.5 - 20.0
		t.Fatalf("span = %v, want 31.5", got)
	}
	if got := st.lowConfPct(); got != 33 { // 1/3
		t.Fatalf("lowConfPct = %d, want 33", got)
	}

	// Empty result must not panic or produce NaN/Inf.
	empty := summarizeAlignment(&align.Result{Engine: "e"})
	if empty.words != 0 || empty.spanSeconds() != 0 || empty.lowConfPct() != 0 {
		t.Fatalf("empty stats wrong: %+v span=%v pct=%d", empty, empty.spanSeconds(), empty.lowConfPct())
	}
}

func TestAlignQueue_RunsOneAtATime(t *testing.T) {
	spy := &serialSpyAligner{release: make(chan struct{})}
	h, id0 := alignTestHandler(t, spy)
	ctx := context.Background()
	ids := []string{id0, seedAlignableSong(t, h, 1), seedAlignableSong(t, h, 2)}

	for _, id := range ids {
		song, _ := h.repo.Get(ctx, id)
		started, err := h.enqueueAlignment(ctx, song.ID, song.FilePath, song.Lyrics)
		if err != nil || !started {
			t.Fatalf("enqueue %s: started=%v err=%v", id, started, err)
		}
	}

	// Before each release, one job is in flight and every other unfinished one still
	// sits in the queue. A second worker would have taken one of those.
	for waiting := len(ids) - 1; waiting >= 0; waiting-- {
		waitFor(t, func() bool {
			inFlight, maxSeen := spy.counts()
			if maxSeen > 1 {
				t.Fatalf("serialization violated, maxSeen=%d", maxSeen)
			}
			return inFlight == 1 && len(h.alignQueue) == waiting
		})
		spy.releaseOne(t)
	}
	// Jobs reach the queue from separate goroutines, so any of them may run last.
	waitFor(t, func() bool {
		for _, id := range ids {
			a, _ := h.repo.GetAlignment(ctx, id)
			if a == nil || a.Status != "ready" {
				return false
			}
		}
		return true
	})
}

func alignReq(t *testing.T, method, id string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(method, "/api/songs/"+id+"/align", nil)
	req.SetPathValue("id", id)
	return req
}

func TestPostAlign_disabledReturns404(t *testing.T) {
	h, id := alignTestHandler(t, nil) // nil aligner = disabled
	rr := httptest.NewRecorder()
	h.postAlign(rr, alignReq(t, "POST", id))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("disabled POST = %d, want 404", rr.Code)
	}
}

func TestPostAlign_happyPathStoresTimings(t *testing.T) {
	done := make(chan string, 1)
	h, id := alignTestHandler(t, fakeAligner{res: &align.Result{
		Engine: "fake", Lines: []align.Line{{Text: "hi there", Start: 1, End: 2,
			Words: []align.Word{{W: "hi", Start: 1, End: 1.4, Conf: 0.9}}}},
	}})
	h.onAlignComplete = func(sid string) { done <- sid }

	rr := httptest.NewRecorder()
	h.postAlign(rr, alignReq(t, "POST", id))
	if rr.Code != http.StatusAccepted {
		t.Fatalf("POST = %d, want 202; body=%s", rr.Code, rr.Body.String())
	}
	waitDone(t, done)

	a, _ := h.repo.GetAlignment(context.Background(), id)
	if a == nil || a.Status != "ready" || a.Engine != "fake" {
		t.Fatalf("alignment not ready: %+v", a)
	}
	var lines []align.Line
	if err := json.Unmarshal([]byte(a.Data), &lines); err != nil || len(lines) != 1 || lines[0].Words[0].W != "hi" {
		t.Fatalf("stored data wrong: %q err=%v", a.Data, err)
	}
}

func TestPostAlign_sidecarErrorMarksFailed(t *testing.T) {
	done := make(chan string, 1)
	h, id := alignTestHandler(t, fakeAligner{err: io.ErrUnexpectedEOF})
	h.onAlignComplete = func(sid string) { done <- sid }
	rr := httptest.NewRecorder()
	h.postAlign(rr, alignReq(t, "POST", id))
	waitDone(t, done)
	a, _ := h.repo.GetAlignment(context.Background(), id)
	if a == nil || a.Status != "failed" {
		t.Fatalf("want failed, got %+v", a)
	}
}

func TestPostAlign_conflictWhileGenerating(t *testing.T) {
	h, id := alignTestHandler(t, fakeAligner{res: &align.Result{Engine: "fake"}})
	// Pre-seed a generating row.
	_, _ = h.repo.StartAlignment(context.Background(), id)
	rr := httptest.NewRecorder()
	h.postAlign(rr, alignReq(t, "POST", id))
	if rr.Code != http.StatusConflict {
		t.Fatalf("re-POST while generating = %d, want 409", rr.Code)
	}
}

func TestGetAlign_reflectsStatus(t *testing.T) {
	h, id := alignTestHandler(t, fakeAligner{res: &align.Result{Engine: "fake"}})
	// Not requested yet -> 404.
	rr := httptest.NewRecorder()
	h.getAlign(rr, alignReq(t, "GET", id))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("absent GET = %d, want 404", rr.Code)
	}
	// Ready -> 200 with lines, no error field. Seed the row first (the real flow
	// always upserts 'generating' before the goroutine marks it ready).
	_, _ = h.repo.StartAlignment(context.Background(), id)
	_ = h.repo.MarkAlignmentReady(context.Background(), id, "fake", `[{"text":"hi","start":1,"end":2,"words":[]}]`)
	rr = httptest.NewRecorder()
	h.getAlign(rr, alignReq(t, "GET", id))
	if rr.Code != http.StatusOK {
		t.Fatalf("ready GET = %d, want 200", rr.Code)
	}
	var body map[string]any
	json.Unmarshal(rr.Body.Bytes(), &body)
	if body["status"] != "ready" || body["lines"] == nil {
		t.Fatalf("ready body wrong: %v", body)
	}
	if _, hasErr := body["error"]; hasErr {
		t.Fatalf("error must never be serialized: %v", body)
	}
}
