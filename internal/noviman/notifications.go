package noviman

import (
	"context"
	"fmt"
)

// Each event is committed with the publication. Recipient selection and inserts
// happen in bounded batches, with the cursor committed alongside the inbox rows.
func enqueue(q queries, kind string, novel, group, chapter any, key string, payload Row) {
	q.exec(`INSERT INTO notification_jobs(kind,novel_id,group_id,chapter_id,event_key,payload)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(event_key) DO NOTHING`,
		kind, novel, group, chapter, key, jsonString(payload))
}

func (s *Store) DeliverNotifications(ctx context.Context, batches int) (err error) {
	defer commandError(&err)
	for range batches {
		empty := false
		s.transaction(ctx, func(q queries) {
			job := q.find("SELECT * FROM notification_jobs ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1")
			if job == nil {
				empty = true
				return
			}
			if job["novel_id"] != nil && q.find("SELECT id FROM published_novels WHERE id=$1", job["novel_id"]) == nil {
				q.exec("DELETE FROM notification_jobs WHERE id=$1", job["id"])
				return
			}
			// A reader following all groups receives one alert per canonical chapter.
			// A reader who selected a group only receives the corresponding release.
			const chapterAudience = `SELECT b.user_id, 'chapter:'||j.chapter_id||':group:'||COALESCE(b.group_id::text,'any') AS dedup
    FROM job j JOIN bookmarks b ON b.novel_id=j.novel_id
    LEFT JOIN reader_settings s ON s.user_id=b.user_id
    WHERE b.user_id>j.last_user_id AND b.active AND b.created_at<=j.created_at
     AND COALESCE(s.chapter_alerts,true) AND (b.group_id IS NULL OR b.group_id=j.group_id)
     AND NOT EXISTS (SELECT 1 FROM reading_progress p JOIN translations t ON t.id=p.translation_id
      WHERE p.user_id=b.user_id AND t.chapter_id=j.chapter_id AND p.completed_at IS NOT NULL)`
			const statusAudience = `SELECT b.user_id,j.event_key AS dedup
    FROM job j JOIN bookmarks b ON b.novel_id=j.novel_id
    LEFT JOIN reader_settings s ON s.user_id=b.user_id
    WHERE b.user_id>j.last_user_id AND b.active AND b.created_at<=j.created_at AND COALESCE(s.status_alerts,true)`
			const followers = `SELECT f.user_id,j.event_key AS dedup
    FROM job j JOIN follows f ON f.group_id=j.group_id
    LEFT JOIN reader_settings s ON s.user_id=f.user_id
    WHERE f.user_id>j.last_user_id AND f.created_at<=j.created_at AND COALESCE(s.group_alerts,true)`
			var audience string
			switch job["kind"] {
			case "chapter":
				audience = chapterAudience
			case "status":
				audience = statusAudience
			case "project", "group_post":
				audience = followers
			default:
				panic(fmt.Errorf("unknown notification job %v", job["id"]))
			}
			result := q.one(`WITH job AS (SELECT * FROM notification_jobs WHERE id=$1),
    recipients AS (`+audience+` ORDER BY 1 LIMIT 250),
    delivery AS (
     INSERT INTO notifications(id,user_id,event_key,data)
     SELECT gen_random_uuid(),r.user_id,r.dedup,j.payload FROM recipients r CROSS JOIN job j
     ON CONFLICT(user_id,event_key) DO NOTHING
    ) SELECT max(user_id) AS cursor,count(*) AS total FROM recipients`, job["id"])
			if num(result["total"]) < 250 {
				q.exec("DELETE FROM notification_jobs WHERE id=$1", job["id"])
			} else {
				q.exec("UPDATE notification_jobs SET last_user_id=$1 WHERE id=$2", result["cursor"], job["id"])
			}
		})
		if empty {
			break
		}
	}
	return nil
}
