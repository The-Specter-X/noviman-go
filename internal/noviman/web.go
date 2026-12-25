package noviman

import (
	"net/http"
	"strings"
	"time"
)

func (c *call) saved() any {
	if strings.Contains(c.r.Header.Get("Accept"), "application/json") {
		return fileBody{[]byte("{\"saved\":true}"), "application/json"}
	}
	return nil
}
func webProgress(c *call) any { position(c); return c.saved() }
func settings(c *call) any {
	theme := c.choice("theme", "purple", "black", "white", "sepia")
	size := c.int("font_size", 16, 32)
	c.exec("UPDATE users SET preferences=$1 WHERE id=$2", jsonString(Row{"theme": theme, "font_size": size}), c.uid)
	return c.saved()
}
func emptyPage(c *call) any               { return Row{} }
func webNovelAction(fn endpoint) endpoint { return func(c *call) any { c.webNovel(); return fn(c) } }
func webGroup(fn endpoint) endpoint {
	return func(c *call) any {
		g := c.one("SELECT id FROM translation_groups WHERE slug=$1", c.r.PathValue("slug"))
		c.r.SetPathValue("id", str(g["id"]))
		return fn(c)
	}
}
func webTicket(c *call) any {
	t := c.one("SELECT id FROM tickets WHERE reference=$1", c.r.PathValue("ref"))
	c.r.SetPathValue("id", str(t["id"]))
	return tickets(c)
}
func webRemove(c *call) any {
	require(str(c.form["_method"]) == "DELETE", 405, "روش نامعتبر")
	return removeComment(c)
}
func commentImage(c *call) any {
	f := "comments/" + c.r.PathValue("file")
	r := c.one("SELECT co.translation_id FROM comments co JOIN novels n ON n.id=co.novel_id WHERE "+visibleComment+" AND co.image=$1 LIMIT 1", f)
	if r["translation_id"] != nil {
		c.admission(num(r["translation_id"]))
	}
	return c.media("public", f)
}
func storePage(c *call) any {
	return Row{"packages": c.rows("SELECT id,name,coins FROM coin_packages ORDER BY coins")}
}
func checkout(c *call) any {
	c.one("SELECT id FROM coin_packages WHERE id=$1", c.id())
	return Row{"title": "پرداخت", "message": "پرداخت هنوز فعال نیست."}
}
func unlock(c *call) any {
	t := c.one("SELECT n.slug,ch.id,t.group_id"+variants+" AND t.id=$1", c.id())
	return redirect(chapterURL(t, t["id"], t["group_id"]))
}
func webAccount(c *call) any {
	p := account(c).(Row)
	p["mfaReady"] = c.find("SELECT 1 FROM staff_mfa WHERE user_id=$1", c.uid) != nil
	p["setupEnabled"] = len(c.s.Config.MFAKey) > 0
	p["publisher"] = c.user["role"] == "admin" || c.find("SELECT group_id FROM group_user WHERE user_id=$1 LIMIT 1", c.uid) != nil
	return p
}
func webWallet(c *call) any { p := wallet(c).(Row); p["owned"] = owned(c).(Row)["data"]; return p }
func browse(c *call) any    { p := catalog(c).(Row); p["options"] = filters(c); return p }
func webRankings(c *call) any {
	p := rankings(c).(Row)
	p["groupList"] = c.r.URL.Query().Get("type") == "groups"
	return p
}
func home(c *call) any {
	p := catalog(c).(Row)
	period := c.r.URL.Query().Get("period")
	sql := popularBooks
	args := []any{}
	if period != "all" {
		days := 7
		if period == "month" {
			days = 30
		}
		sql += " AND created_at>=$1"
		args = append(args, time.Now().UTC().AddDate(0, 0, -days))
	}
	// The ranking only needs the cover and byline. Avoid counting chapters
	// and aggregating ratings for every sidebar entry.
	p["popular"] = c.rows("SELECT n.slug,n.title,n.author,n.cover FROM novels n LEFT JOIN ("+sql+" GROUP BY 1) metric ON metric.novel_id=n.id WHERE "+publicNovel+" ORDER BY metric.score DESC NULLS LAST,n.id DESC LIMIT 10", args...)
	for i, n := range p["popular"].([]Row) {
		n["rank"] = i + 1
	}
	if books := p["data"].([]Row); len(books) > 0 && c.pageNumber() == 1 {
		p["spotlight"] = books[0]
	}
	byID := map[int64]Row{}
	ids := []int64{}
	for _, n := range p["data"].([]Row) {
		ids = append(ids, num(n["id"]))
		byID[num(n["id"])] = n
		n["recent"] = []Row{}
	}
	if len(ids) > 0 {
		sql := "SELECT * FROM (SELECT n.id AS novel_id,n.slug,ch.id AS chapter_id,ch.number,t.group_id,g.name AS \"group\",ROW_NUMBER() OVER(PARTITION BY n.id ORDER BY t.published_at DESC,t.id DESC) AS rn" + variants + " AND n.id = ANY($1)) ranked WHERE rn<=9 ORDER BY novel_id,rn"
		for _, r := range c.rows(sql, ids) {
			n := byID[num(r["novel_id"])]
			r["url"] = chapterURL(n, r["chapter_id"], r["group_id"])
			n["recent"] = append(n["recent"].([]Row), r)
		}
	}
	return p
}
func (c *call) preferred(n Row) string {
	if v := c.r.URL.Query().Get("group"); v != "" {
		return v
	}
	if c.uid != 0 {
		if v := c.find("SELECT group_id FROM bookmarks WHERE user_id=$1 AND novel_id=$2", c.uid, n["id"]); v["group_id"] != nil {
			return str(v["group_id"])
		}
	}
	if ck, e := c.r.Cookie("group_" + str(n["id"])); e == nil {
		return ck.Value
	}
	return ""
}
func preference(c *call) any {
	n := c.webNovel()
	g := c.int("group", 1, 1<<60)
	c.one("SELECT id FROM projects WHERE novel_id=$1 AND group_id=$2", n["id"], g)
	dest := novelURL(n) + "?group=" + str(g)
	if ch := str(c.form["chapter"]); ch != "" {
		c.one("SELECT id FROM chapters WHERE novel_id=$1 AND id=$2", n["id"], ch)
		dest = chapterURL(n, ch, g)
	}
	if c.form["remember"] != nil && c.boolean("remember") {
		if c.uid != 0 {
			c.atomic(func() { c.lockUser(c.uid); c.writeBookmark(n["id"], Row{"group_id": g}) })
		}
		http.SetCookie(c.w, &http.Cookie{Name: "group_" + str(n["id"]), Value: str(g), Path: "/", HttpOnly: true, Secure: c.s.Config.Production, SameSite: http.SameSiteLaxMode, MaxAge: 30 * 86400})
	}
	return redirect(dest)
}
func webDetail(c *call) any {
	n := c.one(novelQuery+" AND n.slug=$1", c.r.PathValue("slug"))
	c.r.SetPathValue("id", str(n["id"]))
	c.enrichNovels([]Row{n})
	p := chapters(c).(Row)
	p["novel"] = n
	p["preferred"] = c.preferred(n)
	c.webDiscussion(p)
	p["groups"] = c.rows("SELECT g.id,g.name FROM translation_groups g JOIN projects p ON p.group_id=g.id WHERE p.novel_id=$1 ORDER BY g.name", n["id"])
	if c.uid != 0 {
		b := bookmark(c).(Row)
		p["bookmark"] = b
		if id := b["last_translation"]; id != nil {
			t := c.find("SELECT ch.id,t.group_id"+variants+" AND t.id=$1", id)
			if t != nil {
				p["resume"] = chapterURL(n, t["id"], t["group_id"])
			}
		}
	}
	return p
}
func jump(c *call) any {
	n := c.webNovel()
	number := integer(readerNumber(c.r.URL.Query().Get("number")), "number", 1, 100000)
	ch := c.one("SELECT ch.id"+variants+" AND n.id=$1 AND ch.number=$2 LIMIT 1", n["id"], number)
	return redirect(chapterURL(n, ch["id"], nullable(c.preferred(n))))
}
func webChapter(c *call) any {
	n := c.webNovel()
	ch := c.one("SELECT id,number FROM chapters WHERE id=$1 AND novel_id=$2", c.r.PathValue("chapter"), n["id"])
	list := c.variantList([]Row{ch}, "ASC")
	require(len(list) > 0, 404, "فصل منتشر نشده است")
	pref := c.preferred(n)
	p := Row{"novel": n, "chapter": ch, "variants": list, "preferred": pref}
	var t Row
	for _, v := range list {
		if str(v["group_id"]) == pref || pref == "" && len(list) == 1 {
			t = v
			break
		}
	}
	if t == nil {
		return p
	}
	p["translation"] = t
	p["allowed"] = num(t["price"]) == 0 || flag(t["owned"]) || c.staffReader()
	if p["allowed"] == true {
		c.r.SetPathValue("id", str(t["id"]))
		p["content"] = content(c)
		if c.uid != 0 {
			p["position"] = snapshot(c.find("SELECT percent,completed_at,anchor_version,anchor FROM reading_progress WHERE user_id=$1 AND translation_id=$2", c.uid, t["id"]))
		}
		p["preferences"] = jsonMap(c.user["preferences"])
	}
	for _, side := range []string{"prevChapter", "nextChapter"} {
		op, order := "<", "DESC"
		if side == "nextChapter" {
			op, order = ">", "ASC"
		}
		adj := c.find("SELECT ch.id"+variants+" AND n.id=$1 AND ch.number"+op+"$2 ORDER BY ch.number "+order+" LIMIT 1", n["id"], ch["number"])
		if adj != nil {
			p[side] = chapterURL(n, adj["id"], t["group_id"])
		}
	}
	if p["allowed"] == true && c.r.URL.Query().Has("comments_page") {
		c.r.SetPathValue("id", str(n["id"]))
		c.webDiscussion(p)
	}
	return p
}
func (c *call) webDiscussion(p Row) {
	old := c.r.URL.RawQuery
	defer func() { c.r.URL.RawQuery = old }()
	query := c.r.URL.Query()
	originalPage := query.Get("page")
	pg := query.Get("comments_page")
	if pg == "" {
		pg = "1"
	}
	query.Set("page", pg)
	if t, ok := p["translation"].(Row); ok {
		query.Set("translation", str(t["id"]))
	} else {
		query.Del("translation")
	}
	c.r.URL.RawQuery = query.Encode()
	p["discussion"] = discussion(c)
	query.Del("translation")
	if originalPage == "" {
		query.Del("page")
	} else {
		query.Set("page", originalPage)
	}
	query.Set("comments_page", str(integer(pg, "comments_page", 1, 10000000)+1))
	p["discussionNext"] = c.r.URL.Path + "?" + query.Encode() + "#discussion"
}
func staticPage(c *call) any {
	pages := map[string][2]string{"about": {"دربارهٔ نویمَن", "نویمَن کتابخانه‌ای برای خواندن داستان به فارسی و انتخاب ترجمهٔ دلخواه است."}, "contact": {"تماس با ما", "برای ارتباط با پشتیبانی از بخش تیکت‌ها استفاده کنید."}, "rules": {"قوانین", "به دیگران احترام بگذارید و برای افشای داستان از برچسب اسپویل استفاده کنید."}, "news": {"اخبار", "فصل‌های تازه را در صفحهٔ اصلی دنبال کنید."}, "faq": {"پرسش‌های متداول", "هر فصل می‌تواند چند ترجمه داشته باشد. گروه دلخواهتان را انتخاب کنید."}, "privacy": {"حریم خصوصی", "فهرست مطالعه، پیشرفت خواندن و پیام‌های پشتیبانی در حساب شما نگهداری می‌شود."}}
	v, ok := pages[c.r.PathValue("page")]
	require(ok, 404, "یافت نشد")
	return Row{"title": v[0], "message": v[1]}
}
