package noviman

// Existing price snapshots and completed wallet entries are never rewritten.
func adoptPublishedPrices(q queries) {
	q.exec("INSERT INTO go_comic_series(novel_id) SELECT DISTINCT ch.novel_id FROM mobile_comic_segments s JOIN translations t ON t.id=s.translation_id JOIN chapters ch ON ch.id=t.chapter_id WHERE NOT EXISTS (SELECT 1 FROM go_comic_series cs WHERE cs.novel_id=ch.novel_id)")
	for _, kind := range []string{"novel", "comic"} {
		row := q.find("SELECT coins FROM go_chapter_rates WHERE kind=?", kind)
		if row == nil {
			q.exec("INSERT INTO go_chapter_rates(kind) VALUES(?)", kind)
		} else if row["coins"] != nil {
			continue
		}
		r := q.one("SELECT MIN(t.coin_price) AS low,MAX(t.coin_price) AS high FROM translations t JOIN chapters ch ON ch.id=t.chapter_id LEFT JOIN go_comic_series cs ON cs.novel_id=ch.novel_id WHERE t.coin_price>0 AND t.published_at IS NOT NULL AND CASE WHEN cs.novel_id IS NULL THEN 'novel' ELSE 'comic' END=?", kind)
		if num(r["low"]) > 0 && num(r["low"]) == num(r["high"]) {
			q.exec("UPDATE go_chapter_rates SET coins=? WHERE kind=? AND coins IS NULL", r["low"], kind)
		}
	}
}

func markComic(q queries, novel any) {
	if q.find("SELECT novel_id FROM go_comic_series WHERE novel_id=?", novel) == nil {
		q.exec("INSERT INTO go_comic_series(novel_id) VALUES(?)", novel)
	}
}

func (c *call) chapterPrice(novel any, paid bool) int64 {
	if !paid {
		return 0
	}
	kind := "novel"
	if c.find("SELECT novel_id FROM go_comic_series WHERE novel_id=?", novel) != nil {
		kind = "comic"
	}
	r := c.find("SELECT coins FROM go_chapter_rates WHERE kind=?", kind)
	require(r["coins"] != nil, 422, "ابتدا مدیر باید نرخ فصل این نوع اثر را تعیین کند")
	return num(r["coins"])
}

func adminRate(c *call) any {
	kind := c.choice("kind", "novel", "comic")
	coins := c.int("coins", 1, 100000)
	c.atomic(func() {
		c.exec("UPDATE go_chapter_rates SET kind=kind WHERE kind=?", kind)
		if row := c.one("SELECT coins FROM go_chapter_rates WHERE kind=?", kind); row["coins"] != nil {
			require(num(row["coins"]) == coins, 409, "نرخ ثابت از قبل تعیین شده است")
			return
		}
		c.exec("UPDATE go_chapter_rates SET coins=? WHERE kind=?", coins, kind)
		audit(c.queries, c.uid, "chapter.rate", kind, Row{"coins": coins})
	})
	return redirect("/admin")
}
