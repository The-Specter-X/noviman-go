CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA public;

CREATE TABLE users (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, name VARCHAR(255) NOT NULL, username VARCHAR(30) NOT NULL CHECK (username COLLATE "C" ~ '^[a-z0-9_]{3,30}$'),
 email VARCHAR(254) NOT NULL, password text NOT NULL CHECK (password LIKE '$argon2id$%'), role text NOT NULL DEFAULT 'reader' CHECK (role IN ('reader','admin')),
 phone VARCHAR(16), preferences jsonb, created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now()
);
CREATE TABLE genres (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 slug VARCHAR(255) NOT NULL UNIQUE,
 name VARCHAR(255) NOT NULL,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now()
);
CREATE TABLE novels (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 slug VARCHAR(255) NOT NULL UNIQUE,
 title VARCHAR(255) NOT NULL,
 original_title VARCHAR(255),
 author VARCHAR(255) NOT NULL,
 synopsis TEXT NOT NULL,
 search_text TEXT NOT NULL,
 status text NOT NULL DEFAULT 'ongoing' CHECK (status IN ('ongoing','hiatus','completed')),
 format text NOT NULL DEFAULT 'novel' CHECK (format IN ('novel','comic')),
 visibility text NOT NULL DEFAULT 'active' CHECK (visibility IN ('active','suspended','deleted')),
 moderation_version bigint NOT NULL DEFAULT 0,
 cover INTEGER NOT NULL DEFAULT 1,
 published_at timestamptz,
 last_release_at timestamptz,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now()
);
CREATE INDEX novels_published ON novels(published_at DESC,id) WHERE visibility='active';
CREATE INDEX novels_recent ON novels(last_release_at DESC NULLS LAST,id) WHERE visibility='active';
CREATE TABLE genre_novel (
 genre_id bigint NOT NULL REFERENCES genres(id) ON DELETE CASCADE,
 novel_id bigint NOT NULL REFERENCES novels(id) ON DELETE CASCADE,
 PRIMARY KEY(genre_id,novel_id)
);
CREATE TABLE translation_groups (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 slug VARCHAR(255) NOT NULL UNIQUE,
 name VARCHAR(255) NOT NULL,
 bio TEXT NOT NULL,
 color VARCHAR(16) NOT NULL DEFAULT '#a99af7',
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now()
);
CREATE TABLE group_user (
 group_id bigint NOT NULL REFERENCES translation_groups(id) ON DELETE CASCADE,
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role VARCHAR(16) NOT NULL DEFAULT 'editor',
 PRIMARY KEY(group_id,user_id)
);
CREATE TABLE projects (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 group_id bigint NOT NULL REFERENCES translation_groups(id),
 novel_id bigint NOT NULL REFERENCES novels(id),
 status VARCHAR(16) NOT NULL DEFAULT 'active',
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 UNIQUE(group_id,novel_id)
);
CREATE TABLE chapters (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 novel_id bigint NOT NULL REFERENCES novels(id),
 number INTEGER NOT NULL CHECK(number>0),
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 UNIQUE(novel_id,number)
);
CREATE TABLE translations (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 chapter_id bigint NOT NULL REFERENCES chapters(id),
 group_id bigint NOT NULL REFERENCES translation_groups(id),
 title VARCHAR(255) NOT NULL,
 body text NOT NULL,
 coin_price INTEGER NOT NULL DEFAULT 0 CHECK (coin_price>=0),
 state text NOT NULL DEFAULT 'draft' CHECK (state IN ('draft','scheduled','published')),
 version INTEGER NOT NULL DEFAULT 1,
 published_at timestamptz,
 scheduled_at timestamptz,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 UNIQUE(chapter_id,group_id)
);
CREATE INDEX published_releases ON translations(published_at DESC,id DESC) WHERE state='published';
CREATE INDEX scheduled_releases ON translations(scheduled_at,id) WHERE state='scheduled';
CREATE INDEX translations_by_group ON translations(group_id,chapter_id) WHERE state='published';
CREATE TABLE translation_revisions (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 translation_id bigint NOT NULL REFERENCES translations(id),
 user_id bigint REFERENCES users(id) ON DELETE SET NULL,
 snapshot jsonb NOT NULL,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now()
);
CREATE TABLE bookmarks (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 novel_id bigint NOT NULL REFERENCES novels(id) ON DELETE CASCADE,
 group_id bigint REFERENCES translation_groups(id) ON DELETE SET NULL,
 active boolean NOT NULL DEFAULT true,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 UNIQUE(user_id,novel_id)
);
CREATE TABLE follows (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 group_id bigint NOT NULL REFERENCES translation_groups(id) ON DELETE CASCADE,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 UNIQUE(user_id,group_id)
);
CREATE TABLE ratings (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 novel_id bigint NOT NULL REFERENCES novels(id) ON DELETE CASCADE,
 score INTEGER NOT NULL CHECK (score BETWEEN 1 AND 10),
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 UNIQUE(user_id,novel_id)
);
-- A durable identity for receipts and reading activity, independent of the
-- lifetime of publishable text, revisions, images and links.
CREATE TABLE translation_records (
 id bigint PRIMARY KEY,
 novel_id bigint, novel_title text, chapter_id bigint, number integer, team text,
 removed_at timestamptz,
 CHECK (removed_at IS NULL OR num_nonnulls(novel_id,novel_title,chapter_id,number,team)=5)
);
CREATE FUNCTION register_translation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO translation_records(id) VALUES (NEW.id);
 RETURN NEW;
