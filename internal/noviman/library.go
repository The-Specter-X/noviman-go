package noviman

import (
	"fmt"
	"github.com/google/uuid"
	"math"
	"strconv"
	"time"
)

func (c *call) writeBookmark(n any, input Row) Row {
	r := c.find("SELECT id,active,group_id FROM bookmarks WHERE user_id=$1 AND novel_id=$2", c.uid, n)
	active := flag(r["active"])
	group := r["group_id"]
	if v, ok := input["active"]; ok {
		active = boolean(v, "active")
	}
	if v, ok := input["group_id"]; ok {
		group = nil
		if v != nil && str(v) != "" {
			id := integer(v, "group_id", 1, 1<<60)
			require(c.find("SELECT id FROM projects WHERE novel_id=$1 AND group_id=$2", n, id) != nil, 422, "group_id")
			group = id
		}
	}
	if r == nil {
		c.exec("INSERT INTO bookmarks(user_id,novel_id,active,group_id,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6)", c.uid, n, active, group, now(), now())
	} else {
		c.exec("UPDATE bookmarks SET active=$1,group_id=$2,updated_at=$3 WHERE id=$4", active, group, now(), r["id"])
	}
	return Row{"active": active, "group_id": group}
}
func bookmark(c *call) any {
	n := c.id()
	c.one("SELECT id FROM published_novels WHERE id=$1", n)
	if c.r.Method == "GET" {
		b := c.find("SELECT active,group_id FROM bookmarks WHERE user_id=$1 AND novel_id=$2", c.uid, n)
		last := c.find("SELECT t.id,p.opened_at,p.anchor FROM reading_progress p JOIN translations t ON t.id=p.translation_id JOIN chapters ch ON ch.id=t.chapter_id WHERE p.user_id=$1 AND ch.novel_id=$2 AND "+published+" AND p.opened_at IS NOT NULL ORDER BY p.opened_at DESC,COALESCE((p.anchor->>'opened_ms')::bigint,0) DESC,p.id DESC LIMIT 1", c.uid, n)
		return Row{"active": flag(b["active"]), "group_id": b["group_id"], "last_translation": last["id"], "last_opened_ms": openedMillis(last)}
	}
	var out Row
	c.atomic(func() { c.lockUser(c.uid); out = c.writeBookmark(n, c.form) })
	return out
}
func follow(c *call) any {
	g := c.id()
	c.one("SELECT id FROM translation_groups WHERE id=$1", g)
	c.atomic(func() {
		c.lockUser(c.uid)
		r := c.find("SELECT id FROM follows WHERE user_id=$1 AND group_id=$2", c.uid, g)
		active := r == nil
		if c.api {
			active = c.boolean("active")
		}
		if active && r == nil {
			c.exec("INSERT INTO follows(user_id,group_id,created_at,updated_at) VALUES($1,$2,$3,$4)", c.uid, g, now(), now())
		} else if !active && r != nil {
			c.exec("DELETE FROM follows WHERE id=$1", r["id"])
		}
	})
	return nil
}
func snapshot(p Row) Row {
	r := Row{"base": num(p["anchor_version"]), "revision": 0, "paragraph": nil, "column": nil, "offset": 0, "fraction": float64(num(p["percent"])) / 100, "furthest": num(p["percent"]), "complete": p["completed_at"] != nil}
	for k, v := range jsonMap(p["anchor"]) {
		r[k] = v
	}
	return r
}

