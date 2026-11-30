CREATE TABLE IF NOT EXISTS users (
 id @PK, name VARCHAR(255) NOT NULL, username VARCHAR(30) NOT NULL UNIQUE,
 email VARCHAR(254) NOT NULL UNIQUE, password VARCHAR(255) NOT NULL, role VARCHAR(16) NOT NULL DEFAULT 'reader',
 email_verified_at DATETIME, pending_email VARCHAR(254), phone VARCHAR(16), preferences TEXT, remember_token VARCHAR(100), @TIMES
);
CREATE TABLE IF NOT EXISTS genres (
 id @PK,
 slug VARCHAR(255) NOT NULL UNIQUE,
 name VARCHAR(255) NOT NULL,
 @TIMES
);
CREATE TABLE IF NOT EXISTS novels (
 id @PK,
 slug VARCHAR(255) NOT NULL UNIQUE,
 title VARCHAR(255) NOT NULL,
 original_title VARCHAR(255),
 author VARCHAR(255) NOT NULL,
 synopsis TEXT NOT NULL,
 search_text TEXT NOT NULL,
 status VARCHAR(16) NOT NULL DEFAULT 'ongoing',
 cover INTEGER NOT NULL DEFAULT 1,
 published_at DATETIME,
 last_release_at DATETIME,
 @TIMES
);
CREATE INDEX IF NOT EXISTS go_novels_0 ON novels(published_at);
CREATE INDEX IF NOT EXISTS go_novels_1 ON novels(last_release_at);
CREATE TABLE IF NOT EXISTS genre_novel (
 genre_id @FK NOT NULL REFERENCES genres(id) ON DELETE CASCADE,
 novel_id @FK NOT NULL REFERENCES novels(id) ON DELETE CASCADE,
 PRIMARY KEY(genre_id,novel_id)
);
CREATE TABLE IF NOT EXISTS `groups` (
 id @PK,
 slug VARCHAR(255) NOT NULL UNIQUE,
 name VARCHAR(255) NOT NULL,
 bio TEXT NOT NULL,
 color VARCHAR(16) NOT NULL DEFAULT '#a99af7',
 @TIMES
);
CREATE TABLE IF NOT EXISTS group_user (
 group_id @FK NOT NULL REFERENCES `groups`(id) ON DELETE CASCADE,
 user_id @FK NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role VARCHAR(16) NOT NULL DEFAULT 'editor',
 PRIMARY KEY(group_id,user_id)
);
CREATE TABLE IF NOT EXISTS projects (
 id @PK,
 group_id @FK NOT NULL REFERENCES `groups`(id),
 novel_id @FK NOT NULL REFERENCES novels(id),
 status VARCHAR(16) NOT NULL DEFAULT 'active',
 @TIMES,
 UNIQUE(group_id,novel_id)
);
CREATE TABLE IF NOT EXISTS chapters (
 id @PK,
 novel_id @FK NOT NULL REFERENCES novels(id),
 number INTEGER NOT NULL,
 @TIMES,
 UNIQUE(novel_id,number)
);
CREATE TABLE IF NOT EXISTS translations (
 id @PK,
 chapter_id @FK NOT NULL REFERENCES chapters(id),
 group_id @FK NOT NULL REFERENCES `groups`(id),
 title VARCHAR(255) NOT NULL,
 body LONGTEXT NOT NULL,
 coin_price INTEGER NOT NULL DEFAULT 0,
 state VARCHAR(16) NOT NULL DEFAULT 'draft',
 version INTEGER NOT NULL DEFAULT 1,
 published_at DATETIME,
 scheduled_at DATETIME,
 @TIMES,
 UNIQUE(chapter_id,group_id)
);
CREATE INDEX IF NOT EXISTS go_translations_0 ON translations(published_at);
CREATE INDEX IF NOT EXISTS go_translations_1 ON translations(scheduled_at);
CREATE INDEX IF NOT EXISTS go_translations_2 ON translations(state,published_at);
CREATE TABLE IF NOT EXISTS translation_revisions (
 id @PK,
 translation_id @FK NOT NULL REFERENCES translations(id),
 user_id @FK REFERENCES users(id) ON DELETE SET NULL,
 snapshot LONGTEXT NOT NULL,
 @TIMES
);
CREATE TABLE IF NOT EXISTS bookmarks (
 id @PK,
 user_id @FK NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 novel_id @FK NOT NULL REFERENCES novels(id) ON DELETE CASCADE,
 group_id @FK REFERENCES `groups`(id) ON DELETE SET NULL,
 active INTEGER NOT NULL DEFAULT 1,
 @TIMES,
 UNIQUE(user_id,novel_id)
);
CREATE TABLE IF NOT EXISTS follows (
 id @PK,
 user_id @FK NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 group_id @FK NOT NULL REFERENCES `groups`(id) ON DELETE CASCADE,
 @TIMES,
 UNIQUE(user_id,group_id)
);
CREATE TABLE IF NOT EXISTS ratings (
 id @PK,
 user_id @FK NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 novel_id @FK NOT NULL REFERENCES novels(id) ON DELETE CASCADE,
 score INTEGER NOT NULL,
 @TIMES,
 UNIQUE(user_id,novel_id)
);
CREATE TABLE IF NOT EXISTS entitlements (
 id @PK,
 user_id @FK NOT NULL REFERENCES users(id),
 translation_id @FK NOT NULL REFERENCES translations(id),
 source VARCHAR(255) NOT NULL DEFAULT 'demo_fixture',
 @TIMES,
 UNIQUE(user_id,translation_id)
);
CREATE TABLE IF NOT EXISTS reading_progress (
 id @PK,
 user_id @FK NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 translation_id @FK NOT NULL REFERENCES translations(id) ON DELETE CASCADE,
 percent INTEGER NOT NULL DEFAULT 0,
 completed_at DATETIME,
 opened_at DATETIME,
 @TIMES,
 mobile_version INTEGER NOT NULL DEFAULT 0,
 mobile_anchor TEXT,
 UNIQUE(user_id,translation_id)
);
CREATE TABLE IF NOT EXISTS reactions (
 id @PK,
 user_id @FK NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 target_type VARCHAR(12) NOT NULL,
 target_id BIGINT NOT NULL,
 emoji VARCHAR(16) NOT NULL,
 @TIMES,
 UNIQUE(user_id,target_type,target_id)
);
CREATE TABLE IF NOT EXISTS comments (
 id @PK,
 user_id @FK NOT NULL REFERENCES users(id),
 novel_id @FK NOT NULL REFERENCES novels(id) ON DELETE CASCADE,
 translation_id @FK REFERENCES translations(id) ON DELETE CASCADE,
 parent_id @FK REFERENCES comments(id) ON DELETE CASCADE,
 review_author_id @FK REFERENCES users(id),
 kind VARCHAR(12) NOT NULL DEFAULT 'comment',
 body TEXT NOT NULL,
 spoiler INTEGER NOT NULL DEFAULT 0,
 image VARCHAR(255),
 hidden_at DATETIME,
 @TIMES,
 UNIQUE(novel_id,review_author_id)
);
CREATE INDEX IF NOT EXISTS go_comments_0 ON comments(novel_id,translation_id,parent_id);
CREATE TABLE IF NOT EXISTS comment_votes (
 id @PK,
 user_id @FK NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 comment_id @FK NOT NULL REFERENCES comments(id) ON DELETE CASCADE,
 value INTEGER NOT NULL,
 @TIMES,
 UNIQUE(user_id,comment_id)
);
CREATE TABLE IF NOT EXISTS reports (
 id @PK,
 user_id @FK NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 comment_id @FK NOT NULL REFERENCES comments(id) ON DELETE CASCADE,
 reason VARCHAR(500) NOT NULL,
 resolved_at DATETIME,
 @TIMES,
 UNIQUE(user_id,comment_id)
);
CREATE TABLE IF NOT EXISTS notifications (
 id VARCHAR(36) PRIMARY KEY,
 type VARCHAR(255) NOT NULL,
 notifiable_id @FK NOT NULL,
 notifiable_type VARCHAR(255) NOT NULL,
 data TEXT NOT NULL,
 event_key VARCHAR(255),
 read_at DATETIME,
 @TIMES,
 UNIQUE(notifiable_id,event_key)
);
CREATE INDEX IF NOT EXISTS go_notifications_0 ON notifications(notifiable_type,notifiable_id);
CREATE TABLE IF NOT EXISTS tickets (
 id @PK,
 reference VARCHAR(20) NOT NULL UNIQUE,
 user_id @FK NOT NULL REFERENCES users(id),
 subject VARCHAR(150) NOT NULL,
 status VARCHAR(20) NOT NULL DEFAULT 'open',
 @TIMES
);
CREATE TABLE IF NOT EXISTS ticket_messages (
 id @PK,
 ticket_id @FK NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
 user_id @FK NOT NULL REFERENCES users(id),
 body TEXT NOT NULL,
 @TIMES
);
CREATE TABLE IF NOT EXISTS coin_packages (
 id @PK,
 name VARCHAR(255) NOT NULL,
 coins INTEGER NOT NULL,
 @TIMES
);
CREATE TABLE IF NOT EXISTS wallet_entries (
 id @PK,
 user_id @FK NOT NULL REFERENCES users(id),
 coins INTEGER NOT NULL,
 description VARCHAR(255) NOT NULL,
 source VARCHAR(255) NOT NULL DEFAULT 'demo_fixture',
 @TIMES
);
CREATE TABLE IF NOT EXISTS audit_logs (
 id @PK,
 user_id @FK REFERENCES users(id) ON DELETE SET NULL,
 action VARCHAR(255) NOT NULL,
 subject VARCHAR(255) NOT NULL,
 data LONGTEXT,
 @TIMES
);
CREATE TABLE IF NOT EXISTS mobile_orders (
 id VARCHAR(36) PRIMARY KEY,
 user_id @FK NOT NULL REFERENCES users(id),
 kind VARCHAR(12) NOT NULL,
 item BIGINT NOT NULL,
 mode VARCHAR(12) NOT NULL,
 coins INTEGER NOT NULL,
 rials BIGINT NOT NULL DEFAULT 0,
 state VARCHAR(20) NOT NULL DEFAULT 'created',
 authority VARCHAR(255) UNIQUE,
 reference VARCHAR(255),
 merchant_stamp VARCHAR(255),
 simulated_paid INTEGER NOT NULL DEFAULT 0,
 claimed_at DATETIME,
 @TIMES
);
CREATE INDEX IF NOT EXISTS go_mobile_orders_0 ON mobile_orders(user_id,created_at);
CREATE TABLE IF NOT EXISTS mobile_comic_segments (
 id @PK,
 translation_id @FK NOT NULL REFERENCES translations(id) ON DELETE CASCADE,
 revision INTEGER NOT NULL,
 position INTEGER NOT NULL,
 width INTEGER NOT NULL,
 height INTEGER NOT NULL,
 file VARCHAR(255) NOT NULL,
 UNIQUE(translation_id,revision,position)
);
CREATE TABLE IF NOT EXISTS go_sessions (digest CHAR(64) PRIMARY KEY,user_id @FK REFERENCES users(id),kind VARCHAR(10) NOT NULL,csrf VARCHAR(64),bookmark @FK,bookmark_until BIGINT,expires BIGINT NOT NULL);
CREATE TABLE IF NOT EXISTS go_mail_links (digest CHAR(64) PRIMARY KEY,user_id @FK NOT NULL REFERENCES users(id),kind VARCHAR(12) NOT NULL,email VARCHAR(254) NOT NULL,expires BIGINT NOT NULL,UNIQUE(user_id,kind));
CREATE INDEX IF NOT EXISTS go_session_user ON go_sessions(user_id);
