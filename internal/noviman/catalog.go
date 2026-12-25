package noviman

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

const published = "t.state='published' AND t.published_at<=statement_timestamp()"
const publicNovel = "n.visibility='active' AND n.published_at<=statement_timestamp()"
const popularBooks = "SELECT novel_id, count(*) AS score FROM bookmarks WHERE active"
const readersByNovel = "SELECT ch.novel_id, count(DISTINCT p.user_id) AS score FROM reading_progress p JOIN translations t ON t.id=p.translation_id JOIN chapters ch ON ch.id=t.chapter_id WHERE p.completed_at IS NOT NULL"
const buyersByNovel = "SELECT ch.novel_id, count(DISTINCT e.user_id) AS score FROM entitlements e JOIN translations t ON t.id=e.translation_id JOIN chapters ch ON ch.id=t.chapter_id"
const ratingsByNovel = "SELECT novel_id, (sum(score)+140.0)/(count(*)+20) AS score FROM ratings"
const novelFields = "n.id,n.slug,n.title,n.author,n.synopsis,n.cover,n.status,n.format"
const novelQuery = "SELECT " + novelFields + " FROM novels n WHERE " + publicNovel
const variantJoins = " FROM translations t JOIN chapters ch ON t.chapter_id=ch.id JOIN novels n ON n.id=ch.novel_id JOIN translation_groups g ON g.id=t.group_id"
const variants = variantJoins + " WHERE " + published + " AND " + publicNovel
const rankedVariants = variantJoins + " LEFT JOIN group_preferences gp ON gp.group_id=g.id AND gp.user_id=$1 WHERE " + published + " AND " + publicNovel

var statuses = map[string]string{"ongoing": "در حال انتشار", "completed": "پایان‌یافته", "hiatus": "وقفه در انتشار"}
var emoji = map[string]string{"like": "👍", "funny": "😂", "love": "❤️", "surprised": "😮", "angry": "😠", "sad": "😢"}

// Reader inputs may mix Persian, Arabic-Indic and Latin digits. Keep
// identifiers, passwords and other protocol fields strictly unchanged.
func readerNumber(value string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '۰' && r <= '۹':
			return '0' + (r - '۰')
		case r >= '٠' && r <= '٩':
			return '0' + (r - '٠')
		}
		return r
	}, strings.TrimSpace(value))
}

// Each optional condition adds exactly one positional argument.
func bind(args *[]any, value any) string {
	*args = append(*args, value)
	return "$" + strconv.Itoa(len(*args))
}

// Only compute statistics for the visible page. Several translators may
// publish the same chapter, which must count exactly once.
func (c *call) enrichNovels(ns []Row) {
	if len(ns) == 0 {
		return
	}
	byID := map[int64]Row{}
	ids := []int64{}
	for _, n := range ns {
		n["genres"] = []string{}
		id := num(n["id"])
		byID[id] = n
		ids = append(ids, id)
	}
	for _, r := range c.rows(`
		SELECT wanted.id, stats.chapters, stats.latest_chapter,
			(SELECT avg(score)::double precision FROM ratings WHERE novel_id=wanted.id) AS rating,
			(SELECT json_agg(g.name ORDER BY g.name) FROM genre_novel gn JOIN genres g ON g.id=gn.genre_id
				WHERE gn.novel_id=wanted.id) AS genres
		FROM unnest($1::bigint[]) AS wanted(id)
		CROSS JOIN LATERAL (
			SELECT count(*) AS chapters, max(ch.number) AS latest_chapter
			FROM chapters ch WHERE ch.novel_id=wanted.id AND EXISTS
				(SELECT 1 FROM translations t WHERE t.chapter_id=ch.id AND `+published+`)
		) AS stats`, ids) {
		n := byID[num(r["id"])]
		n["chapters"], n["latest_chapter"], n["rating"] = r["chapters"], r["latest_chapter"], r["rating"]
		if data := r["genres"]; data != nil {
			var names []string
			check(json.Unmarshal([]byte(str(data)), &names))
			n["genres"] = names
		}
	}
}

