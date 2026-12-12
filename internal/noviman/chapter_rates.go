package noviman

func markComic(q queries, novel any) {
	q.exec("UPDATE novels SET format='comic' WHERE id=$1 AND format<>'comic'", novel)
}

func (c *call) chapterPrice(novel any, paid bool) int64 {
	if !paid {
		return 0
	}
	r := c.one("SELECT r.coins FROM novels n JOIN chapter_rates r ON r.kind=n.format WHERE n.id=$1", novel)
	require(r["coins"] != nil, 422, "ابتدا مدیر باید نرخ فصل این نوع اثر را تعیین کند")
	return num(r["coins"])
}

func adminRate(c *call) any {
	kind := c.choice("kind", "novel", "comic")
	coins := c.int("coins", 1, 100000)
	c.atomic(func() {
		c.exec("SELECT kind FROM chapter_rates WHERE kind=$1 FOR UPDATE", kind)
		if row := c.one("SELECT coins FROM chapter_rates WHERE kind=$1", kind); row["coins"] != nil {
			require(num(row["coins"]) == coins, 409, "نرخ ثابت از قبل تعیین شده است")
			return
		}
		c.exec("UPDATE chapter_rates SET coins=$1 WHERE kind=$2", coins, kind)
		audit(c.queries, c.uid, "chapter.rate", kind, Row{"coins": coins})
	})
	return redirect("/admin")
}