// Old clients and web progress have only a whole-second timestamp.
func openedMillis(p Row) int64 {
	stamp, _ := time.Parse(time.DateTime, str(p["opened_at"]))
	ms := num(jsonMap(p["anchor"])["opened_ms"])
	if !stamp.IsZero() {
		ms = max(ms, stamp.UnixMilli())
	}
	return ms
}
func position(c *call) any {
	var out Row
	c.atomic(func() {
		id := c.id()
		if c.r.Method != "GET" {
			c.lockUser(c.uid)
		}
		c.admission(id)
		sql := "SELECT id,percent,completed_at,opened_at,anchor_version,anchor FROM reading_progress WHERE user_id=$1 AND translation_id=$2"
		p := c.find(sql, c.uid, id)
		if c.r.Method == "GET" {
			out = snapshot(p)
			return
		}
		if p == nil {
			c.exec("INSERT INTO reading_progress(user_id,translation_id,created_at,updated_at) VALUES($1,$2,$3,$4)", c.uid, id, now(), now())
			p = c.one(sql, c.uid, id)
		}
		key := "percent"
		if c.api {
			key = "furthest"
		}
		high := max(c.int(key, 0, 100), num(p["percent"]))
		complete := false
		if c.api {
			complete = c.boolean("complete")
		} else if c.form["completed"] != nil {
			complete = c.boolean("completed")
		}
		completed := p["completed_at"]
		if complete && completed == nil {
			completed = now()
		}
		c.exec("UPDATE reading_progress SET percent=$1,completed_at=$2,updated_at=$3 WHERE id=$4", high, completed, now(), p["id"])
		if c.api {
			base := c.int("base", 0, math.MaxInt32)
			revision := c.int("revision", 1, math.MaxInt32)
			offset := c.int("offset", 0, math.MaxInt32)
			fraction, e := strconv.ParseFloat(str(c.form["fraction"]), 64)
			require(e == nil && fraction >= 0 && fraction <= 1, 422, "fraction")
			anchor := Row{"revision": revision, "offset": offset, "fraction": fraction}
			if c.form["paragraph"] != nil || c.form["column"] != nil {
				anchor["paragraph"] = c.int("paragraph", 0, math.MaxInt32)
				anchor["column"] = c.int("column", 0, math.MaxInt32)
			}
			ms := time.Now().UnixMilli()
			if c.form["opened_ms"] != nil {
				ms = min(ms, c.int("opened_ms", 1, 1<<53))
			}
			ms = max(ms, openedMillis(p))
			stamp := time.UnixMilli(ms).UTC()
			if base == num(p["anchor_version"]) {
				anchor["opened_ms"] = ms
				c.exec("UPDATE reading_progress SET anchor_version=anchor_version+1,anchor=$1,opened_at=$2 WHERE id=$3", jsonString(anchor), stamp, p["id"])
			} else {
				current := jsonMap(p["anchor"])
				current["opened_ms"] = ms
				c.exec("UPDATE reading_progress SET anchor=$1,opened_at=$2 WHERE id=$3", jsonString(current), stamp, p["id"])
				c.status = 409
			}
		} else {
			c.exec("UPDATE reading_progress SET opened_at=$1 WHERE id=$2", now(), p["id"])
		}
		out = snapshot(c.one(sql, c.uid, id))
	})
	return out
}
func (c *call) balance() int64 {
	return num(c.one("SELECT COALESCE(SUM(coins),0) AS balance FROM wallet_entries WHERE user_id=$1", c.uid)["balance"])
}
func wallet(c *call) any {
	p := c.page("SELECT id,coins,description,created_at FROM wallet_entries WHERE user_id=$1 ORDER BY id DESC", []any{c.uid}, 24)
	p["balance"] = c.balance()
	p["mode"] = "disabled"
	p["coin_unlocks"] = true
	p["packages"] = c.rows("SELECT id,name,coins,0 AS rials FROM coin_packages ORDER BY coins")
	p["orders"] = c.rows("SELECT id,kind,state,coins,created_at FROM orders WHERE user_id=$1 ORDER BY created_at DESC LIMIT 20", c.uid)
	return p
}
func disabled(c *call) any {
	panic(failure{503, "خرید در نسخهٔ پیش‌نمایش غیرفعال است"})
}
func order(c *call) any {
	if _, err := uuid.Parse(c.r.PathValue("order")); err != nil {
		panic(failure{404, "سفارش یافت نشد"})
	}
	return c.one("SELECT id,state,coins,kind FROM orders WHERE id=$1 AND user_id=$2", c.r.PathValue("order"), c.uid)
}

func inbox(c *call) any {
	p := c.page("SELECT id,data,created_at FROM notifications WHERE user_id=$1 AND read_at IS NULL AND (data->>'novel_id' IS NULL OR EXISTS(SELECT 1 FROM published_novels n WHERE n.id=(data->>'novel_id')::bigint)) ORDER BY created_at DESC,id", []any{c.uid}, 24)
	for _, r := range p["data"].([]Row) {
		data := jsonMap(r["data"])
		r["title"] = data["title"]
		r["url"] = data["url"]
		for _, key := range []string{"kind", "novel_id", "group_id", "post_id"} {
			if v := data[key]; v != nil {
				r[key] = v
			}
		}
		delete(r, "data")
	}
	return p
}
func dismiss(c *call) any {
	sql := "UPDATE notifications SET read_at=$1 WHERE user_id=$2"
	args := []any{now(), c.uid}
	if id := c.r.PathValue("item"); id != "all" {
		_, err := uuid.Parse(id)
		require(err == nil, 404, "اعلان یافت نشد")
		if !c.api {
			c.one("SELECT id FROM notifications WHERE id=$1 AND user_id=$2", id, c.uid)
		}
		sql += " AND id=$3"
		args = append(args, id)
	}
	c.exec(sql, args...)
	return nil
}
func notify(q queries, uid any, key, title, url string) {
	notifyEvent(q, uid, key, Row{"title": title, "url": url})
}
func notifyEvent(q queries, uid any, key string, data Row) {
	q.exec("INSERT INTO notifications(id,user_id,data,event_key) VALUES(gen_random_uuid(),$1,$2,$3) ON CONFLICT(user_id,event_key) DO NOTHING", uid, jsonString(data), key)
}
func webBookmark(c *call) any {
	n := c.webNovel()
	if c.uid == 0 {
		c.exec("UPDATE sessions SET bookmark=$1,bookmark_until=$2 WHERE digest=$3", n["id"], time.Now().Add(15*time.Minute), c.session["digest"])
		return redirect("/login")
	}
	c.atomic(func() {
		c.lockUser(c.uid)
		r := c.find("SELECT active FROM bookmarks WHERE user_id=$1 AND novel_id=$2", c.uid, n["id"])
		c.writeBookmark(n["id"], Row{"active": !flag(r["active"])})
	})
	return redirect(novelURL(n))
}

