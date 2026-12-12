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
	q.exec("UPDATE novels SET format='comic' WHERE id=1")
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
	if err = s.ImportComic(t.Context(), id, dir); err == nil {
		t.Fatal("oversized page should be rejected")
	}
	if err = os.Remove(filepath.Join(dir, "2.webp")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "2.png"), original, 0600); err != nil {
		t.Fatal(err)
	}
	if s.ImportComic(t.Context(), id, dir) == nil {
		t.Fatal("non-WebP accepted")
	}
	if num(q.one("SELECT count(*) AS n FROM comic_segments WHERE translation_id=$1", id)["n"]) != 1 {
		t.Fatal("invalid import changed published panels")
	}
}

func TestPanelFileOrder(t *testing.T) {
	src := t.TempDir()
	ordered := []string{"0.webp", "01.webp", "2.webp", "10.webp", "page۰-000.webp", "page۰-۱.webp", "page0-٠٢.webp", "page0-10.webp", "page1-0.webp"}
	for i, name := range ordered {
		if err := saveWebP(filepath.Join(src, name), image.NewRGBA(image.Rect(0, 0, i+1, 60))); err != nil {
			t.Fatal(err)
		}
	}
	m, err := stageComic(src, t.TempDir())
	if err != nil || len(m.Panels) != len(ordered) {
		t.Fatal("staging ordered panels", err)
	}
	for i, p := range m.Panels {
		if p.Width != i+1 {
			t.Fatalf("panel %d: wanted %s, got width %d", i, ordered[i], p.Width)
		}
	}
}
