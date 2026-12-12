# Noviman · نویمَن

The Go backend for Noviman’s Persian reading website and Flutter Android reader. One executable serves the RTL website, `/api/v1`, and private comic media. The binary embeds the templates, Vazirmatn font, and 24 original covers. PostgreSQL is the only server database. **Upgrading an existing installation requires the [cutover procedure](docs/postgresql.md) before starting the new binary.**

## Local preview

Use Go 1.27.4 or newer, PostgreSQL 17 or later with `pg_trgm` available, and a local role that can create a disposable database. These commands assume local peer authentication on Debian.

```sh
git clone https://github.com/The-Specter-X/noviman-go.git
cd noviman-go
go build -trimpath -o noviman ./cmd/noviman
createdb noviman_preview
export NOVIMAN_DSN='postgresql:///noviman_preview?host=/var/run/postgresql'
export NOVIMAN_MFA_KEY="$(openssl rand -hex 32)"
./noviman migrate
./noviman seed-demo
./noviman rotate-staff-key admin
./noviman serve
```

Open **http://127.0.0.1:8000**. Run the seed once. Store the displayed setup key for the demo administrator in an authenticator. Keep the same local MFA key across restarts or rotate the demo factor again. Uploaded media lives under `var/`.

| Demo account | Walkthrough |
| --- | --- |
| `reader` | Open **شهر آخرین ستاره‌ها**. The first three chapters are free. This reader owns chapter 4 from ماه‌نویس and has 120 sample coins. Select another group on the same chapter to see the ownership boundary. |
| `translator` | Open `/workspace` to edit a ماه‌نویس project, save a draft or schedule a translation in Tehran time. |
| `admin` | Open `/admin` to create novels and groups, assign projects and moderate reports. Use `/tickets` to reply to readers. |

All three local accounts use `Noviman-demo-2026!`. The demo seeder refuses populated databases and production mode.

## PostgreSQL and website staff

Run `./noviman migrate` explicitly with the database owner, then run the service with a limited login. See the [database guide](docs/postgresql.md) for the one-time import, grants, backups and rollback. The server checks its schema on startup. It never auto-creates a database.

Staff sign in through the website, including a phone browser. Android device tokens cannot sign in as staff. Translator project membership is independent of the staff roles.

1. For a new administrator, register a regular user, verify their email, then set up the authenticator on `/account`. With the database owner credentials run `./noviman make-admin USERNAME`. For an existing administrator imported from the prior version, use `./noviman rotate-staff-key USERNAME` at a private terminal. This replaces the factor and ends existing sessions.
2. Each candidate verifies their email and enrolls an authenticator on the website. In `/admin/users`, select the account and grant the required permissions. Saving a change invalidates the account’s sessions and old mail links. Clear all three permissions to revoke staff access.
3. Readers can report a series from its detail page or a comment from its thread on the website and Android. A repeated report by the same reader updates the existing case. A report never automatically hides content.

| Website permission | Scope |
| --- | --- |
| Comments | Review reported text and attachments, dismiss a report, hide or restore comments at `/staff/comments`. |
| Series | Add novels and comics, review reports and chapters, suspend, reactivate or delete a suspended title at `/staff/series`. Deletion requires the slug and a reason. An administrator can return it to review. |
| Support | Read tickets, respond and change ticket status at `/tickets`. |

Staff can read paid material on the website. A review is logged separately from purchases or reader activity. Only series staff and administrators may inspect suspended chapters through review routes. Purchases, translations and progress survive suspension and deletion. Only the administrator manages user details, credits, prices, assignments and privileges.

## Configuration

