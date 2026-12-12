package noviman

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

func TestPreparedComic(t *testing.T) {
	s, q := seededStore(t)
	id := num(q.one("SELECT min(id) AS id FROM translations")["id"])
	dir := t.TempDir()
	panel := image.NewRGBA(image.Rect(0, 0, 48, 100))
	panel.Set(12, 12, color.White)
	path := filepath.Join(dir, "1.webp")
	if err := saveWebP(path, panel); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !simpleWebP(f, int64(len(original))) || simpleWebP(f, int64(len(original)+4)) {
		t.Fatal("incorrect WebP container classification")
	}
	if err = s.ImportComic(t.Context(), id, dir); err != nil {
		t.Fatal(err)
	}
	record := q.one("SELECT file FROM comic_segments WHERE translation_id=$1", id)
	data, err := os.ReadFile(filepath.Join(s.Config.DataDir, "private", str(record["file"])))
	if err != nil || !bytes.Equal(original, data) {
		t.Fatal("pre-segmented bytes changed")
	}
	if err = saveWebP(filepath.Join(dir, "2.webp"), image.NewRGBA(image.Rect(0, 0, 50, 1800))); err != nil {
		t.Fatal(err)
	}
	if err = s.ImportComic(t.Context(), id, dir); err != nil {
		t.Fatal(err)
	}
	rows := q.rows("SELECT height FROM comic_segments s JOIN translations t ON t.id=s.translation_id AND t.version=s.revision WHERE t.id=$1 ORDER BY position", id)
	if len(rows) != 3 || num(rows[1]["height"]) > 1600 || num(rows[1]["height"])+num(rows[2]["height"]) != 1800 {
		t.Fatal("tall WebP split incorrectly")
	}
}
