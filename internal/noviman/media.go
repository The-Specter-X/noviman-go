package noviman

import (
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/HugoSmits86/nativewebp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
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

// A prepared comic panel may have a single VP8 or VP8L image chunk.
// Reject animations, metadata and trailing data instead of rewriting them.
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
