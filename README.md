# Noviman · نویمَن

The Go backend for Noviman’s Persian reading website and Flutter Android reader. One executable serves the RTL website, `/api/v1`, and private comic media. The binary embeds the templates, Vazirmatn font, and 24 original covers. MariaDB is the primary database. SQLite provides the same application locally.

## Local preview

Install Go 1.27.4 or newer, then run the following commands.

```sh
git clone https://github.com/The-Specter-X/noviman-go.git
cd noviman-go
go build -trimpath -o noviman ./cmd/noviman
./noviman seed-demo
./noviman serve
```

Open **http://127.0.0.1:8000**. Each command applies pending migrations. Run `seed-demo` once on an empty local database. Subsequent starts only need `./noviman serve`. SQLite, uploaded images and private files live under `var/`. The server supports a static build with `CGO_ENABLED=0`.

| Demo account | Walkthrough |
| --- | --- |
| `reader` | Open **شهر آخرین ستاره‌ها**. The first three chapters are free. This reader owns chapter 4 from ماه‌نویس and has 120 sample coins. Select another group on the same chapter to see the ownership boundary. |
| `translator` | Open `/workspace` to edit a ماه‌نویس project, save a draft or schedule a translation in Tehran time. |
| `admin` | Open `/admin` to create novels and groups, assign projects and moderate reports. Use `/tickets` to reply to readers. |

All three local accounts use `Noviman-demo-2026!`. The demo seeder refuses populated databases and production mode.

## MariaDB on Debian

Install Debian’s `mariadb-server` package. Create an empty UTF-8 database and a local application user with database-scoped migration privileges. Substitute your local password in the example.

```sql
CREATE DATABASE noviman CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE USER 'noviman'@'127.0.0.1' IDENTIFIED BY 'your-local-password';
GRANT ALL PRIVILEGES ON noviman.* TO 'noviman'@'127.0.0.1';
```

```sh
export NOVIMAN_DB=mariadb
export NOVIMAN_DSN='noviman:your-local-password@tcp(127.0.0.1:3306)/noviman'
./noviman migrate
./noviman seed-demo       # optional, empty local database only
./noviman serve
```

| Environment variable | Purpose and default |
| --- | --- |
| `NOVIMAN_DB` | `sqlite` (default) or `mariadb` |
| `NOVIMAN_DSN` | SQLite filename or MySQL driver DSN. The default SQLite filename is `NOVIMAN_DATA/noviman.sqlite`. |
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
3. Check and activate the configuration with `sudo nginx -t && sudo systemctl reload nginx`. Deploy and restart the Go service with its existing data directory and database.
4. Check the public site and catalog from outside the VPS. The first two requests below should return 200, with JSON for the catalog. The account endpoint should return a JSON 401 for this signed-out request. A Basic challenge identifies a review rule still active on a proxy.

```sh
curl -sS -o /dev/null -w '%{http_code}\n' https://medisonjan.ir/
curl -fsS 'https://medisonjan.ir/api/v1/novels?page=1'
curl -si https://medisonjan.ir/api/v1/account
```

List only addresses reserved for your forwarding proxies. Noviman starts with its TCP peer and follows `X-Forwarded-For` from right to left while each hop is trusted. The first address outside the list gets the quota. This can be a reader or an unlisted proxy. A missing or malformed hop leaves the last verified address in use. If a CDN sits in front of Nginx, include its documented proxy ranges only when it sets or appends the actual connecting client IP. Otherwise, requests through the same CDN edge share a limit.

For an IPv4 proxy range, `192.0.2.0/24` and its IPv4-mapped IPv6 equivalent `::ffff:192.0.2.0/120` select the same addresses.

## Existing website and Android installations

The Go backend follows the existing domain schema and versioned API. Novel, canonical chapter, translation, group, user and entitlement IDs retain their original meanings. [Website source](https://github.com/The-Specter-X/noviman/tree/b902ecd32c883a8a98310c504bcbd36c079f93ab) · [Android reader](https://github.com/The-Specter-X/noviman-app) · [Go routes](internal/noviman/routes.go)

1. Start with a copy of the existing Noviman database after applying its Laravel migrations, including the bundled mobile migration. Use the same database engine. Keep the original application and a backup available for rollback.
2. Copy the contents of Laravel’s `storage/app/public/` into `NOVIMAN_DATA/public/` and `storage/app/private/` into `NOVIMAN_DATA/private/`. Preserve relative paths.
3. Point the Go server at the copy and run `./noviman migrate`. It adopts the domain tables and adds its own session, single-use email-link, and migration records. Keep the existing origin to preserve novel, chapter, translator, ticket and cover URLs.
4. Sign in again on the web and Android with the existing username or email and password. Laravel bcrypt hashes are supported. Laravel cookies, Sanctum tokens, and old verification/reset links expire at cutover from the user’s perspective. Request fresh links from Go. Check representative accounts, entitlements, progress and media before switching traffic. Use a single active backend for writes at cutover.
5. Migration preserves the password hashes of imported demo accounts. Before opening a migrated preview to public traffic, rotate the shared passwords or retire those logins. The Laravel and Go demo seeders each create three named accounts and 36 additional sample readers.

For an Android debug build configured for loopback, run `adb reverse tcp:8000 tcp:8000` on the USB-connected host. Android bearer tokens last 30 days. Logout revokes the device token, and password changes invalidate all of the account’s Go sessions.

## Reader, publishing and checkout behavior

- The catalog filters by genres, translation group, status, and distinct published chapter count. Rankings include bookmarks, readers and buyers. Chapter and release lists paginate independently.
- The reader checks publication and entitlement for the exact translation before fetching its body. A comic manifest and each private WebP segment require the same authorization. Progress saves separately from explicit completion. A stale device write returns HTTP 409 with the current anchor and still merges the furthest progress and completion.
- Translators can edit their assigned groups’ projects. Updates check the version and record the previous text. Publication, notifications and audit entries commit together. A running server processes due translations every minute. Run `./noviman publish-due` for an immediate pass.
- Verified accounts can review, discuss, rate, react, vote and report. Attachments are decoded, bounded to 12 megapixels, scaled, and re-encoded as WebP. Administrators can moderate reports. Support tickets and notifications are account-scoped.
- Android readers can spend existing wallet coins on one specific translation. The server checks its current price and balance, then records the debit and entitlement in one transaction. Automatic spending is off by default and applies only to a tapped next chapter from the same group. External coin top-ups are disabled in this preview.
- Readers can choose inbox notifications for bookmarked releases, series status changes and followed groups. Verified group owners and administrators can publish as the group on its posts page. Administrators can update a series’ publication status in the dashboard. Group posts and discussions use the same reaction choices.

### Reader accounts and fixed prices

The web admin dashboard links to `/admin/users`. Search by account ID, username, name, email or phone. Account tabs show translation ownership, orders, coin purchases, wallet entries, reading by series and chapter, chapter opens and login attempts. Visit and login timelines begin with this migration. An administrator can credit a positive number of coins with a reason. A repeated submission uses the same ledger entry. Credits and paid top-ups are listed separately.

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
go mod verify
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 go build -trimpath ./cmd/noviman
```

The test suite defaults to temporary SQLite databases. To run the domain and HTTP tests on MariaDB, set `NOVIMAN_TEST_MARIADB_DSN` to an **empty disposable database**. Set `NOVIMAN_CHROMEDRIVER` to a matching ChromeDriver executable for the real-browser walkthrough. CI runs these checks.

The original Vazirmatn typeface carries the SIL Open Font License in `internal/noviman/assets/fonts/OFL.txt`.