// Aggregate each ranking once. An outer join keeps books without activity in
// the result, including the seven-point prior for unrated books.
func scoredNovels(aggregate string) string {
	return "SELECT " + novelFields + " FROM novels n LEFT JOIN (" + aggregate + " GROUP BY 1) metric ON metric.novel_id=n.id WHERE " + publicNovel
}
func (c *call) novelPage(query string, args []any, size int) Row {
	p := c.page(query, args, size)
	c.enrichNovels(p["data"].([]Row))
	return p
}
func catalog(c *call) any {
	q := c.r.URL.Query()
	args := []any{}
	var filter strings.Builder
	if term := normalize(q.Get("q")); term != "" {
		require(utf8.RuneCountInString(term) <= 120, 422, "q")
		filter.WriteString(" AND n.search_text LIKE " + bind(&args, searchPattern(term)) + " ESCAPE '!'")
	}
	tags := append(append([]string{}, q["genre[]"]...), q["genre"]...)
	require(len(tags) <= 20, 422, "genre")
	for _, tag := range tags {
		filter.WriteString(" AND EXISTS(SELECT 1 FROM genre_novel WHERE genre_id=" + bind(&args, integer(tag, "genre", 1, 1<<60)) + " AND novel_id=n.id)")
	}
	if state := q.Get("status"); state != "" {
		require(statuses[state] != "", 422, "status")
		filter.WriteString(" AND n.status=" + bind(&args, state))
	}
	if q.Get("group") != "" || q.Get("min") != "" {
		// Stop once the requested number of distinct chapters exists.
		filter.WriteString(" AND EXISTS (SELECT 1 FROM chapters ch WHERE ch.novel_id=n.id AND EXISTS (SELECT 1 FROM translations t WHERE t.chapter_id=ch.id AND " + published)
		if v := q.Get("group"); v != "" {
			filter.WriteString(" AND t.group_id=" + bind(&args, integer(v, "group", 1, 1<<60)))
		}
		minimum := int64(1)
		if v := q.Get("min"); v != "" {
			minimum = integer(readerNumber(v), "min", 1, 100000)
		}
		filter.WriteString(") OFFSET " + bind(&args, minimum-1) + ")")
	}
	if q.Get("hide") == "1" && c.uid != 0 {
		filter.WriteString(" AND NOT EXISTS(SELECT 1 FROM bookmarks WHERE user_id=" + bind(&args, c.uid) + " AND novel_id=n.id AND active)")
	}
	query, sort := novelQuery, "n.last_release_at DESC NULLS LAST"
	switch q.Get("sort") {
	case "", "updated":
	case "newest":
		sort = "n.published_at DESC"
	case "alphabet":
		sort = "n.title"
	case "popular":
		query, sort = scoredNovels(popularBooks), "metric.score DESC NULLS LAST"
	case "rating":
		query, sort = scoredNovels(ratingsByNovel), "COALESCE(metric.score,7) DESC"
	default:
		panic(failure{422, "sort"})
	}
	size := 24
	if c.r.URL.Path == "/" {
		size = 20
	}
	return c.novelPage(query+filter.String()+" ORDER BY "+sort+",n.id", args, size)
}
func rankings(c *call) any {
	if !c.api && c.r.URL.Query().Get("type") == "groups" {
		return groupDirectory(c)
	}
	query, sort := novelQuery, "metric.score DESC NULLS LAST"
	switch c.r.URL.Query().Get("sort") {
	case "oldest":
		sort = "n.published_at"
	case "newest":
		sort = "n.published_at DESC"
	case "alphabet":
		sort = "n.title"
	case "readers":
		query = scoredNovels(readersByNovel)
	case "buyers":
		query = scoredNovels(buyersByNovel)
	default:
		query = scoredNovels(popularBooks)
	}
	return c.novelPage(query+" ORDER BY "+sort+",n.id", nil, 20)
}
func filters(c *call) any {
	return Row{"genres": c.rows("SELECT id,name FROM genres ORDER BY name"), "groups": c.rows("SELECT id,name FROM translation_groups ORDER BY name"), "statuses": statuses}
}
func detail(c *call) any {
	n := c.one(novelQuery+" AND n.id=$1", c.id())
	c.enrichNovels([]Row{n})
	return n
}
func group(c *call) any {
	g := c.one("SELECT id,slug,name,bio FROM translation_groups WHERE id=$1", c.id())
	p := c.novelPage(novelQuery+" AND EXISTS(SELECT 1 FROM projects WHERE novel_id=n.id AND group_id=$1) ORDER BY n.id", []any{c.id()}, 24)
	for k, v := range g {
		p[k] = v
	}
	p["following"] = c.find("SELECT id FROM follows WHERE group_id=$1 AND user_id=$2", c.id(), c.uid) != nil
	return p
}
func library(c *call) any {
	return c.novelPage(novelQuery+" AND EXISTS(SELECT 1 FROM bookmarks WHERE user_id=$1 AND active AND novel_id=n.id) ORDER BY n.title,n.id", []any{c.uid}, 24)
}
func owned(c *call) any    { return releasePage(c, true) }
func releases(c *call) any { return releasePage(c, false) }
func releasePage(c *call, onlyOwned bool) Row {
	sql := "SELECT t.id AS translation,t.group_id,ch.id AS chapter_id,ch.number,g.name AS \"group\",t.title,t.coin_price AS price,n.id AS novel_id" + variants
	args := []any{}
	if onlyOwned {
		sql += " AND EXISTS(SELECT 1 FROM entitlements WHERE user_id=$1 AND translation_id=t.id)"
		args = append(args, c.uid)
	}
	p := c.page(sql+" ORDER BY t.published_at DESC,t.id DESC", args, 24)
	rows := p["data"].([]Row)
	byID := map[int64]Row{}
	ids := []int64{}
	for _, v := range rows {
		id := num(v["novel_id"])
		if _, ok := byID[id]; !ok {
			byID[id] = nil
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		ns := c.rows(novelQuery+" AND n.id = ANY($1)", ids)
		c.enrichNovels(ns)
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
	c.one("SELECT id FROM published_novels WHERE id=$1", id)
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
			if k == "number" {
				v = readerNumber(v)
			}
			n := integer(v, k, 0, 1<<60)
			param := bind(&args, n)
			switch k {
			case "number":
				selector += " AND ch.number=" + param
			case "translation":
				selector += " AND t.id=" + param
			case "after":
				selector += " AND ch.number>" + param
				sort = "ASC"
				adjacent = true
			case "before":
				selector += " AND ch.number<" + param
				sort = "DESC"
				adjacent = true
			}
		}
	}
	sql := "SELECT ch.id,ch.number FROM chapters ch WHERE ch.novel_id=$1 AND EXISTS (SELECT 1 FROM translations t WHERE t.chapter_id=ch.id AND " + published + selector + ") ORDER BY ch.number " + sort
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
	ids := make([]int64, 0, len(chs))
	for _, ch := range chs {
		ids = append(ids, num(ch["id"]))
	}
	// Count followers once per group in this page, regardless of how
	// many of the requested chapters the group translated.
	sql := `WITH visible AS MATERIALIZED (
		SELECT t.id,ch.id AS chapter_id,ch.number,g.name AS "group",t.group_id,
			t.title,t.coin_price AS price,gp.position,
			EXISTS(SELECT 1 FROM entitlements e WHERE e.translation_id=t.id AND e.user_id=$1) AS owned,
			EXISTS(SELECT 1 FROM reading_progress rp WHERE rp.translation_id=t.id AND rp.user_id=$1
				AND (rp.opened_at IS NOT NULL OR rp.completed_at IS NOT NULL)) AS was_opened` +
		rankedVariants + ` AND ch.id = ANY($2)
	), popularity AS MATERIALIZED (
		SELECT team.group_id, (SELECT count(*) FROM follows f WHERE f.group_id=team.group_id) AS followers
		FROM (SELECT DISTINCT group_id FROM visible) team
	)
	SELECT v.id,v.chapter_id,v.number,v."group",v.group_id,v.title,v.price,v.owned,v.was_opened
	FROM visible v JOIN popularity p USING(group_id)
	ORDER BY v.number ` + sort + `, v.position NULLS LAST,p.followers DESC,v."group",v.group_id`
	rows := c.rows(sql, c.uid, ids)
	for _, r := range rows {
		r["owned"] = flag(r["owned"])
		r["read"] = flag(r["was_opened"])
		delete(r, "was_opened")
	}
	return rows
}
func (c *call) admission(id int64) Row {
	scope := variants
	if (c.name == "reviewTranslation" || c.name == "reviewSegment") && c.can("series") {
		scope = variantJoins + " WHERE " + published + " AND n.visibility IN ('active','suspended')"
	}
	r := c.one("SELECT t.id,t.title,t.version,t.coin_price,ch.id AS chapter_id,ch.novel_id,ch.number,EXISTS(SELECT 1 FROM entitlements e WHERE e.user_id=$1 AND e.translation_id=t.id) AS owned"+scope+" AND t.id=$2", c.uid, id)
	require(num(r["coin_price"]) == 0 || flag(r["owned"]) || c.staffReader(), 403, "این ترجمه قفل است")
	return r
}
func content(c *call) any {
	var out Row
	c.atomic(func() {
		id := c.id()
		r := c.admission(id)
		out = Row{"id": id, "revision": r["version"]}
		if c.api && c.r.URL.Query().Get("navigation") == "1" {
			prev := c.find("SELECT ch.id,ch.number"+variants+" AND n.id=$1 AND ch.number<$2 ORDER BY ch.number DESC LIMIT 1", r["novel_id"], r["number"])
			next := c.find("SELECT ch.id,ch.number"+variants+" AND n.id=$1 AND ch.number>$2 ORDER BY ch.number LIMIT 1", r["novel_id"], r["number"])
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
		ss := c.panelManifest(id, r["version"])
		if len(ss) > 0 {
			require(!c.api || c.r.URL.Query().Get("format") == "segments", 406, "نمایش کمیک پشتیبانی نمی‌شود")
			out["segments"] = ss
		} else {
			current := c.find("SELECT body FROM translations WHERE id=$1 AND version=$2", id, r["version"])
			require(current != nil, 409, "نسخهٔ فصل تغییر کرده است. دوباره تلاش کنید")
			out["body"] = current["body"]
		}
		if c.staffReader() {
			audit(c.queries, c.uid, "staff.read", id, Row{"revision": r["version"]})
		} else if c.uid != 0 {
			if c.api {
				out["position"] = snapshot(c.find("SELECT percent,completed_at,anchor_version,anchor FROM reading_progress WHERE user_id=$1 AND translation_id=$2", c.uid, id))
			}
			c.exec("INSERT INTO read_visits(user_id,translation_id,created_at) VALUES($1,$2,$3)", c.uid, id, now())
		}
	})
	return out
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
	n := c.one("SELECT id,title,slug FROM published_novels WHERE slug=$1", c.r.PathValue("slug"))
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
