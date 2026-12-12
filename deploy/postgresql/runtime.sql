-- Run with psql as the owner in the dedicated Noviman database after migration.
-- Provision the non-owner login noviman_runtime separately.
BEGIN;
GRANT USAGE ON SCHEMA public TO noviman_runtime;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO noviman_runtime;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO noviman_runtime;
GRANT INSERT (username, name, email, password, phone, created_at, updated_at) ON users TO noviman_runtime;
GRANT INSERT ON admin_credits, audit_logs, bookmarks, chapters, comic_segments,
 comment_votes, comments, entitlements, follows, genre_novel, group_posts,
 group_preferences, group_user, login_history, mail_links, notification_jobs,
 notifications, novels, orders, projects, ratings, reactions, read_visits,
 reader_settings, reading_progress, reports, sessions, staff_mfa, staff_roles,
 ticket_messages, tickets, translation_groups, translation_revisions,
 translations, wallet_entries TO noviman_runtime;
GRANT UPDATE ON bookmarks, chapter_rates, comment_votes, comments, notification_jobs,
 notifications, novels, published_novels, ratings, reactions, reader_settings,
 reading_progress, reports, sessions, staff_mfa, tickets, translations TO noviman_runtime;
GRANT UPDATE (password, phone, pending_email, email, email_verified_at, preferences,
 updated_at) ON users TO noviman_runtime;
GRANT DELETE ON comment_votes, follows, group_preferences, mail_links,
 notification_jobs, reactions, sessions, staff_roles TO noviman_runtime;
GRANT INSERT (id) ON translation_records TO noviman_runtime;
GRANT UPDATE (next_attempt, delivery_nonce) ON mail_links TO noviman_runtime;
GRANT UPDATE, DELETE ON media_removals TO noviman_runtime;
GRANT EXECUTE ON FUNCTION purge_deleted_series(bigint,bigint,text,bigint,text) TO noviman_runtime;
COMMIT;