var ticketStates = map[string]string{"open": "باز", "closed": "بسته", "awaiting_reply": "منتظر پاسخ شما", "in_progress": "در حال بررسی"}

func tickets(c *call) any {
	scope := " WHERE user_id=$1"
	args := []any{c.uid}
	admin := c.can("tickets")
	if admin {
		scope = " WHERE 1=1"
		args = nil
	}
	var t Row
	if c.r.PathValue("id") != "" {
		t = c.one("SELECT id,user_id,reference,subject,status FROM tickets"+scope+" AND id="+bind(&args, c.id()), args...)
	}
	if c.r.Method == "GET" {
		if t == nil {
			p := c.page("SELECT id,reference,subject,status FROM tickets"+scope+" ORDER BY updated_at DESC,id DESC", args, 20)
			for _, v := range p["data"].([]Row) {
				v["status"] = ticketStates[str(v["status"])]
			}
			return p
		}
		order := "ASC"
		if c.api && c.r.URL.Query().Get("order") == "newest" {
			order = "DESC"
		}
		p := c.page("SELECT u.username AS author,m.body FROM ticket_messages m JOIN users u ON u.id=m.user_id WHERE ticket_id=$1 ORDER BY m.id "+order, []any{c.id()}, 30)
		if c.api {
			delete(t, "user_id")
		}
		t["status"] = ticketStates[str(t["status"])]
		if admin && c.uid != num(t["user_id"]) {
			audit(c.queries, c.uid, "ticket.view", c.id(), nil)
		}
		p["ticket"] = t
		return p
	}
	body := c.text("body", 10000, true)
	var ref string
	var id int64
	replayed := false
	c.atomic(func() {
		if t == nil {
			subject := c.text("subject", 150, true)
			ref = "NV-" + token()[:12]
			if op := str(c.form["operation"]); c.api && op != "" {
				key, err := uuid.Parse(op)
				require(err == nil, 422, "operation")
				// The same account can safely retry after a lost response.
				c.lockUser(c.uid)
				ref = "NV-" + digest(fmt.Sprintf("%d/%s", c.uid, key))[:17]
				if old := c.find("SELECT id,subject FROM tickets WHERE user_id=$1 AND reference=$2", c.uid, ref); old != nil {
					id = num(old["id"])
					first := c.one("SELECT body FROM ticket_messages WHERE ticket_id=$1 ORDER BY id LIMIT 1", id)
					require(old["subject"] == subject && first["body"] == body, 409, "درخواست قبلاً با اطلاعات دیگری ثبت شده است")
					replayed = true
					return
				}
			}
			id = c.insert("INSERT INTO tickets(reference,subject,user_id,created_at,updated_at) VALUES($1,$2,$3,$4,$5)", ref, subject, c.uid, now(), now())
		} else {
			id = c.id()
			ref = str(t["reference"])
		}
		msg := c.insert("INSERT INTO ticket_messages(ticket_id,user_id,body,created_at,updated_at) VALUES($1,$2,$3,$4,$5)", id, c.uid, body, now(), now())
		if t == nil {
			return
		}
		state := "in_progress"
		if admin {
			state = "awaiting_reply"
			audit(c.queries, c.uid, "ticket.reply", id, Row{"message": msg})
			if str(c.form["status"]) != "" {
				state = c.choice("status", "open", "closed", "awaiting_reply", "in_progress")
			}
			if c.uid != num(t["user_id"]) {
				notify(c.queries, t["user_id"], fmt.Sprintf("ticket:%d:%d", id, msg), "پاسخ پشتیبانی: "+str(t["subject"]), "/tickets/"+ref)
			}
		}
		c.exec("UPDATE tickets SET status=$1,updated_at=$2 WHERE id=$3", state, now(), id)
	})
	if !c.api {
		return redirect("/tickets/" + ref)
	}
	if t == nil && (c.r.Header.Get("Prefer") == "return=representation" || c.form["operation"] != nil) {
		row := c.one("SELECT id,reference,subject,status FROM tickets WHERE id=$1 AND user_id=$2", id, c.uid)
		row["status"] = ticketStates[str(row["status"])]
		if !replayed {
			c.status = 201
		}
		c.w.Header().Set("Preference-Applied", "return=representation")
		c.w.Header().Set("Location", fmt.Sprintf("/api/v1/tickets/%d", id))
		return row
	}
	return nil
}
