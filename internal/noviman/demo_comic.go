package noviman

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
)

// DemoComic installs the same three-page local fixture used by the mobile reader.
func (s *Store) DemoComic(ctx context.Context) (err error) {
	defer commandError(&err)
	require(!s.Config.Production, 403, "demo comics require local mode")
	prefix := "mobile-demo/" + token()
	dir := filepath.Join(s.Config.DataDir, "private", prefix)
	committed := false
	defer func() {
		if !committed {
			os.RemoveAll(dir)
		}
	}()
	s.transaction(ctx, func(q queries) {
		q.exec("SELECT pg_advisory_xact_lock(779110821)")
		novel := q.find("SELECT id FROM novels WHERE slug='mobile-demo-comic'")
		if novel == nil {
			novel = Row{"id": q.insert("INSERT INTO novels(slug,title,author,synopsis,search_text,published_at,last_release_at) VALUES('mobile-demo-comic',$1,$2,$3,$4,$5,$6)", "آخرین نور · کمیک", "نویمَن", "سه تصویر از سفر شبانه در کوهستان.", "آخرین نور کمیک", now(), now())}
		}
		markComic(q, novel["id"])
		group := q.find("SELECT id FROM translation_groups WHERE slug='mobile-demo-studio'")
		if group == nil {
			group = Row{"id": q.insert("INSERT INTO translation_groups(slug,name,bio) VALUES('mobile-demo-studio',$1,$2)", "استودیوی کمیک", "نمونهٔ آزمایشی")}
		}
		if q.find("SELECT id FROM projects WHERE novel_id=$1 AND group_id=$2", novel["id"], group["id"]) == nil {
			q.exec("INSERT INTO projects(novel_id,group_id) VALUES($1,$2)", novel["id"], group["id"])
		}
		ch := q.find("SELECT id FROM chapters WHERE novel_id=$1 AND number=1", novel["id"])
		if ch == nil {
			ch = Row{"id": q.insert("INSERT INTO chapters(novel_id,number) VALUES($1,1)", novel["id"])}
		}
		t := q.find("SELECT id,version FROM translations WHERE chapter_id=$1 AND group_id=$2", ch["id"], group["id"])
		if t == nil {
			t = Row{"id": q.insert("INSERT INTO translations(chapter_id,group_id,title,body,state,published_at) VALUES($1,$2,$3,'','published',$4)", ch["id"], group["id"], "سفر شبانه", now()), "version": 1}
		}
		if q.find("SELECT id FROM comic_segments WHERE translation_id=$1 AND revision=$2 LIMIT 1", t["id"], t["version"]) != nil {
			return
		}
		check(os.MkdirAll(dir, 0700))
		for i := range 3 {
			file := fmt.Sprintf("%s/%d.webp", prefix, i)
			check(saveWebP(filepath.Join(s.Config.DataDir, "private", file), demoPanel(i)))
			q.exec("INSERT INTO comic_segments(translation_id,revision,position,width,height,file) VALUES($1,$2,$3,600,800,$4)", t["id"], t["version"], i, file)
		}
	})
	committed = true
	return nil
}
func demoPanel(i int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 600, 800))
	sky := color.RGBA{uint8(28 + i*16), 24, uint8(58 + i*15), 255}
	moon := color.RGBA{250, 216, 161, 255}
	for x := 0; x < 600; x++ {
		ridge := 320 + (x+i*35)%260
		if ridge > 450 {
			ridge = 900 - ridge
		}
		for y := 0; y < 800; y++ {
			c := sky
			dx, dy := x-(170+i*80), y-180
			if dx*dx+dy*dy <= 48*48 {
				c = moon
			}
			for layer := range 3 {
				if y >= ridge+layer*90 {
					c = color.RGBA{uint8(88 - layer*25), uint8(70 - layer*20), uint8(116 - layer*30), 255}
				}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}
