package noviman

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"golang.org/x/crypto/bcrypt"
	"strings"
	"time"
)

//go:embed demo.json
var demoJSON []byte

func seedDefaults(q queries) {
	for _, g := range [][2]string{{"action", "اکشن"}, {"romance", "عاشقانه"}, {"bl", "بی‌ال"}, {"gl", "جی‌ال"}, {"adventure", "ماجراجویی"}, {"fantasy", "فانتزی"}, {"magic", "جادو"}, {"sword", "شمشیر"}, {"isekai", "ایسکای"}, {"reincarnation", "تناسخ"}, {"gore", "خشن"}, {"regression", "بازگشت در زمان"}, {"comedy", "کمدی"}, {"drama", "درام"}, {"shounen", "شونن"}, {"shojo", "شوجو"}, {"sci-fi", "علمی‌تخیلی"}, {"system", "سیستم"}, {"revenge", "انتقام"}} {
		if q.find("SELECT id FROM genres WHERE slug=$1", g[0]) == nil {
			q.exec("INSERT INTO genres(slug,name,created_at,updated_at) VALUES($1,$2,$3,$4)", g[0], g[1], now(), now())
		}
	}
	for i, n := range []int{100, 250, 500, 1000, 2500} {
		if q.find("SELECT id FROM coin_packages WHERE coins=$1", n) == nil {
			q.exec("INSERT INTO coin_packages(name,coins,created_at,updated_at) VALUES($1,$2,$3,$4)", []string{"آغاز داستان", "چند فصل بیشتر", "همراه داستان", "جهان تازه", "کتابخانهٔ کوچک"}[i], n, now(), now())
		}
	}
}
func (s *Store) SeedDemo(ctx context.Context) (err error) {
	defer commandError(&err)
	require(!s.Config.Production, 403, "demo accounts require local mode")
	var sample struct {
		Catalog            [][]string
		Titles, Paragraphs []string
	}
	check(json.Unmarshal(demoJSON, &sample))
	hash, e := bcrypt.GenerateFromPassword([]byte("Noviman-demo-2026!"), bcrypt.DefaultCost)
	check(e)
	s.transaction(ctx, func(q queries) {
		q.exec("SELECT pg_advisory_xact_lock(779110821)")
		require(q.find("SELECT id FROM users UNION SELECT id FROM novels UNION SELECT id FROM translation_groups LIMIT 1") == nil, 409, "demo setup requires an empty database")
		ids := map[string]int64{}
		for _, name := range []string{"reader", "translator", "admin"} {
			role := "reader"
			if name == "admin" {
				role = name
			}
			ids[name] = q.insert("INSERT INTO users(name,username,email,password,role,email_verified_at) VALUES($1,$2,$3,$4,$5,$6)", name, name, name+"@example.test", string(hash), role, now())
		}
		readers := []int64{ids["reader"]}
		for i := 1; i <= 36; i++ {
			name := fmt.Sprintf("demo_%d", i)
			readers = append(readers, q.insert("INSERT INTO users(name,username,email,password,email_verified_at) VALUES($1,$2,$3,$4,$5)", name, name, name+"@example.test", string(hash), now()))
		}
		var groups []int64
		for i, name := range []string{"ماه‌نویس", "سپیده", "ققنوس"} {
			g := q.insert("INSERT INTO translation_groups(name,slug,bio) VALUES($1,$2,$3)", name, []string{"mahnevis", "sepideh", "phoenix"}[i], "ترجمهٔ داستان‌های فارسی")
			groups = append(groups, g)
			owner := ids["admin"]
			if i == 0 {
				owner = ids["translator"]
			}
			q.exec("INSERT INTO group_user(user_id,group_id,role) VALUES($1,$2,'owner')", owner, g)
		}
		for i, v := range sample.Catalog {
			released := time.Now().UTC().Add(-time.Duration(i+1) * time.Hour)
			status := "ongoing"
			if i%9 == 4 {
				status = "hiatus"
			} else if i%7 == 3 {
				status = "completed"
			}
			n := q.insert("INSERT INTO novels(title,slug,original_title,author,synopsis,search_text,status,cover,published_at,last_release_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)", v[0], v[1], v[2], v[3], v[4], normalize(strings.Join([]string{v[0], v[2], v[3]}, " ")), status, i+1, released.AddDate(0, -1, 0).Format(time.DateTime), released.Format(time.DateTime))
			for _, tag := range strings.Split(v[5], ",") {
				q.exec("INSERT INTO genre_novel(novel_id,genre_id) SELECT $1,id FROM genres WHERE slug=$2", n, tag)
			}
			selected := groups[i%3 : i%3+1]
			count := 3 + i%6
			if i == 0 {
				selected = groups
				count = 12
			}
			for _, g := range selected {
				q.exec("INSERT INTO projects(group_id,novel_id) VALUES($1,$2)", g, n)
			}
			for number := 1; number <= count; number++ {
				ch := q.insert("INSERT INTO chapters(novel_id,number) VALUES($1,$2)", n, number)
				for j, g := range selected {
					if i == 0 && number > []int{6, 9, 12}[j] {
						continue
					}
					price := 0
					if number > 3 {
						price = 10
					}
					t := q.insert("INSERT INTO translations(chapter_id,group_id,title,body,coin_price,state,published_at) VALUES($1,$2,$3,$4,$5,'published',$6)", ch, g, sample.Titles[number-1], strings.Join(sample.Paragraphs, "\n\n"), price, released.Add(-time.Duration(count-number)*8*time.Hour).Format(time.DateTime))
					if i == 0 && j == 0 && number == 4 {
						q.exec("INSERT INTO entitlements(user_id,translation_id) VALUES($1,$2)", ids["reader"], t)
					}
					if i == 0 && j == 0 && number == 1 {
						q.exec("INSERT INTO reading_progress(user_id,translation_id,percent,opened_at,completed_at) VALUES($1,$2,100,$3,$4)", ids["reader"], t, now(), now())
					}
				}
			}
			for j, id := range readers {
				if (j+i)%4 == 0 || i < 3 && j%2 == 0 {
					var group any
					if j == 0 {
						group = selected[0]
					}
					q.exec("INSERT INTO bookmarks(user_id,novel_id,group_id,created_at,updated_at) VALUES($1,$2,$3,$4,$5)", id, n, group, released.AddDate(0, 0, -((i+j)%20)).Format(time.DateTime), now())
				}
				if (i+j)%3 == 0 {
					q.exec("INSERT INTO ratings(novel_id,user_id,score) VALUES($1,$2,$3)", n, id, 7+(i+j)%4)
				}
			}
			if i == 0 {
				ch := q.insert("INSERT INTO chapters(novel_id,number) VALUES($1,13)", n)
				q.exec("INSERT INTO translations(chapter_id,group_id,title,body) VALUES($1,$2,$3,$4)", ch, groups[0], "پشت دروازهٔ صبح", "پیش‌نویس خصوصی")
				q.exec("INSERT INTO comments(user_id,novel_id,body) VALUES($1,$2,$3)", readers[1], n, "فضای داستان خیلی آرام و تصویرساز است.")
			}
			if i < 6 {
				notify(q, ids["reader"], fmt.Sprintf("demo:novel:%d", n), v[0]+" · فصل تازه", "/novels/"+v[1])
			}
		}
		for i, g := range groups {
			for j, id := range readers {
				if (j+i)%(i+2) == 0 {
					q.exec("INSERT INTO follows(user_id,group_id) VALUES($1,$2)", id, g)
				}
			}
		}
		q.exec("INSERT INTO wallet_entries(user_id,coins,description) VALUES($1,120,$2)", ids["reader"], "موجودی نمونه")
		id := q.insert("INSERT INTO tickets(reference,user_id,subject) VALUES('NV-DEMO000001',$1,$2)", ids["reader"], "پرسش دربارهٔ ترجمه")
		q.exec("INSERT INTO ticket_messages(ticket_id,user_id,body) VALUES($1,$2,$3)", id, ids["reader"], "چطور گروه ترجمه را تغییر بدهم؟")
		q.exec("UPDATE chapter_rates SET coins=10 WHERE kind='novel' AND coins IS NULL")
	})
	return nil
}
func normalize(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case 'ي':
			return 'ی'
		case 'ك':
			return 'ک'
		case '\u200c':
			return ' '
		}
		if r >= '۰' && r <= '۹' {
			return '0' + r - '۰'
		}
		return r
	}, s)
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}
