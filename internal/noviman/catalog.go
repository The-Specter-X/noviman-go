package noviman

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const published = "t.state='published' AND t.published_at<=CURRENT_TIMESTAMP"
const publicNovel = "n.published_at<=CURRENT_TIMESTAMP"
const chaptersOf = " FROM chapters ch JOIN translations t ON t.chapter_id=ch.id WHERE ch.novel_id=n.id AND " + published
const bookmarkCount = "(SELECT COUNT(*) FROM bookmarks b WHERE b.novel_id=n.id AND b.active=1)"
const novelFields = "n.id,n.slug,n.title,n.author,n.synopsis,n.cover,n.status,(SELECT COUNT(DISTINCT ch.id)" + chaptersOf + ") AS chapters,(SELECT MAX(ch.number)" + chaptersOf + ") AS latest_chapter,(SELECT AVG(score) FROM ratings WHERE novel_id=n.id) AS rating"
const novelQuery = "SELECT " + novelFields + " FROM novels n WHERE " + publicNovel
const variantJoins = " FROM translations t JOIN chapters ch ON t.chapter_id=ch.id JOIN novels n ON n.id=ch.novel_id JOIN `groups` g ON g.id=t.group_id"
const variants = variantJoins + " WHERE " + published + " AND " + publicNovel
const rankedVariants = variantJoins + " LEFT JOIN go_group_preferences gp ON gp.group_id=g.id AND gp.user_id=? WHERE " + published + " AND " + publicNovel

