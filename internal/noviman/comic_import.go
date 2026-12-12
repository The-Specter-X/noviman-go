package noviman

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/image/webp"
)

const maxPanels = 2000

type panelSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}
type comicManifest struct {
	Folder string      `json:"folder"`
	Panels []panelSize `json:"panels"`
}

var comicFolder = regexp.MustCompile("^comics/[a-f0-9]{32}$")

func (p panelSize) valid() bool {
	return p.Width > 0 && p.Width <= 1080 && p.Height > 0 && p.Height <= 1600
}

func (m comicManifest) file(i int) string {
	return fmt.Sprintf("%s/%04d.webp", m.Folder, i+1)
}

// Validate the original static image and copy its exact bytes. There is no
// image encoder, resizing or splitting in the comic publishing path.
func stagePanel(src, dst string) (panelSize, error) {
	var p panelSize
	f, err := os.Open(src)
	if err != nil {
		return p, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return p, err
	}
	if !st.Mode().IsRegular() || st.Size() > 8<<20 || !simpleWebP(f, st.Size()) {
		return p, errors.New("expected a static VP8 or VP8L WebP without metadata, at most 8 MiB")
	}
	cfg, err := webp.DecodeConfig(f)
	if err != nil {
		return p, err
	}
	p = panelSize{cfg.Width, cfg.Height}
	if !p.valid() {
		return p, errors.New("split or resize this WebP locally to at most 1080 x 1600")
	}
	if _, err = webp.Decode(io.NewSectionReader(f, 0, st.Size())); err != nil {
		return p, err
	}
	return p, copyWebP(dst, f, st.Size())
}

var panelDigits = regexp.MustCompile("[0-9]+")

// Compare each digit run by significant length then value, including page
// zero. Fixed-width lengths cover any filename without parsing it as an int.
func panelOrderKey(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r >= '۰' && r <= '۹':
			return '0' + (r - '۰')
		case r >= '٠' && r <= '٩':
			return '0' + (r - '٠')
		}
		return r
	}, strings.ToLower(name))
	return panelDigits.ReplaceAllStringFunc(name, func(n string) string {
		n = strings.TrimLeft(n, "0")
		return fmt.Sprintf("%04d%s", len(n), n)
	})
}

func stageComic(input, output string) (comicManifest, error) {
	m := comicManifest{Folder: "comics/" + token()[:32]}
	entries, err := os.ReadDir(input)
	if err != nil {
		return m, err
	}
	var names []string
	for _, f := range entries {
		if strings.HasPrefix(f.Name(), ".") {
			continue
		}
		if !f.Type().IsRegular() || !strings.EqualFold(filepath.Ext(f.Name()), ".webp") {
			return m, fmt.Errorf("%s: only prepared WebP files are allowed", f.Name())
		}
		names = append(names, f.Name())
	}
	if len(names) == 0 || len(names) > maxPanels {
		return m, fmt.Errorf("expected 1 to %d WebP panels", maxPanels)
	}
	keys := make(map[string]string, len(names))
	for _, name := range names {
		keys[name] = panelOrderKey(name)
	}
	slices.SortStableFunc(names, func(a, b string) int {
		return strings.Compare(keys[a], keys[b])
	})
	root := filepath.Join(output, "comics")
	if err = os.MkdirAll(root, 0700); err != nil {
		return m, err
	}
	dest := filepath.Join(output, m.Folder)
	if err = os.Mkdir(dest, 0700); err != nil {
		return m, err
	}
	for i, name := range names {
		p, e := stagePanel(filepath.Join(input, name), filepath.Join(output, m.file(i)))
		if e != nil {
			os.RemoveAll(dest)
			return m, fmt.Errorf("%s: %w", name, e)
		}
		m.Panels = append(m.Panels, p)
	}
	return m, nil
}

// PrepareComic runs on the operator's machine without PostgreSQL or secrets.
// Only the comics/ subtree is uploaded to the protected download directory.
func PrepareComic(input, output string) error {
	if err := os.Mkdir(output, 0700); err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			os.RemoveAll(output)
		}
	}()
	m, err := stageComic(input, output)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(output, "manifest.json"), b, 0600); err != nil {
		return err
	}
	complete = true
	return nil
}

// RegisterComic accepts metadata from a trusted local operator. The schema
// cannot supply an origin, URL or arbitrary file path to the signer.
func (s *Store) RegisterComic(ctx context.Context, id int64, path string) (err error) {
	defer commandError(&err)
	if s.Config.ComicHost == nil {
		return errors.New("configure the Parspack comic origin and secret first")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > 256<<10 {
		return errors.New("invalid comic manifest file")
	}
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	var m comicManifest
	if err = d.Decode(&m); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF || !comicFolder.MatchString(m.Folder) || len(m.Panels) == 0 || len(m.Panels) > maxPanels {
		return errors.New("invalid comic manifest")
	}
	for _, p := range m.Panels {
		if !p.valid() {
			return errors.New("invalid comic panel size")
		}
	}
	s.publishComic(ctx, id, m, true)
	return nil
}

func (s *Store) ImportComic(ctx context.Context, id int64, input string) (err error) {
	defer commandError(&err)
	root := filepath.Join(s.Config.DataDir, "private")
	m, err := stageComic(input, root)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			os.RemoveAll(filepath.Join(root, m.Folder))
		}
	}()
	s.publishComic(ctx, id, m, false)
	committed = true
	return nil
}

func (s *Store) publishComic(ctx context.Context, id int64, m comicManifest, remote bool) {
	s.transaction(ctx, func(q queries) {
		novel := q.one("SELECT ch.novel_id FROM chapters ch JOIN translations t ON ch.id=t.chapter_id WHERE t.id=$1", id)["novel_id"]
		n := q.one("SELECT format FROM published_novels WHERE id=$1 FOR UPDATE", novel)
		require(n["format"] == "comic", 422, "only a comic series accepts panels")
		if remote {
			q.exec("SELECT pg_advisory_xact_lock(hashtextextended($1,0))", m.Folder)
			require(q.find("SELECT 1 FROM comic_segments WHERE file=$1 UNION ALL SELECT 1 FROM remote_removals WHERE filename=$1", m.file(0)) == nil, 409, "comic directory already used")
		}
		version := q.one("UPDATE translations SET version=version+1,updated_at=now() WHERE id=$1 RETURNING version", id)["version"]
		for i, p := range m.Panels {
			q.exec("INSERT INTO comic_segments(translation_id,revision,position,width,height,file,remote) VALUES($1,$2,$3,$4,$5,$6,$7)", id, version, i, p.Width, p.Height, m.file(i), remote)
		}
	})
}
