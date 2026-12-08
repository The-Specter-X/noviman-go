package noviman

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"
)

var slugRE = regexp.MustCompile("^[a-z0-9-]{3,100}$")

func audit(q queries, uid any, action string, id any, data Row) {
	q.exec("INSERT INTO audit_logs(user_id,action,subject,data,created_at,updated_at) VALUES(?,?,?,?,?,?)", uid, action, str(id), jsonString(data), now(), now())
}
func (c *call) projects() []Row {
	sql := "SELECT p.id,p.group_id,p.novel_id,n.title,g.name FROM projects p JOIN novels n ON n.id=p.novel_id JOIN `groups` g ON g.id=p.group_id"
	var args []any
	if c.user["role"] != "admin" {
		sql += " WHERE EXISTS(SELECT 1 FROM group_user WHERE user_id=? AND group_id=p.group_id)"
		args = append(args, c.uid)
	}
	return c.rows(sql+" ORDER BY n.title,g.name", args...)
}
func (c *call) canPublish(g any) {
	require(c.user["role"] == "admin" || c.find("SELECT group_id FROM group_user WHERE group_id=? AND user_id=?", g, c.uid) != nil, 403, "این پروژه به گروه شما تعلق ندارد")
}
func workspace(c *call) any {
	sql := "SELECT t.id,t.title,t.state,t.version,ch.number,n.title AS novel,g.name AS team FROM translations t JOIN chapters ch ON ch.id=t.chapter_id JOIN novels n ON n.id=ch.novel_id JOIN `groups` g ON g.id=t.group_id"
	var args []any
	if c.user["role"] != "admin" {
		sql += " WHERE EXISTS(SELECT 1 FROM group_user WHERE group_id=t.group_id AND user_id=?)"
		args = append(args, c.uid)
	}
	p := c.page(sql+" ORDER BY t.updated_at DESC,t.id DESC", args, 25)
	p["projects"] = c.projects()
	return p
}
func edit(c *call) any {
	p := Row{"projects": c.projects(), "translation": Row{"version": 0, "state": "draft", "number": 1, "coin_price": 0}}
	if c.r.PathValue("id") != "" {
		m := c.one("SELECT group_id FROM translations WHERE id=?", c.id())
		c.canPublish(m["group_id"])
		t := c.one("SELECT t.*,ch.number,p.id AS project_id FROM translations t JOIN chapters ch ON ch.id=t.chapter_id JOIN projects p ON p.novel_id=ch.novel_id AND p.group_id=t.group_id WHERE t.id=?", c.id())
		p["translation"] = t
		if ts, e := time.Parse(time.DateTime, str(t["scheduled_at"])); e == nil {
			loc, e := time.LoadLocation("Asia/Tehran")
			check(e)
			p["scheduledLocal"] = ts.In(loc).Format("2006-01-02T15:04")
		}
		rs := c.rows("SELECT r.created_at,r.snapshot,u.username FROM translation_revisions r LEFT JOIN users u ON u.id=r.user_id WHERE translation_id=? ORDER BY r.id DESC LIMIT 10", c.id())
		for _, r := range rs {
			r["old"] = jsonMap(r["snapshot"])
		}
		p["revisions"] = rs
	}
	return p
}
func carryPanels(q queries, id, from, to any) {
	q.exec("INSERT INTO mobile_comic_segments(translation_id,revision,position,width,height,file) SELECT translation_id,?,position,width,height,file FROM mobile_comic_segments WHERE translation_id=? AND revision=?", to, id, from)
}
func saveTranslation(c *call) any {
	project := c.int("project_id", 1, 1<<60)
	number := c.int("number", 1, 100000)
	title := c.text("title", 200, true)
	body := c.text("body", 250000, true)
	paid := c.form["paid"] != nil && c.boolean("paid")
	if _, legacy := c.form["coin_price"]; legacy {
		paid = c.int("coin_price", 0, 100000) > 0
	}
	state := c.choice("state", "draft", "published", "scheduled")
	version := c.int("version", 0, 1<<31)
	var scheduled any
	if state == "scheduled" {
		loc, e := time.LoadLocation("Asia/Tehran")
		check(e)
		at, e := time.ParseInLocation("2006-01-02T15:04", c.text("scheduled_at", 20, true), loc)
		require(e == nil && at.After(time.Now()), 422, "scheduled_at")
		scheduled = at.UTC().Format(time.DateTime)
	}
	p := c.one("SELECT group_id,novel_id FROM projects WHERE id=?", project)
	var id int64
	c.atomic(func() {
		c.exec("UPDATE novels SET id=id WHERE id=?", p["novel_id"])
		c.canPublish(p["group_id"])
		ch := c.find("SELECT id FROM chapters WHERE novel_id=? AND number=?", p["novel_id"], number)
		var chapter any
		if ch == nil {
			chapter = c.insert("INSERT INTO chapters(novel_id,number,created_at,updated_at) VALUES(?,?,?,?)", p["novel_id"], number, now(), now())
		} else {
			chapter = ch["id"]
		}
		first := true
		if c.r.PathValue("id") == "" {
			require(version == 0, 409, "نسخهٔ نادرست")
			require(c.find("SELECT id FROM translations WHERE chapter_id=? AND group_id=?", chapter, p["group_id"]) == nil, 422, "این ترجمه قبلاً ساخته شده است")
			price := c.chapterPrice(p["novel_id"], paid)
			var at any
			if state == "published" {
				at = now()
			}
			id = c.insert("INSERT INTO translations(chapter_id,group_id,title,body,coin_price,state,scheduled_at,published_at,version,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,1,?,?)", chapter, p["group_id"], title, body, price, state, scheduled, at, now(), now())
		} else {
			id = c.id()
			old := c.one("SELECT chapter_id,group_id,title,body,coin_price,state,version,published_at FROM translations WHERE id=?", id)
			c.canPublish(old["group_id"])
			require(str(old["chapter_id"]) == str(chapter) && str(old["group_id"]) == str(p["group_id"]), 422, "پروژه یا فصل اشتباه است")
			require(num(old["version"]) == version, 409, "نسخهٔ جدیدتری ذخیره شده است")
			first = old["published_at"] == nil
			price := num(old["coin_price"])
			if first {
				price = c.chapterPrice(p["novel_id"], paid)
			} else {
				require(paid == (price > 0), 422, "قیمت فصل منتشرشده ثابت است")
			}
			require(first || state == "published", 422, "فصل قبلاً منتشر شده است")
			res := c.exec("UPDATE translations SET title=?,body=?,coin_price=?,state=?,scheduled_at=?,version=version+1,published_at=CASE WHEN ?='published' THEN COALESCE(published_at,CURRENT_TIMESTAMP) ELSE NULL END,updated_at=? WHERE id=? AND version=?", title, body, price, state, scheduled, state, now(), id, version)
			affected, e := res.RowsAffected()
			check(e)
			require(affected == 1, 409, "نسخهٔ جدیدتری ذخیره شده است")
			c.exec("INSERT INTO translation_revisions(translation_id,user_id,snapshot,created_at,updated_at) VALUES(?,?,?,?,?)", id, c.uid, jsonString(old), now(), now())
			carryPanels(c.queries, id, version, version+1)
		}
		audit(c.queries, c.uid, "translation.saved", id, Row{"state": state, "version": version + 1})
		if first && state == "published" {
			announce(c.queries, id)
		}
	})
	return redirect(fmt.Sprintf("/workspace/%d/edit", id))
}
func announce(q queries, id int64) {
	r := q.one("SELECT ch.id AS chapter_id,ch.number,n.id,n.slug,n.title,t.group_id,t.title AS translation,g.name"+variants+" AND t.id=?", id)
	q.exec("UPDATE novels SET last_release_at=? WHERE id=?", now(), r["id"])
	for _, b := range q.rows("SELECT b.user_id,b.group_id FROM bookmarks b LEFT JOIN go_reader_settings s ON s.user_id=b.user_id WHERE COALESCE(s.chapter_alerts,1)=1 AND b.novel_id=? AND b.active=1 AND (b.group_id IS NULL OR b.group_id=?) AND NOT EXISTS(SELECT 1 FROM reading_progress p JOIN translations t ON t.id=p.translation_id WHERE p.user_id=b.user_id AND t.chapter_id=? AND p.completed_at IS NOT NULL)", r["id"], r["group_id"], r["chapter_id"]) {
		g := "any"
		if b["group_id"] != nil {
			g = str(b["group_id"])
		}
		notifyEvent(q, b["user_id"], fmt.Sprintf("chapter:%v:group:%s", r["chapter_id"], g), Row{"kind": "chapter", "novel_id": r["id"], "title": fmt.Sprintf("%v · فصل %v · %v", r["title"], r["number"], r["translation"]), "url": chapterURL(r, r["chapter_id"], r["group_id"])})
	}
	if q.find("SELECT t.id"+variants+" AND n.id=? AND t.group_id=? AND t.id<>? LIMIT 1", r["id"], r["group_id"], id) == nil {
		for _, f := range q.rows("SELECT f.user_id FROM follows f LEFT JOIN go_reader_settings s ON s.user_id=f.user_id WHERE COALESCE(s.group_alerts,1)=1 AND f.group_id=?", r["group_id"]) {
			notify(q, f["user_id"], fmt.Sprintf("project:%v:%v", r["group_id"], r["id"]), fmt.Sprintf("%v ترجمهٔ «%v» را آغاز کرد.", r["name"], r["title"]), novelURL(r))
		}
	}
}
func (s *Store) PublishDue(ctx context.Context) (count int, err error) {
	defer commandError(&err)
	q := queries{ctx, s.DB}
	for {
		batch := q.rows("SELECT t.id,ch.novel_id FROM translations t JOIN chapters ch ON ch.id=t.chapter_id JOIN novels n ON n.id=ch.novel_id WHERE t.state='scheduled' AND t.scheduled_at<=CURRENT_TIMESTAMP AND " + publicNovel + " ORDER BY t.id LIMIT 100")
		if len(batch) == 0 {
			return count, nil
		}
		for _, v := range batch {
			s.transaction(ctx, func(q queries) {
				q.exec("UPDATE novels SET id=id WHERE id=?", v["novel_id"])
				id := num(v["id"])
				r := q.find("SELECT version FROM translations WHERE id=? AND state='scheduled' AND scheduled_at<=CURRENT_TIMESTAMP", id)
				if r == nil {
					return
				}
				version := num(r["version"])
				res := q.exec("UPDATE translations SET state='published',published_at=?,scheduled_at=NULL,version=version+1,updated_at=? WHERE id=? AND version=? AND state='scheduled'", now(), now(), id, version)
				n, e := res.RowsAffected()
				check(e)
				if n == 0 {
					return
				}
				carryPanels(q, id, version, version+1)
				audit(q, nil, "translation.scheduled_publish", id, nil)
				announce(q, id)
				count++
			})
		}
	}
}
func admin(c *call) any {
	p := c.page("SELECT id,title,slug,status FROM novels ORDER BY id DESC", nil, 30)
	p["groups"] = c.rows("SELECT id,name FROM `groups` ORDER BY name")
	p["genres"] = c.rows("SELECT id,name FROM genres ORDER BY name")
	p["users"] = c.rows("SELECT id,username FROM users ORDER BY id LIMIT 200")
	p["reports"] = c.rows("SELECT r.id,r.reason,co.body FROM reports r JOIN comments co ON r.comment_id=co.id WHERE resolved_at IS NULL ORDER BY r.id LIMIT 30")
	p["rates"] = c.rows("SELECT kind,coins FROM go_chapter_rates ORDER BY kind")
	for _, kind := range []string{"novel", "comic"} {
		if c.find("SELECT coins FROM go_chapter_rates WHERE kind=?", kind) == nil {
			missing, _ := p["unsetRates"].([]string)
			p["unsetRates"] = append(missing, kind)
		}
	}
	p["audit"] = c.rows("SELECT action,subject,created_at FROM audit_logs ORDER BY id DESC LIMIT 15")
	return p
}
func adminNovel(c *call) any {
	title := c.text("title", 200, true)
	slug := c.text("slug", 100, true)
	require(slugRE.MatchString(slug), 422, "slug")
	author := c.text("author", 160, true)
	synopsis := c.text("synopsis", 10000, true)
	state := c.choice("status", "ongoing", "hiatus", "completed")
	cover := c.int("cover", 1, 24)
	var tags []string
	switch v := c.form["genres"].(type) {
	case []string:
		tags = v
	case []any:
		for _, x := range v {
			tags = append(tags, str(x))
		}
	case string:
		tags = strings.Split(v, ",")
	}
	require(len(tags) > 0 && len(tags) <= 20, 422, "genres")
	c.atomic(func() {
		id := c.insert("INSERT INTO novels(slug,title,author,synopsis,search_text,status,cover,published_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)", slug, title, author, synopsis, normalize(title+" "+author), state, cover, now(), now(), now())
		if c.form["format"] != nil && c.choice("format", "novel", "comic") == "comic" {
			markComic(c.queries, id)
		}
		for _, tag := range tags {
			genre := c.find("SELECT id FROM genres WHERE id=?", integer(tag, "genres", 1, 1<<60))
			require(genre != nil, 422, "genres")
			c.exec("INSERT INTO genre_novel(novel_id,genre_id) VALUES(?,?)", id, genre["id"])
		}
		audit(c.queries, c.uid, "novel.created", id, nil)
	})
	return redirect("/admin")
}
func adminGroup(c *call) any {
	slug := c.text("slug", 80, true)
	require(slugRE.MatchString(slug), 422, "slug")
	c.atomic(func() {
		owner := c.int("owner", 1, 1<<60)
		c.one("SELECT id FROM users WHERE id=?", owner)
		id := c.insert("INSERT INTO `groups`(slug,name,bio,created_at,updated_at) VALUES(?,?,?,?,?)", slug, c.text("name", 100, true), c.text("bio", 2000, true), now(), now())
		c.exec("INSERT INTO group_user(user_id,group_id,role) VALUES(?,?,'owner')", owner, id)
		audit(c.queries, c.uid, "group.created", id, nil)
	})
	return redirect("/admin")
}
func adminProject(c *call) any {
	g, n := c.int("group_id", 1, 1<<60), c.int("novel_id", 1, 1<<60)
	c.atomic(func() {
		c.exec("UPDATE novels SET id=id WHERE id=?", n)
		c.one("SELECT id FROM `groups` WHERE id=?", g)
		c.one("SELECT id FROM novels WHERE id=?", n)
		if c.find("SELECT id FROM projects WHERE group_id=? AND novel_id=?", g, n) == nil {
			c.exec("INSERT INTO projects(group_id,novel_id,created_at,updated_at) VALUES(?,?,?,?)", g, n, now(), now())
		}
	})
	return redirect("/admin")
}
func moderate(c *call) any {
	action := c.choice("action", "hide", "dismiss")
	c.atomic(func() {
		r := c.one("SELECT comment_id FROM reports WHERE id=?", c.id())
		if action == "hide" {
			c.exec("UPDATE comments SET hidden_at=? WHERE id=?", now(), r["comment_id"])
		}
		c.exec("UPDATE reports SET resolved_at=? WHERE id=?", now(), c.id())
		audit(c.queries, c.uid, "report."+action, c.id(), nil)
	})
	return redirect("/admin")
}