| Environment variable | Purpose and default |
| --- | --- |
| `NOVIMAN_DSN` | Required PostgreSQL connection string. Use a Unix socket locally or verify the server certificate for a remote connection. |
| `NOVIMAN_MFA_KEY` | 32 random bytes encoded as 64 hex digits. Required for production serving and for authenticator operations. Store separately from the database. |
| `NOVIMAN_DATA` | Runtime storage root, default `var`. Contains `public/`, `private/`, and `mail/`. |
| `NOVIMAN_LISTEN` | HTTP listening address, default `127.0.0.1:8000`. |
| `NOVIMAN_ORIGIN` | Absolute origin for email links, default `http://127.0.0.1:8000`. Set this when changing the public address or port. |
| `NOVIMAN_ENV` | Defaults to `local`. Set `production` to require an HTTPS origin, use secure session cookies and disable demo fixtures. Terminate TLS at the reverse proxy. |
| `NOVIMAN_TRUSTED_PROXIES` | Comma-separated proxy IP addresses or CIDR ranges for per-client rate limits. By default, the server uses the TCP peer address. |

The server reads process environment variables. Keep the data directory outside the public document root. In the preview, verification and recovery messages are written to private files in `NOVIMAN_DATA/mail/`. Open the link in the latest message addressed to the account. External email delivery requires a mail transport.

## Deploy public access for the website and APK

The Android preview connects to `https://medisonjan.ir/api/v1/`. Guests can open the website, browse the catalog and read free translations. Account, staff and purchased-content access is enforced by Go. On a VPS that has previously served the password-protected review site, the Nginx virtual host also needs the change below. Replacing the Go binary alone leaves Nginx’s existing configuration active.

1. In the Go service environment set `NOVIMAN_ENV=production`, `NOVIMAN_ORIGIN=https://medisonjan.ir` and `NOVIMAN_TRUSTED_PROXIES=127.0.0.1` for a local Nginx proxy. The supplied location targets `NOVIMAN_LISTEN=127.0.0.1:8000`. Match the upstream port to your existing Go service. Rotate or retire any shared demo logins before opening a seeded deployment.
2. From the checkout, install the supplied location with `sudo install -m 0644 deploy/nginx/noviman-location.conf /etc/nginx/snippets/noviman-location.conf`. In the existing HTTPS `server` for `medisonjan.ir`, replace the application’s old `location /` with `include /etc/nginx/snippets/noviman-location.conf;`. Remove the old review `auth_basic` and `auth_basic_user_file` directives from this virtual host and any more-specific Noviman application locations. Preserve the site's TLS certificates, ACME configuration and other virtual hosts. The snippet explicitly cancels an inherited Basic challenge and forwards Android bearer credentials.
3. Check and activate the configuration with `sudo nginx -t && sudo systemctl reload nginx`. Complete database cutover and start the Go service with the PostgreSQL runtime login and existing media directory.
4. Check the public site and catalog from outside the VPS. The first two requests below should return 200, with JSON for the catalog. The account endpoint should return a JSON 401 for this signed-out request. A Basic challenge identifies a review rule still active on a proxy.

```sh
curl -sS -o /dev/null -w '%{http_code}\n' https://medisonjan.ir/
curl -fsS 'https://medisonjan.ir/api/v1/novels?page=1'
curl -si https://medisonjan.ir/api/v1/account
```

List only addresses reserved for your forwarding proxies. Noviman starts with its TCP peer and follows `X-Forwarded-For` from right to left while each hop is trusted. The first address outside the list gets the quota. This can be a reader or an unlisted proxy. A missing or malformed hop leaves the last verified address in use. If a CDN sits in front of Nginx, include its documented proxy ranges only when it sets or appends the actual connecting client IP. Otherwise, requests through the same CDN edge share a limit.

For an IPv4 proxy range, `192.0.2.0/24` and its IPv4-mapped IPv6 equivalent `::ffff:192.0.2.0/120` select the same addresses.

### CDN and private media

Cache successful responses from `/assets/` only. Embedded covers, CSS, JavaScript and fonts have content ETags, a five-minute browser TTL and a one-hour shared TTL. Purge changed files on deploy. Bypass shared caching for HTML, API calls, images attached to comments, the reader, accounts, tickets and all requests with credentials or any response with Set-Cookie. Keep the origin’s private files outside public paths. Confirm the CDN cannot serve a paid page or segment to a guest after a signed-in request.