END $$;
CREATE TRIGGER register_translation AFTER INSERT ON translations
 FOR EACH ROW EXECUTE FUNCTION register_translation();

CREATE TABLE entitlements (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES users(id),
 translation_id bigint NOT NULL REFERENCES translation_records(id),
 source text NOT NULL,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 UNIQUE(user_id,translation_id)
);
CREATE TABLE reading_progress (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 translation_id bigint NOT NULL REFERENCES translation_records(id),
 percent INTEGER NOT NULL DEFAULT 0 CHECK (percent BETWEEN 0 AND 100),
 completed_at timestamptz,
 opened_at timestamptz,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 anchor_version INTEGER NOT NULL DEFAULT 0,
 anchor jsonb,
 UNIQUE(user_id,translation_id)
);
CREATE TABLE reactions (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 target_type VARCHAR(12) NOT NULL,
 target_id BIGINT NOT NULL,
 emoji VARCHAR(16) NOT NULL,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 UNIQUE(user_id,target_type,target_id)
);
CREATE TABLE comments (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES users(id),
 novel_id bigint NOT NULL REFERENCES novels(id) ON DELETE CASCADE,
 translation_id bigint REFERENCES translations(id) ON DELETE CASCADE,
 parent_id bigint REFERENCES comments(id) ON DELETE CASCADE,
 review_author_id bigint REFERENCES users(id),
 kind VARCHAR(12) NOT NULL DEFAULT 'comment',
 body TEXT NOT NULL,
 spoiler boolean NOT NULL DEFAULT false,
 image VARCHAR(255),
 hidden_at timestamptz,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 UNIQUE(novel_id,review_author_id)
);
CREATE INDEX comments_author_images ON comments(user_id,created_at) WHERE image IS NOT NULL;
CREATE INDEX comment_threads ON comments(novel_id,translation_id,kind,id DESC) WHERE parent_id IS NULL AND hidden_at IS NULL;
CREATE INDEX comment_replies ON comments(parent_id,id) WHERE parent_id IS NOT NULL AND hidden_at IS NULL;
CREATE TABLE comment_votes (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 comment_id bigint NOT NULL REFERENCES comments(id) ON DELETE CASCADE,
 value INTEGER NOT NULL,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 UNIQUE(user_id,comment_id)
);
CREATE TABLE reports (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 comment_id bigint REFERENCES comments(id) ON DELETE CASCADE,
 novel_id bigint REFERENCES novels(id),
 CHECK (num_nonnulls(comment_id, novel_id)=1),
 UNIQUE(user_id,novel_id),
 reason VARCHAR(500) NOT NULL,
 resolved_at timestamptz,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 UNIQUE(user_id,comment_id)
);
CREATE TABLE notifications (
 id uuid PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 data jsonb NOT NULL,
 event_key VARCHAR(255),
 read_at timestamptz,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now(),
 UNIQUE(user_id,event_key)
);
CREATE INDEX notifications_unread ON notifications(user_id,created_at DESC,id) WHERE read_at IS NULL;
CREATE TABLE tickets (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 reference VARCHAR(20) NOT NULL UNIQUE,
 user_id bigint NOT NULL REFERENCES users(id),
 subject VARCHAR(150) NOT NULL,
 status VARCHAR(20) NOT NULL DEFAULT 'open',
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now()
);
CREATE TABLE ticket_messages (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 ticket_id bigint NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
 user_id bigint NOT NULL REFERENCES users(id),
 body TEXT NOT NULL,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now()
);
CREATE TABLE coin_packages (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 name VARCHAR(255) NOT NULL,
 coins INTEGER NOT NULL,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now()
);
CREATE TABLE wallet_entries (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES users(id),
 coins INTEGER NOT NULL,
 description VARCHAR(255) NOT NULL,
 source text NOT NULL,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now()
);
CREATE TABLE audit_logs (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 user_id bigint REFERENCES users(id) ON DELETE SET NULL,
 action VARCHAR(255) NOT NULL,
 subject VARCHAR(255) NOT NULL,
 data jsonb,
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now()
);
CREATE TABLE orders (
 id uuid PRIMARY KEY,
 user_id bigint NOT NULL REFERENCES users(id),
 kind VARCHAR(12) NOT NULL,
 item BIGINT NOT NULL,
 mode VARCHAR(12) NOT NULL,
 coins INTEGER NOT NULL,
 rials BIGINT NOT NULL DEFAULT 0,
 state VARCHAR(20) NOT NULL DEFAULT 'created',
 authority VARCHAR(255) UNIQUE,
 reference VARCHAR(255),
 created_at timestamptz DEFAULT now(), updated_at timestamptz DEFAULT now()
);
CREATE INDEX orders_by_account ON orders(user_id,created_at DESC,id DESC);
CREATE TABLE comic_segments (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 translation_id bigint NOT NULL REFERENCES translations(id) ON DELETE CASCADE,
 revision INTEGER NOT NULL,
 position INTEGER NOT NULL,
 width INTEGER NOT NULL,
 height INTEGER NOT NULL,
 file VARCHAR(255) NOT NULL,
 remote boolean NOT NULL DEFAULT false,
 UNIQUE(translation_id,revision,position)
);
CREATE TABLE sessions (digest CHAR(64) PRIMARY KEY,user_id bigint REFERENCES users(id),kind VARCHAR(10) NOT NULL,csrf VARCHAR(64),bookmark bigint,bookmark_until timestamptz,expires timestamptz NOT NULL,
 mfa_verified boolean NOT NULL DEFAULT false, enrollment text, enrollment_until timestamptz);
