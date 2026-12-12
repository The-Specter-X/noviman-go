package noviman

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/HugoSmits86/nativewebp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

func decodeImage(f io.ReadSeeker, budget int64) (image.Image, error) {
	cfg, kind, e := image.DecodeConfig(f)
	if e != nil {
		return nil, e
	}
	if kind != "png" && kind != "jpeg" && kind != "webp" || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width) > budget/int64(cfg.Height) {
		return nil, errors.New("unsupported image or dimensions")
	}
	if _, e = f.Seek(0, 0); e != nil {
		return nil, e
	}
	im, _, e := image.Decode(f)
	return im, e
}
func scaled(im image.Image, w, h int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), im, im.Bounds(), draw.Src, nil)
	return dst
}
func saveWebP(path string, img image.Image) (err error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer func() {
		e := f.Close()
		if err == nil {
			err = e
		}
		if err != nil {
			os.Remove(path)
		}
	}()
	return nativewebp.Encode(f, img, nil)
}
func (c *call) uploadImage() string {
	if c.r.MultipartForm == nil {
		return ""
	}
	f, h, e := c.r.FormFile("image")
	if errors.Is(e, http.ErrMissingFile) {
		return ""
	}
	check(e)
	defer f.Close()
	require(h.Size <= 3<<20, 422, "image")
	img, e := decodeImage(f, 12000000)
	require(e == nil, 422, "image")
	w, hg := img.Bounds().Dx(), img.Bounds().Dy()
	if m := max(w, hg); m > 1920 {
		img = scaled(img, max(1, w*1920/m), max(1, hg*1920/m))
	}
	dir := filepath.Join(c.s.Config.DataDir, "public", "comments")
	check(os.MkdirAll(dir, 0700))
	name := token() + ".webp"
	check(saveWebP(filepath.Join(dir, name), img))
	return "comments/" + name
}

// Copy trusted, already segmented WebP without a second encoding pass. Only
// a single image chunk is eligible. Extended containers, metadata, additional
// chunks and oversized pages go through the normal sanitized encoder.
func simpleWebP(f *os.File, size int64) bool {
	var header [20]byte
	if _, err := f.ReadAt(header[:], 0); err != nil {
		return false
	}
	chunk := int64(binary.LittleEndian.Uint32(header[16:20]))
	return string(header[0:4]) == "RIFF" && string(header[8:12]) == "WEBP" &&
		(string(header[12:16]) == "VP8 " || string(header[12:16]) == "VP8L") &&
		int64(binary.LittleEndian.Uint32(header[4:8]))+8 == size && size == 20+chunk+chunk%2
}

func copyWebP(dst string, f *os.File, size int64) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.CopyN(out, io.NewSectionReader(f, 0, size), size)
	return errors.Join(err, out.Close())
}

// ImportComic stages an entire revision before switching the manifest in one transaction.
func (s *Store) ImportComic(ctx context.Context, id int64, dir string) (err error) {
	defer commandError(&err)
	q := queries{ctx, s.DB}
	v := num(q.one("SELECT version FROM translations WHERE id=$1", id)["version"])
	entries, e := os.ReadDir(dir)
	check(e)
	var names []string
	for _, f := range entries {
		ext := strings.ToLower(filepath.Ext(f.Name()))
		if f.Type().IsRegular() && slices.Contains([]string{".png", ".jpg", ".jpeg", ".webp"}, ext) {
			names = append(names, f.Name())
		}
	}
	require(len(names) > 0, 422, "no source images")
	collate.New(language.Und, collate.Numeric).SortStrings(names)
	prefix := fmt.Sprintf("comics/%d/%s", id, token())
	dest := filepath.Join(s.Config.DataDir, "private", prefix)
	check(os.MkdirAll(dest, 0700))
	committed := false
	defer func() {
		if !committed {
			os.RemoveAll(dest)
		}
	}()
	var panels []Row
	for _, name := range names {
		func() {
			f, e := os.Open(filepath.Join(dir, name))
			check(e)
			defer f.Close()
			st, e := f.Stat()
			check(e)
			require(st.Size() <= 32<<20, 422, "source exceeds 32 MiB")
			img, e := decodeImage(f, 16000000)
			check(e)
			if img.Bounds().Dx() <= 1080 && img.Bounds().Dy() <= 1600 && simpleWebP(f, st.Size()) {
				file := fmt.Sprintf("%s/%d.webp", prefix, len(panels))
				check(copyWebP(filepath.Join(dest, filepath.Base(file)), f, st.Size()))
				panels = append(panels, Row{"w": img.Bounds().Dx(), "h": img.Bounds().Dy(), "file": file})
				return
			}
			w := min(img.Bounds().Dx(), 1080)
			h := max(1, img.Bounds().Dy()*w/img.Bounds().Dx())
			page := scaled(img, w, h)
			for y := 0; y < h; {
				height := min(1600, h-y)
				if y+height < h {
					height = quietCut(page, y, height)
				}
				file := fmt.Sprintf("%s/%d.webp", prefix, len(panels))
				check(saveWebP(filepath.Join(s.Config.DataDir, "private", file), page.SubImage(image.Rect(0, y, w, y+height))))
				panels = append(panels, Row{"w": w, "h": height, "file": file})
				y += height
			}
		}()
	}
	s.transaction(ctx, func(q queries) {
		novel := q.one("SELECT ch.novel_id FROM chapters ch JOIN translations t ON ch.id=t.chapter_id WHERE t.id=$1", id)["novel_id"]
		q.one("SELECT id FROM published_novels WHERE id=$1 FOR UPDATE", novel)
		markComic(q, novel)
		res := q.exec("UPDATE translations SET version=version+1,updated_at=$1 WHERE id=$2 AND version=$3", now(), id, v)
		n, e := res.RowsAffected()
		check(e)
		require(n == 1, 409, "translation changed during import")
		for i, p := range panels {
			q.exec("INSERT INTO comic_segments(translation_id,revision,position,width,height,file) VALUES($1,$2,$3,$4,$5,$6)", id, v+1, i, p["w"], p["h"], p["file"])
		}
	})
	committed = true
	return nil
}
func quietCut(page *image.RGBA, top, limit int) int {
	best, cut := int(^uint(0)>>1), limit
	for row := limit - 160; row < limit; row += 4 {
		score, last := 0, -1
		for x := 0; x < page.Bounds().Dx(); x += 12 {
			col := page.RGBAAt(x, top+row)
			intensity := int(col.R) + int(col.G) + int(col.B)
			if last >= 0 {
				score += max(intensity-last, last-intensity)
			}
			last = intensity
		}
		if score <= best {
			best, cut = score, row
		}
	}
	return cut
}