For an Android debug build configured for loopback, run `adb reverse tcp:8000 tcp:8000` on the USB-connected host. Android bearer tokens last 30 days. Logout revokes the device token, and password changes invalidate all of the account’s Go sessions.

## Reader, publishing and checkout behavior

- The catalog filters by genres, translation group, status, and distinct published chapter count. Rankings include bookmarks, readers and buyers. Chapter and release lists paginate independently.
- The reader checks publication and entitlement for the exact translation before fetching its body. A comic manifest and each private WebP segment require the same authorization. Signed-in chapter responses include the saved position. Web chapter discussions load on demand. A stale device write returns HTTP 409 with the current anchor and still merges the furthest progress and completion.
- Translators can edit their assigned groups’ projects. Updates check the version and record the previous text. Publication, a durable notification job and the audit entry commit together. Workers select jobs with `FOR UPDATE SKIP LOCKED`, advance the cursor alongside deduplicated inbox rows and process up to 250 readers per transaction. A running server processes due translations every minute. Run `./noviman publish-due` for an immediate pass.
- Verified accounts can review, discuss, rate, react, vote and report. Attachments are decoded, bounded to 12 megapixels, scaled, and re-encoded as WebP. Administrators can moderate reports. Support tickets and notifications are account-scoped.
- Android readers can spend existing wallet coins on one specific translation. The server checks its current price and balance, then records the debit and entitlement in one transaction. Automatic spending is off by default and applies only to a tapped next chapter from the same group. External coin top-ups are disabled in this preview.
- Readers can choose inbox notifications for bookmarked releases, series status changes and followed groups. Verified group owners and administrators can publish as the group on its posts page. Administrators can update a series’ publication status in the dashboard. Group posts and discussions use the same reaction choices.

### Reader accounts and fixed prices

The web admin dashboard links to `/admin/users`. Search by account ID, username, name, email or phone. Account tabs show translation ownership, orders, coin purchases, wallet entries, reading by series and chapter, chapter opens and login attempts. An administrator can credit a positive number of coins with a reason. A repeated submission uses the same ledger entry. Credits and paid top-ups are listed separately.

New paid translations use the fixed rate for their series format. Set an unset rate under **نرخ ثابت فصل‌های پولی** in the admin dashboard. The migration adopts an existing rate only when all published paid translations of that format agree. Historical prices and purchases are preserved. Choose novel or comic when creating a series.

Signed-in readers can rank any registered translation groups. Chapter and series selectors put ranked groups first, then sort remaining groups by follower count. Guest selectors use follower count. An explicit per-series choice takes precedence in the Android reader.

### Comics

Run `./noviman demo-comic` to install the optional three-panel local example. To prepare an existing translation, place numbered JPEG, PNG or WebP pages in a trusted local directory and run the import command.

```sh
./noviman import-comic 123 /absolute/path/to/pages
```

The importer processes files in natural filename order, limits decoding to 16 megapixels and 32 MiB per page, scales to at most 1080 pixels wide, and splits tall pages near quiet rows. It writes segments privately and commits the manifest only after a version check. The pure-Go WebP encoder produces lossless output.

## Verification

```sh
createdb noviman_test
export NOVIMAN_TEST_DSN='postgresql:///noviman_test?host=/var/run/postgresql'
go mod verify
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 go build -trimpath ./cmd/noviman
```

The domain and HTTP tests use isolated schemas in the disposable PostgreSQL database specified by `NOVIMAN_TEST_DSN`. These tests are skipped without it. Set `NOVIMAN_CHROMEDRIVER` to the ChromeDriver executable for a mobile-width walkthrough.

The original Vazirmatn typeface carries the SIL Open Font License in `internal/noviman/assets/fonts/OFL.txt`.
