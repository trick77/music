package library

// Song is a stored track with its artist name and genres denormalized for reads.
//
// Table: songs
type Song struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	ArtistID   string `json:"artistId"`
	ArtistName string `json:"artistName"`
	Album      string `json:"album"`
	Year       int    `json:"year"`
	TrackNo    int    `json:"trackNo"`
	// TrackTotal is the number of songs in this song's artist+album group ("Y" in
	// "N of Y"). 0 for singles (empty album), which are never auto-numbered.
	TrackTotal int   `json:"trackTotal"`
	DurationMS int64 `json:"durationMs"`
	// Audio properties of the stored file, for the tag editor's Info tab. 0 means
	// "unknown" — undecodable, or a pre-0006 row never measured; the UI renders "—".
	SampleRate  int      `json:"sampleRate"`
	Channels    int      `json:"channels"`
	BitrateKbps int      `json:"bitrateKbps"`
	FilePath    string   `json:"-"`
	FileSize    int64    `json:"fileSize"`
	ContentHash string   `json:"-"`
	CoverArtID  string   `json:"coverArtId"`
	Genres      []string `json:"genres"`
	Lyrics      string   `json:"lyrics,omitempty"`
	CreatedAt   string   `json:"createdAt"`
	Published   bool     `json:"published"`
	// AlignmentStatus is the karaoke word-timing state ("" = never requested,
	// generating|ready|failed). Rides every song payload via a LEFT JOIN so list
	// rows can show a "syncing" indicator (Phase 3).
	AlignmentStatus string `json:"alignmentStatus"`
}

// TopTenEntry is a song with its global play count for the chart.
//
// Table: songs
type TopTenEntry struct {
	Song
	Plays int `json:"plays"`
}

// SongStats is one song's playback history, for the tag editor's Info tab.
//
// Counts are LIFETIME, deliberately unlike TopTen's rolling 30-day window: the
// chart wants current popularity, but a single song's own stats should mean what
// they say — "248 plays" is 248 plays ever. Don't unify the two queries.
//
// Table: -
type SongStats struct {
	Plays int `json:"plays"`
	// LastPlayedAt is the SQLite datetime of the most recent play, or "" when the
	// song has never been played. Same wire shape as Song.CreatedAt.
	LastPlayedAt string `json:"lastPlayedAt"`
}

// SongLyric is a lyric excerpt from one song, used to ground an album-cover
// prompt in the album's actual imagery and themes.
//
// Table: songs
type SongLyric struct {
	Title  string
	Lyrics string
}

// Alignment is a stored word-timing row. The server-only failure reason is
// intentionally not carried here — GetAlignment is used to build client responses.
//
// Table: song_alignment
type Alignment struct {
	SongID    string
	Status    string
	Engine    string
	Data      string // JSON timings; empty until ready
	CreatedAt string
}

// AlbumPromptContext carries what the album-cover prompt author needs about an
// album: the artist's display name, the distinct genre names across the
// album's songs, and lyric excerpts from songs that have them. Exists reports
// whether any song matched (so a bad artist/album pair is a 404, not an empty
// prompt).
//
// Table: -
type AlbumPromptContext struct {
	ArtistName string
	Genres     []string
	Lyrics     []SongLyric
	Exists     bool
}

// AlbumSummary is a distinct artist+album pairing for the album-cover picker.
// HasCover reports whether the album already has a mapped cover so the UI can flag
// albums that still need artwork. Album is the display value; ArtistID+Album key
// the album downstream (album_covers keys on albumKey = lower(trim(album))).
//
// Table: -
type AlbumSummary struct {
	ArtistID   string `json:"artistId"`
	ArtistName string `json:"artistName"`
	Album      string `json:"album"`
	SongCount  int    `json:"songCount"`
	HasCover   bool   `json:"hasCover"`
}

// ArtistSummary is an artist with its song count for browse lists.
//
// Table: artists
type ArtistSummary struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	SongCount int    `json:"songCount"`
}

// GenreSummary is a genre with its song count and auto-sampled accent colour.
// BackgroundFanartID is the active genre background fanart id (empty when none);
// HasBackground is derived from it, so the UI can both render the image and flag
// genres that still need artwork.
//
// Table: genres
type GenreSummary struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	SongCount          int    `json:"songCount"`
	AccentColor        string `json:"accentColor"`
	HasBackground      bool   `json:"hasBackground"`
	BackgroundFanartID string `json:"backgroundFanartId"`
}

// Suggestion is one typeahead candidate with its usage count.
//
// Table: -
type Suggestion struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// Fanart is a fanart row. Server-only fields (ImagePath, Prompt, Model, ErrorMsg,
// Seed) are tagged json:"-" so no client — anonymous or authenticated — ever
// receives an image path, a generation prompt, a model name, or moderation text.
//
// Table: fanart
type Fanart struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	GenreID  string `json:"genreId"`
	Status   string `json:"status"`
	Caption  string `json:"caption"`
	IsActive bool   `json:"isActive"`
	IsHero   bool   `json:"isHero"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`

	ImagePath string `json:"-"`
	Prompt    string `json:"-"`
	Model     string `json:"-"`
	ErrorMsg  string `json:"-"`
	Seed      *int64 `json:"-"`
}

// PlaylistSummary is a playlist without its tracks, for list views.
//
// Table: playlists
type PlaylistSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	CoverArtID  string `json:"coverArtId"`
	SongCount   int    `json:"songCount"`
	Published   bool   `json:"published"`
}

// StudioCoverArt is a persisted Studio cover-art image. Image path, prompt,
// model, seed, and error are server-only and never serialized to clients.
//
// Table: studio_coverart
type StudioCoverArt struct {
	ID     string
	Status string
	Width  int
	Height int

	ImagePath string
	Prompt    string
	Model     string
	ErrorMsg  string
	Seed      *int64
}

// StudioRun is one completed Studio generation, kept so it can be reopened
// read-only later. Every field is serialized to the client except RowID, which
// is the keyset cursor the drawer pages with and is meaningless outside this
// process.
//
// Table: studio_history
type StudioRun struct {
	ID              string   `json:"id"`
	Reference       string   `json:"reference"`
	ReferenceArtist string   `json:"referenceArtist"`
	ReferenceTitle  string   `json:"referenceTitle"`
	StylePrompt     string   `json:"stylePrompt"`
	Lyrics          string   `json:"lyrics"`
	CoverArtPrompt  string   `json:"coverArtPrompt"`
	Genres          []string `json:"genres"`
	Bands           []string `json:"bands"`
	Titles          []string `json:"titles"`
	Albums          []string `json:"albums"`
	CoverArtID      string   `json:"coverArtId"`
	RefineCount     int      `json:"refineCount"`
	CreatedAt       string   `json:"createdAt"`
	UpdatedAt       string   `json:"updatedAt"`

	RowID int64 `json:"-"`
}