CREATE INDEX sessions_by_user ON sessions(user_id);

CREATE UNIQUE INDEX users_username_ci ON users(lower(username));
CREATE UNIQUE INDEX users_email_ci ON users(lower(email));
CREATE INDEX novel_search ON novels USING gin(search_text gin_trgm_ops) WHERE visibility='active';
CREATE INDEX group_name_search ON translation_groups USING gin(lower(replace(replace(replace(name,'ي','ی'),'ك','ک'),'‌',' ')) gin_trgm_ops);
CREATE INDEX genre_by_series ON genre_novel(novel_id,genre_id);
CREATE INDEX bookmark_subscribers ON bookmarks(novel_id,user_id) INCLUDE (group_id,created_at) WHERE active;
CREATE INDEX ratings_by_series ON ratings(novel_id) INCLUDE (score);
CREATE INDEX wallet_by_user ON wallet_entries(user_id,id DESC) INCLUDE (coins);
CREATE INDEX ticket_queue ON tickets(updated_at DESC,id DESC);
CREATE INDEX tickets_by_user ON tickets(user_id,updated_at DESC,id DESC);
CREATE INDEX ticket_thread ON ticket_messages(ticket_id,id);
CREATE INDEX reaction_counts ON reactions(target_type,target_id,emoji);
CREATE INDEX vote_counts ON comment_votes(comment_id,value);
CREATE INDEX comment_images ON comments(image) WHERE image IS NOT NULL;
CREATE INDEX reader_recency ON reading_progress(user_id,opened_at DESC) WHERE opened_at IS NOT NULL;
CREATE INDEX completed_by_translation ON reading_progress(translation_id,user_id) WHERE completed_at IS NOT NULL;
CREATE INDEX owned_by_translation ON entitlements(translation_id,user_id);
CREATE INDEX revision_history ON translation_revisions(translation_id,id DESC);
CREATE INDEX projects_by_series ON projects(novel_id,group_id);
CREATE INDEX publisher_groups ON group_user(user_id,group_id);
CREATE INDEX user_names ON users USING gin(lower(name) gin_trgm_ops);
CREATE INDEX user_logins ON users USING gin(lower(username) gin_trgm_ops);
CREATE INDEX user_emails ON users USING gin(lower(email) gin_trgm_ops);
CREATE INDEX user_phones ON users USING gin(phone gin_trgm_ops) WHERE phone IS NOT NULL;
CREATE INDEX expired_sessions ON sessions(expires);
CREATE VIEW published_novels AS SELECT * FROM novels WHERE visibility='active' AND published_at<=now();

