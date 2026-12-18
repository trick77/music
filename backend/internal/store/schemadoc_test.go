package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/trick77/ship/kit/schemadoc"
)

// TestSchemaDoc keeps docs/schema.md in step with the migrations and the
// model.go row types.
func TestSchemaDoc(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "schema.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s, err := schemadoc.Describe(t.Context(), st.DB(), schemadoc.SQLite)
	if err != nil {
		t.Fatal(err)
	}
	es, err := schemadoc.Entities(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := schemadoc.Render(s, es)
	if err != nil {
		t.Fatal(err)
	}
	schemadoc.Golden(t, doc, filepath.Join("..", "..", "..", "docs", "schema.md"))
}

// The database file sits at the configured path, relative (the local default) or
// with characters a file: URI would read as its own.
func TestOpen_pathIsTakenLiterally(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, path := range []string{filepath.Join("data", "music.db"), "100% #1?.db"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		st, err := Open(path)
		if err != nil {
			t.Fatalf("Open(%q): %v", path, err)
		}
		var timeout, foreignKeys int
		var journal string
		for pragma, dst := range map[string]any{
			"busy_timeout": &timeout, "foreign_keys": &foreignKeys, "journal_mode": &journal,
		} {
			if err := st.DB().QueryRow("PRAGMA " + pragma).Scan(dst); err != nil {
				t.Fatal(err)
			}
		}
		if timeout != 10000 || foreignKeys != 1 || journal != "wal" {
			t.Errorf("busy_timeout %d, foreign_keys %d, journal_mode %s; want 10000, 1, wal", timeout, foreignKeys, journal)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("no database at %q: %v", path, err)
		}
	}
}
