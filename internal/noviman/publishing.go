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
	q.exec("INSERT INTO audit_logs(user_id,action,subject,data,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6)", uid, action, str(id), jsonString(data), now(), now())
}
func (c *call) projects() []Row {
	sql := "SELECT p.id,p.group_id,p.novel_id,n.title,n.format,g.name FROM projects p JOIN published_novels n ON n.id=p.novel_id JOIN translation_groups g ON g.id=p.group_id"
	var args []any
	if c.user["role"] != "admin" {
		sql += " WHERE EXISTS(SELECT 1 FROM group_user WHERE user_id=$1 AND group_id=p.group_id)"
		args = append(args, c.uid)
	}
	return c.rows(sql+" ORDER BY n.title,g.name", args...)
}
func (c *call) canPublish(g any) {
	require(c.user["role"] == "admin" || c.find("SELECT group_id FROM group_user WHERE group_id=$1 AND user_id=$2", g, c.uid) != nil, 403, "این پروژه به گروه شما تعلق ندارد")
}
func workspace(c *call) any {
	sql := "SELECT t.id,t.title,t.state,t.version,ch.number,n.title AS novel,g.name AS team FROM translations t JOIN chapters ch ON ch.id=t.chapter_id JOIN published_novels n ON n.id=ch.novel_id JOIN translation_groups g ON g.id=t.group_id"
	var args []any
	if c.user["role"] != "admin" {
		sql += " WHERE EXISTS(SELECT 1 FROM group_user WHERE group_id=t.group_id AND user_id=$1)"
		args = append(args, c.uid)
	}
	p := c.page(sql+" ORDER BY t.updated_at DESC,t.id DESC", args, 25)
	p["projects"] = c.projects()
	return p
}
func edit(c *call) any {
	p := Row{"projects": c.projects(), "translation": Row{"version": 0, "state": "draft", "number": 1, "coin_price": 0}}
	if c.r.PathValue("id") != "" {
		m := c.one("SELECT group_id FROM translations WHERE id=$1", c.id())
		c.canPublish(m["group_id"])
		t := c.one("SELECT t.*,ch.number,n.format,p.id AS project_id FROM translations t JOIN chapters ch ON ch.id=t.chapter_id JOIN published_novels n ON n.id=ch.novel_id JOIN projects p ON p.novel_id=ch.novel_id AND p.group_id=t.group_id WHERE t.id=$1", c.id())
		p["translation"] = t
		if t["format"] == "comic" {
			p["panels"] = c.one("SELECT count(*) AS total FROM comic_segments WHERE translation_id=$1 AND revision=$2", c.id(), t["version"])["total"]
		}
		if ts, e := time.Parse(time.DateTime, str(t["scheduled_at"])); e == nil {
			loc, e := time.LoadLocation("Asia/Tehran")
			check(e)
			p["scheduledLocal"] = ts.In(loc).Format("2006-01-02T15:04")
		}
		rs := c.rows("SELECT r.created_at,r.snapshot,u.username FROM translation_revisions r LEFT JOIN users u ON u.id=r.user_id WHERE translation_id=$1 ORDER BY r.id DESC LIMIT 10", c.id())
		for _, r := range rs {
			r["old"] = jsonMap(r["snapshot"])
		}
		p["revisions"] = rs
	}
	return p
}
func carryPanels(q queries, id, from, to any) {
	q.exec("INSERT INTO comic_segments(translation_id,revision,position,width,height,file,remote) SELECT translation_id,$1,position,width,height,file,remote FROM comic_segments WHERE translation_id=$2 AND revision=$3", to, id, from)
}
func saveTranslation(c *call) any {
	project := c.int("project_id", 1, 1<<60)
	number := c.int("number", 1, 100000)
	title := c.text("title", 200, true)
	body := c.text("body", 250000, false)
	paid := c.form["paid"] != nil && c.boolean("paid")
	state := c.choice("state", "draft", "published", "scheduled")
	version := c.int("version", 0, 1<<31)
	var scheduled any
	if state == "scheduled" {
		loc, e := time.LoadLocation("Asia/Tehran")
		check(e)
		at, e := time.ParseInLocation("2006-01-02T15:04", c.text("scheduled_at", 20, true), loc)
		require(e == nil && at.After(time.Now()), 422, "scheduled_at")
		scheduled = at.UTC()
	}
	p := c.one("SELECT group_id,novel_id FROM projects WHERE id=$1", project)
	var id int64
	c.atomic(func() {
		n := c.one("SELECT format FROM published_novels WHERE id=$1 FOR UPDATE", p["novel_id"])
		c.canPublish(p["group_id"])
		if n["format"] == "comic" {
			require(body == "", 422, "متن فصل را برای کمیک خالی بگذارید")
			if state != "draft" {
				require(c.r.PathValue("id") != "" && c.find("SELECT 1 FROM comic_segments WHERE translation_id=$1 AND revision=$2 LIMIT 1", c.id(), version) != nil, 422, "ابتدا پیش‌نویس را ذخیره و تصاویر کمیک را ثبت کنید")
			}
		} else {
			require(body != "", 422, "متن فصل الزامی است")
		}
		ch := c.find("SELECT id FROM chapters WHERE novel_id=$1 AND number=$2", p["novel_id"], number)
		var chapter any
		if ch == nil {
			chapter = c.insert("INSERT INTO chapters(novel_id,number,created_at,updated_at) VALUES($1,$2,$3,$4)", p["novel_id"], number, now(), now())
		} else {
			chapter = ch["id"]
		}
		first := true
		if c.r.PathValue("id") == "" {
			require(version == 0, 409, "نسخهٔ نادرست")
			require(c.find("SELECT id FROM translations WHERE chapter_id=$1 AND group_id=$2", chapter, p["group_id"]) == nil, 422, "این ترجمه قبلاً ساخته شده است")
			price := c.chapterPrice(p["novel_id"], paid)
			var at any
			if state == "published" {
				at = now()
			}
			id = c.insert("INSERT INTO translations(chapter_id,group_id,title,body,coin_price,state,scheduled_at,published_at,version,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,1,$9,$10)", chapter, p["group_id"], title, body, price, state, scheduled, at, now(), now())
		} else {
			id = c.id()
			old := c.one("SELECT chapter_id,group_id,title,body,coin_price,state,version,published_at FROM translations WHERE id=$1", id)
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
			res := c.exec("UPDATE translations SET title=$1,body=$2,coin_price=$3,state=$4,scheduled_at=$5,version=version+1,published_at=CASE WHEN $6='published' THEN COALESCE(published_at,statement_timestamp()) ELSE NULL END,updated_at=$7 WHERE id=$8 AND version=$9", title, body, price, state, scheduled, state, now(), id, version)
			affected, e := res.RowsAffected()
			check(e)
			require(affected == 1, 409, "نسخهٔ جدیدتری ذخیره شده است")
			c.exec("INSERT INTO translation_revisions(translation_id,user_id,snapshot,created_at,updated_at) VALUES($1,$2,$3,$4,$5)", id, c.uid, jsonString(old), now(), now())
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
	r := q.one("SELECT ch.id AS chapter_id,ch.number,n.id,n.slug,n.title,t.group_id,t.title AS translation,g.name"+variants+" AND t.id=$1", id)
	q.exec("UPDATE novels SET last_release_at=$1 WHERE id=$2", now(), r["id"])
	enqueue(q, "chapter", r["id"], r["group_id"], r["chapter_id"], "release:"+str(id), Row{
		"kind": "chapter", "novel_id": r["id"], "title": fmt.Sprintf("%v · فصل %v · %v", r["title"], r["number"], r["translation"]), "url": chapterURL(r, r["chapter_id"], r["group_id"]),
	})
	if q.find("SELECT t.id"+variants+" AND n.id=$1 AND t.group_id=$2 AND t.id<>$3 LIMIT 1", r["id"], r["group_id"], id) == nil {
		enqueue(q, "project", r["id"], r["group_id"], nil, fmt.Sprintf("project:%v:%v", r["group_id"], r["id"]), Row{"kind": "project", "novel_id": r["id"], "title": fmt.Sprintf("%v ترجمهٔ «%v» را آغاز کرد.", r["name"], r["title"]), "url": novelURL(r)})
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
				if q.find("SELECT id FROM published_novels WHERE id=$1 FOR UPDATE", v["novel_id"]) == nil {
					return
				}
				id := num(v["id"])
				r := q.find("SELECT version FROM translations WHERE id=$1 AND state='scheduled' AND scheduled_at<=CURRENT_TIMESTAMP", id)
				if r == nil {
					return
				}
				version := num(r["version"])
				res := q.exec("UPDATE translations SET state='published',published_at=$1,scheduled_at=NULL,version=version+1,updated_at=$2 WHERE id=$3 AND version=$4 AND state='scheduled'", now(), now(), id, version)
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
	p := c.page("SELECT id,title,slug,status FROM published_novels ORDER BY id DESC", nil, 30)
	p["groups"] = c.rows("SELECT id,name FROM translation_groups ORDER BY name")
	p["genres"] = c.rows("SELECT id,name FROM genres ORDER BY name")
	p["users"] = c.rows("SELECT id,username FROM users ORDER BY id LIMIT 200")
	p["reports"] = c.rows("SELECT r.id,r.reason,co.body FROM reports r JOIN comments co ON r.comment_id=co.id WHERE resolved_at IS NULL ORDER BY r.id LIMIT 30")
	p["rates"] = c.rows("SELECT kind,coins FROM chapter_rates WHERE coins IS NOT NULL ORDER BY kind")
	p["unsetRates"] = c.rows("SELECT kind FROM chapter_rates WHERE coins IS NULL ORDER BY kind")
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
		id := c.insert("INSERT INTO novels(slug,title,author,synopsis,search_text,status,cover,published_at,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)", slug, title, author, synopsis, normalize(title+" "+author), state, cover, now(), now(), now())
		if c.form["format"] != nil && c.choice("format", "novel", "comic") == "comic" {
			markComic(c.queries, id)
		}
		for _, tag := range tags {
			genre := c.find("SELECT id FROM genres WHERE id=$1", integer(tag, "genres", 1, 1<<60))
			require(genre != nil, 422, "genres")
			c.exec("INSERT INTO genre_novel(novel_id,genre_id) VALUES($1,$2)", id, genre["id"])
		}
		audit(c.queries, c.uid, "novel.created", id, nil)
	})
	if !c.can("admin") {
		return redirect("/staff/series")
	}
	return redirect("/admin")
}
func adminGroup(c *call) any {
	slug := c.text("slug", 80, true)
	require(slugRE.MatchString(slug), 422, "slug")
	c.atomic(func() {
		owner := c.int("owner", 1, 1<<60)
		c.one("SELECT id FROM users WHERE id=$1", owner)
		id := c.insert("INSERT INTO translation_groups(slug,name,bio,created_at,updated_at) VALUES($1,$2,$3,$4,$5)", slug, c.text("name", 100, true), c.text("bio", 2000, true), now(), now())
		c.exec("INSERT INTO group_user(user_id,group_id,role) VALUES($1,$2,'owner')", owner, id)
		audit(c.queries, c.uid, "group.created", id, nil)
	})
	return redirect("/admin")
}
func adminProject(c *call) any {
	g, n := c.int("group_id", 1, 1<<60), c.int("novel_id", 1, 1<<60)
	c.atomic(func() {
		c.one("SELECT id FROM published_novels WHERE id=$1 FOR UPDATE", n)
		c.one("SELECT id FROM translation_groups WHERE id=$1", g)
		c.one("SELECT id FROM novels WHERE id=$1", n)
		if c.find("SELECT id FROM projects WHERE group_id=$1 AND novel_id=$2", g, n) == nil {
			c.exec("INSERT INTO projects(group_id,novel_id,created_at,updated_at) VALUES($1,$2,$3,$4)", g, n, now(), now())
		}
	})
	return redirect("/admin")
}