CREATE TABLE reader_settings (
 user_id bigint PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 auto_unlock boolean NOT NULL DEFAULT false,
 chapter_alerts boolean NOT NULL DEFAULT true,
 status_alerts boolean NOT NULL DEFAULT true,
 group_alerts boolean NOT NULL DEFAULT true
);
CREATE TABLE group_posts (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 group_id bigint NOT NULL REFERENCES translation_groups(id),
 author_id bigint NOT NULL REFERENCES users(id),
 operation uuid NOT NULL,
 title VARCHAR(150) NOT NULL,
 body TEXT NOT NULL,
 created_at timestamptz NOT NULL,
 UNIQUE(author_id,operation)
);
CREATE INDEX group_posts_group ON group_posts(group_id,id);

CREATE TABLE group_preferences (
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 group_id bigint NOT NULL REFERENCES translation_groups(id) ON DELETE CASCADE,
 position INTEGER NOT NULL,
 PRIMARY KEY(user_id,group_id),
 UNIQUE(user_id,position)
);
CREATE INDEX followers_by_group ON follows(group_id,user_id);
CREATE TABLE admin_credits (
 operation uuid PRIMARY KEY,
 admin_id bigint NOT NULL REFERENCES users(id),
 user_id bigint NOT NULL REFERENCES users(id),
 entry_id bigint NOT NULL UNIQUE REFERENCES wallet_entries(id)
);
CREATE TABLE login_history (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 channel VARCHAR(12) NOT NULL, success boolean NOT NULL, created_at timestamptz NOT NULL
);
CREATE INDEX login_history_user ON login_history(user_id,id);
CREATE TABLE read_visits (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 translation_id bigint NOT NULL REFERENCES translation_records(id), created_at timestamptz NOT NULL
);
CREATE INDEX read_visits_user ON read_visits(user_id,id);
CREATE TABLE chapter_rates (
 kind text PRIMARY KEY CHECK (kind IN ('novel','comic')), coins INTEGER CHECK (coins>0)
);
INSERT INTO chapter_rates(kind) VALUES ('novel'),('comic');