var statuses = map[string]string{"ongoing": "در حال انتشار", "completed": "پایان‌یافته", "hiatus": "وقفه در انتشار"}
var emoji = map[string]string{"like": "👍", "funny": "😂", "love": "❤️", "surprised": "😮", "angry": "😠", "sad": "😢"}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }
func (c *call) addGenres(ns []Row) {
	if len(ns) == 0 {
		return
	}
	byID := map[int64]Row{}
	ids := []any{}
	for _, n := range ns {
		n["genres"] = []string{}
		id := num(n["id"])
		byID[id] = n
		ids = append(ids, id)
	}
	for _, v := range c.rows("SELECT gn.novel_id,g.name FROM genre_novel gn JOIN genres g ON g.id=gn.genre_id WHERE gn.novel_id IN ("+marks(len(ids))+") ORDER BY g.name", ids...) {
		n := byID[num(v["novel_id"])]
		n["genres"] = append(n["genres"].([]string), str(v["name"]))
	}
}
func (c *call) novelPage(extra string, args []any, size int) Row {
	p := c.page(novelQuery+extra, args, size)
	c.addGenres(p["data"].([]Row))
	return p
}
func catalog(c *call) any {
	q := c.r.URL.Query()
	args := []any{}
	var filter strings.Builder
	if term := normalize(q.Get("q")); term != "" {
		require(utf8.RuneCountInString(term) <= 120, 422, "q")
		filter.WriteString(" AND n.search_text LIKE ? ESCAPE '!'")
		args = append(args, "%"+strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(term)+"%")
	}
	tags := append(append([]string{}, q["genre[]"]...), q["genre"]...)
	require(len(tags) <= 20, 422, "genre")
	for _, tag := range tags {
		filter.WriteString(" AND EXISTS(SELECT 1 FROM genre_novel WHERE genre_id=? AND novel_id=n.id)")
		args = append(args, integer(tag, "genre", 1, 1<<60))
	}
	if state := q.Get("status"); state != "" {
		require(statuses[state] != "", 422, "status")
		filter.WriteString(" AND n.status=?")
		args = append(args, state)
	}
	if q.Get("group") != "" || q.Get("min") != "" {
		filter.WriteString(" AND (SELECT COUNT(DISTINCT ch.id)" + chaptersOf)
		if v := q.Get("group"); v != "" {
			filter.WriteString(" AND t.group_id=?")
			args = append(args, integer(v, "group", 1, 1<<60))
		}
		minimum := int64(1)
		if v := q.Get("min"); v != "" {
			minimum = integer(v, "min", 1, 100000)
		}
		filter.WriteString(")>=?")
		args = append(args, minimum)
	}
	if q.Get("hide") == "1" && c.uid != 0 {
		filter.WriteString(" AND NOT EXISTS(SELECT 1 FROM bookmarks WHERE user_id=? AND novel_id=n.id AND active=1)")
		args = append(args, c.uid)
	}
	sort := map[string]string{"": "n.last_release_at DESC", "updated": "n.last_release_at DESC", "newest": "n.published_at DESC", "alphabet": "n.title", "popular": bookmarkCount + " DESC", "rating": "(SELECT (COALESCE(SUM(score),0)+140.0)/(COUNT(*)+20) FROM ratings WHERE novel_id=n.id) DESC"}[q.Get("sort")]
	require(sort != "", 422, "sort")
	size := 24
	if c.r.URL.Path == "/" {
		size = 20
	}
	return c.novelPage(filter.String()+" ORDER BY "+sort+",n.id", args, size)
}
func rankings(c *call) any {
	if !c.api && c.r.URL.Query().Get("type") == "groups" {
		return groupDirectory(c)
	}
	metrics := map[string]string{"readers": "(SELECT COUNT(DISTINCT p.user_id) FROM reading_progress p JOIN translations t ON p.translation_id=t.id JOIN chapters ch ON ch.id=t.chapter_id WHERE ch.novel_id=n.id AND p.completed_at IS NOT NULL) DESC", "buyers": "(SELECT COUNT(DISTINCT e.user_id) FROM entitlements e JOIN translations t ON e.translation_id=t.id JOIN chapters ch ON ch.id=t.chapter_id WHERE ch.novel_id=n.id) DESC", "oldest": "n.published_at", "newest": "n.published_at DESC", "alphabet": "n.title"}
	sort := metrics[c.r.URL.Query().Get("sort")]
	if sort == "" {
		sort = bookmarkCount + " DESC"
	}
	return c.novelPage(" ORDER BY "+sort+",n.id", nil, 20)
}
func filters(c *call) any {
	return Row{"genres": c.rows("SELECT id,name FROM genres ORDER BY name"), "groups": c.rows("SELECT id,name FROM `groups` ORDER BY name"), "statuses": statuses}
}
func detail(c *call) any {
	n := c.one(novelQuery+" AND n.id=?", c.id())
	c.addGenres([]Row{n})
	return n
}
func group(c *call) any {
	g := c.one("SELECT id,slug,name,bio FROM `groups` WHERE id=?", c.id())
	p := c.novelPage(" AND EXISTS(SELECT 1 FROM projects WHERE novel_id=n.id AND group_id=?) ORDER BY n.id", []any{c.id()}, 24)
	for k, v := range g {
		p[k] = v
	}
	p["following"] = c.find("SELECT id FROM follows WHERE group_id=? AND user_id=?", c.id(), c.uid) != nil
	return p
}
func library(c *call) any {
	return c.novelPage(" AND EXISTS(SELECT 1 FROM bookmarks WHERE user_id=? AND active=1 AND novel_id=n.id) ORDER BY n.title,n.id", []any{c.uid}, 24)
}
func owned(c *call) any    { return releasePage(c, true) }
func releases(c *call) any { return releasePage(c, false) }
func releasePage(c *call, onlyOwned bool) Row {
	sql := "SELECT t.id AS translation,t.group_id,ch.id AS chapter_id,ch.number,g.name AS `group`,t.title,t.coin_price AS price,n.id AS novel_id" + variants
	args := []any{}
	if onlyOwned {
		sql += " AND EXISTS(SELECT 1 FROM entitlements WHERE user_id=? AND translation_id=t.id)"
		args = append(args, c.uid)
	}
	p := c.page(sql+" ORDER BY t.published_at DESC,t.id DESC", args, 24)
	rows := p["data"].([]Row)
	byID := map[int64]Row{}
	ids := []any{}
	for _, v := range rows {
		id := num(v["novel_id"])
		if _, ok := byID[id]; !ok {
			byID[id] = nil
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		ns := c.rows(novelQuery+" AND n.id IN ("+marks(len(ids))+")", ids...)
		c.addGenres(ns)
		for _, n := range ns {
			byID[num(n["id"])] = n
		}
	}
	for _, v := range rows {
		v["novel"] = byID[num(v["novel_id"])]
	}
	return p
}
func chapters(c *call) any {
	id := c.id()
	c.one("SELECT id FROM novels WHERE id=? AND published_at<=CURRENT_TIMESTAMP", id)
	selector := ""
	args := []any{id}
	q := c.r.URL.Query()
	sort := "ASC"
	adjacent := false
	if !c.api && q.Get("order") != "oldest" {
		sort = "DESC"
	}
	for _, k := range []string{"number", "translation", "after", "before"} {
		if v := q.Get(k); v != "" {
			n := integer(v, k, 0, 1<<60)
			switch k {
			case "number":
				selector += " AND ch.number=?"
			case "translation":
				selector += " AND t.id=?"
			case "after":
				selector += " AND ch.number>?"
				sort = "ASC"
				adjacent = true
			case "before":
				selector += " AND ch.number<?"
				sort = "DESC"
				adjacent = true
			}
			args = append(args, n)
		}
	}
	sql := "SELECT DISTINCT ch.id,ch.number FROM chapters ch JOIN translations t ON t.chapter_id=ch.id WHERE ch.novel_id=? AND " + published + selector + " ORDER BY ch.number " + sort
	size := 40
	if !c.api {
		size = 100
	}
	var list []Row
	more := false
	if adjacent {
		list = c.rows(sql+" LIMIT 1", args...)
	} else {
		p := c.page(sql, args, size)
		list = p["data"].([]Row)
		more = p["more"].(bool)
	}
	return Row{"data": c.variantList(list, sort), "more": more}
}
func (c *call) variantList(chs []Row, sort string) []Row {
	if len(chs) == 0 {
		return []Row{}
	}
	args := []any{c.uid, c.uid, c.uid}
	for _, ch := range chs {
		args = append(args, ch["id"])
	}
	sql := "SELECT t.id,ch.id AS chapter_id,ch.number,g.name AS `group`,t.group_id,t.title,t.coin_price AS price,EXISTS(SELECT 1 FROM entitlements e WHERE e.translation_id=t.id AND e.user_id=?) AS owned,EXISTS(SELECT 1 FROM reading_progress rp WHERE rp.translation_id=t.id AND rp.user_id=? AND (rp.opened_at IS NOT NULL OR rp.completed_at IS NOT NULL)) AS was_opened" + rankedVariants + " AND ch.id IN (" + marks(len(chs)) + ") ORDER BY ch.number " + sort + "," + preferenceOrder + groupOrder
	rows := c.rows(sql, args...)
	for _, r := range rows {
		r["owned"] = flag(r["owned"])
		r["read"] = flag(r["was_opened"])
		delete(r, "was_opened")
	}
	return rows
}
func (c *call) admission(id int64) Row {
	r := c.one("SELECT t.id,t.title,t.version,t.coin_price,ch.id AS chapter_id,ch.novel_id,ch.number,EXISTS(SELECT 1 FROM entitlements e WHERE e.user_id=? AND e.translation_id=t.id) AS owned"+variants+" AND t.id=?", c.uid, id)
	require(num(r["coin_price"]) == 0 || flag(r["owned"]), 403, "این ترجمه قفل است")
	return r
}
func content(c *call) any {
	var out Row
	c.atomic(func() {
		id := c.id()
		r := c.admission(id)
		out = Row{"id": id, "revision": r["version"]}
		if c.api && c.r.URL.Query().Get("navigation") == "1" {
			prev := c.find("SELECT ch.id,ch.number"+variants+" AND n.id=? AND ch.number<? ORDER BY ch.number DESC LIMIT 1", r["novel_id"], r["number"])
			next := c.find("SELECT ch.id,ch.number"+variants+" AND n.id=? AND ch.number>? ORDER BY ch.number LIMIT 1", r["novel_id"], r["number"])
			chapters := []Row{}
			for _, ch := range []Row{prev, next} {
				if ch != nil {
					chapters = append(chapters, ch)
				}
			}
			before, after := []Row{}, []Row{}
			for _, v := range c.variantList(chapters, "ASC") {
				if num(v["number"]) < num(r["number"]) {
					before = append(before, v)
				} else {
					after = append(after, v)
				}
			}
			out["neighbors"] = Row{"before": before, "after": after}
		}
		ss := c.rows("SELECT id,width,height FROM mobile_comic_segments WHERE translation_id=? AND revision=? ORDER BY position", id, r["version"])
		if len(ss) > 0 {
			require(!c.api || c.r.URL.Query().Get("format") == "segments", 406, "نمایش کمیک پشتیبانی نمی‌شود")
			out["segments"] = ss
		} else {
			out["body"] = c.one("SELECT body FROM translations WHERE id=?", id)["body"]
		}
		if c.uid != 0 {
			c.exec("INSERT INTO go_read_visits(user_id,translation_id,created_at) VALUES(?,?,?)", c.uid, id, now())
		}
	})
	return out
}
func segment(c *call) any {
	var f string
	c.atomic(func() {
		r := c.admission(c.id())
		require(str(r["version"]) == c.r.PathValue("revision"), 404, "نسخهٔ نامعتبر")
		f = str(c.one("SELECT file FROM mobile_comic_segments WHERE id=? AND translation_id=? AND revision=?", c.r.PathValue("segment"), c.id(), r["version"])["file"])
	})
	return c.media("private", f)
}
func (c *call) media(dir, name string) fileBody {
	require(filepath.IsLocal(name), 404, "یافت نشد")
	root, e := os.OpenRoot(filepath.Join(c.s.Config.DataDir, dir))
	if os.IsNotExist(e) {
		panic(failure{404, "یافت نشد"})
	}
	check(e)
	defer root.Close()
	b, e := root.ReadFile(name)
	if os.IsNotExist(e) {
		panic(failure{404, "یافت نشد"})
	}
	check(e)
	return fileBody{b, "image/webp"}
}
func (c *call) webNovel() Row {
	n := c.one(novelQuery+" AND n.slug=?", c.r.PathValue("slug"))
	c.r.SetPathValue("id", str(n["id"]))
	return n
}
func novelURL(n Row) string { return "/novels/" + str(n["slug"]) }
func chapterURL(n Row, id, group any) string {
	u := fmt.Sprintf("%s/chapter/%v", novelURL(n), id)
	if group != nil {
		u += "?group=" + str(group)
	}
	return u
}