CREATE TABLE staff_roles (
 user_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role text NOT NULL CHECK (role IN ('comments','series','tickets')),
 PRIMARY KEY(user_id,role)
);
CREATE TABLE staff_mfa (
 user_id bigint PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 secret text NOT NULL,
 last_step bigint NOT NULL DEFAULT -1
);
CREATE INDEX unresolved_reports ON reports(id) WHERE resolved_at IS NULL;
CREATE INDEX reports_by_series ON reports(novel_id,id) WHERE resolved_at IS NULL AND novel_id IS NOT NULL;
CREATE INDEX reports_by_comment ON reports(comment_id,id) WHERE resolved_at IS NULL AND comment_id IS NOT NULL;
CREATE INDEX hidden_comments ON comments(hidden_at DESC,id) WHERE hidden_at IS NOT NULL;
CREATE INDEX moderation_series ON novels(visibility,id DESC);
CREATE TABLE notification_jobs (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 kind text NOT NULL CHECK (kind IN ('chapter','project','status','group_post')),
 novel_id bigint REFERENCES novels(id),
 group_id bigint REFERENCES translation_groups(id),
 chapter_id bigint REFERENCES chapters(id),
 event_key text NOT NULL UNIQUE,
 payload jsonb NOT NULL,
 last_user_id bigint NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX progress_translation ON reading_progress(translation_id);
CREATE INDEX visit_translation ON read_visits(translation_id);
CREATE INDEX segment_filename ON comic_segments(file);
CREATE INDEX removed_records ON translation_records(id) WHERE removed_at IS NOT NULL;

CREATE VIEW translation_history AS
 SELECT t.id,t.title::text AS title,n.id AS novel_id,n.title::text AS novel,
        ch.id AS chapter_id,ch.number,g.name::text AS team
 FROM translations t JOIN chapters ch ON ch.id=t.chapter_id
 JOIN novels n ON n.id=ch.novel_id JOIN translation_groups g ON g.id=t.group_id
 UNION ALL
 SELECT id,'حذف شده',novel_id,novel_title,chapter_id,number,team
 FROM translation_records WHERE removed_at IS NOT NULL;

-- Storage cleanup is durable and cannot start until the purge commits.
CREATE TABLE media_removals (
 area text NOT NULL CHECK (area IN ('public','private')), filename text NOT NULL,
 attempts integer NOT NULL DEFAULT 0, next_attempt timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(area,filename)
);
CREATE INDEX pending_media_removals ON media_removals(next_attempt);

-- Parspack credentials stay outside the service. The storage operator
-- acknowledges these objects after removing them on the host.
CREATE TABLE remote_removals (
 filename text PRIMARY KEY, queued_at timestamptz NOT NULL DEFAULT now()
);

-- Bind the definer to this installation's owner-controlled schema. Do not
-- inherit search_path from the web role, especially its temporary schema.
SELECT set_config('search_path',format('%I, pg_temp',current_schema()),true);
CREATE FUNCTION purge_deleted_series(target bigint, actor bigint, session_hash text, expected_version bigint, expected_slug text)
 RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
BEGIN
 IF NOT EXISTS (SELECT 1 FROM users u JOIN sessions s ON s.user_id=u.id
                WHERE u.id=actor AND u.role='admin'
                  AND s.digest=session_hash AND s.kind='web' AND s.expires>now() AND s.mfa_verified)
 THEN RAISE EXCEPTION 'verified admin session required'; END IF;
 PERFORM 1 FROM novels WHERE id=target AND moderation_version=expected_version
    AND visibility='deleted' AND slug=expected_slug FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'deleted series did not match'; END IF;

 UPDATE translation_records r SET novel_id=n.id,novel_title=n.title,chapter_id=ch.id,
   number=ch.number,team=g.name,removed_at=now()
 FROM translations t JOIN chapters ch ON ch.id=t.chapter_id JOIN novels n ON n.id=ch.novel_id
 JOIN translation_groups g ON g.id=t.group_id
 WHERE n.id=target AND r.id=t.id AND
   (EXISTS (SELECT 1 FROM entitlements WHERE translation_id=t.id) OR
    EXISTS (SELECT 1 FROM reading_progress WHERE translation_id=t.id) OR
    EXISTS (SELECT 1 FROM read_visits WHERE translation_id=t.id));

 INSERT INTO remote_removals(filename)
 SELECT s.file FROM comic_segments s JOIN translations t ON t.id=s.translation_id
 JOIN chapters ch ON ch.id=t.chapter_id WHERE ch.novel_id=target AND s.remote
 ON CONFLICT DO NOTHING;

 INSERT INTO media_removals(area,filename)
 SELECT 'private',s.file FROM comic_segments s JOIN translations t ON t.id=s.translation_id
 JOIN chapters ch ON ch.id=t.chapter_id WHERE ch.novel_id=target AND NOT s.remote
 UNION SELECT 'public',image FROM comments WHERE novel_id=target AND image IS NOT NULL
 ON CONFLICT DO NOTHING;

 DELETE FROM notification_jobs WHERE novel_id=target;
 DELETE FROM notifications WHERE data->>'novel_id'=target::text OR
   (data->>'url' LIKE '/novels/%' AND split_part(split_part(data->>'url','?',1),'/',3)=expected_slug);
 UPDATE sessions SET bookmark=NULL,bookmark_until=NULL WHERE bookmark=target;
 DELETE FROM reactions WHERE (target_type='novel' AND target_id=target) OR
   (target_type='chapter' AND target_id IN (SELECT id FROM chapters WHERE novel_id=target));
 DELETE FROM reports WHERE novel_id=target;
 DELETE FROM comments WHERE novel_id=target;
 DELETE FROM translation_revisions r USING translations t,chapters ch
  WHERE r.translation_id=t.id AND t.chapter_id=ch.id AND ch.novel_id=target;
 -- Cascades remove segment manifests, comment reports/votes, genre links,
 -- bookmarks and ratings. Keep identity rows to prevent future ID reuse.
 DELETE FROM translations t USING chapters ch WHERE t.chapter_id=ch.id AND ch.novel_id=target;
 DELETE FROM chapters WHERE novel_id=target;
 DELETE FROM projects WHERE novel_id=target;
 DELETE FROM novels WHERE id=target;
END $$;
REVOKE ALL ON FUNCTION purge_deleted_series(bigint,bigint,text,bigint,text) FROM PUBLIC;
