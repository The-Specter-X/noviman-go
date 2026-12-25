# Noviman · نویمَن

The Go backend for Noviman’s Persian reading website and Flutter Android reader. One executable serves the RTL website, `/api/v1`, and private comic media. The binary embeds the templates, Vazirmatn font, and 24 original covers. PostgreSQL is the only server database. **Upgrading an existing installation requires the [cutover procedure](docs/postgresql.md) before starting the new binary.**

## Local preview

Use Go 1.27.5 or newer, PostgreSQL 17 or later with `pg_trgm` available, and a local role that can create a disposable database. These commands assume local peer authentication on Debian.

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

For a new install use an empty PostgreSQL database. For an existing 001_core installation, back up and stop services before applying migration 002 in place. Upgrade Go before distributing the new Android reader. Run `./noviman migrate` as its owner, apply the [runtime grants](deploy/postgresql/runtime.sql) and start the service with a limited login. The [database guide](docs/postgresql.md) covers setup, checks and backups. The service refuses a mismatched schema.

Usernames use 3–30 ASCII letters, digits or underscores and are stored lowercase. Every password requires 10–128 visible ASCII characters with uppercase and lowercase letters, a digit and punctuation. This applies to every role, including administrators, at creation, change and sign-in. Passwords use Argon2id with a random 16-byte salt, 32 MiB memory, three passes, one lane and a 32-byte result. The process permits two concurrent derivations. Independently generated session tokens have SHA-256 digests in PostgreSQL.

Readers sign in with their username or email address and password. Changing the email requires the current password and takes effect immediately. Email ownership is unverified. There is no email delivery or password recovery service. Do not rely on an email address as evidence of account ownership. Every staff sign-in requires a fresh TOTP code. Staff sessions last one day.

Staff sign in through the website, including a phone browser. Android device tokens cannot sign in as staff. Translator project membership is independent of the staff roles.

On the account page, enter the current password under **راه‌اندازی ورود دومرحله‌ای کارکنان**. Scan the private QR with Aegis or another TOTP app and confirm the first code within ten minutes. For same-device setup, enter the Base32 key manually using SHA-1, six digits and a 30-second period. The Go binary generates the QR using its compiled-in QR library. Nothing extra needs to be installed on the server. The QR expires with enrollment. The pending seed in `sessions.enrollment` and the confirmed seed in `staff_mfa.secret` are encrypted with AES-256-GCM and bound to the account. The separate `NOVIMAN_MFA_KEY` stays outside PostgreSQL. Treat the QR and key as secrets. A used code cannot be used again.

1. For a new administrator, register a regular account and enroll the authenticator on `/account`. Confirm the user's identity independently. Run `./noviman make-admin USERNAME` as the database owner. For a lost authenticator use `./noviman rotate-staff-key USERNAME` in a private terminal. Rotation displays a new QR and manual key, and revokes existing sessions. Keep that terminal out of logs.
2. Each staff candidate enrolls an authenticator on the website. In `/admin/users`, select their account and grant only the needed permissions. Changes invalidate the account's sessions. Clear all three permissions to revoke staff access.
3. Readers can report a series from its detail page or a comment from its thread on the website and Android. A repeated report by the same reader updates the existing case. A report never automatically hides content.

| Website permission | Scope |
| --- | --- |
| Comments | Review reported text and attachments, dismiss a report, hide or restore comments at `/staff/comments`. |
| Series | Add novels and comics, review reports and chapters, suspend, reactivate or delete a suspended title at `/staff/series`. Deletion requires the slug and a reason. An administrator can return it to review. |
| Support | Read tickets, respond and change ticket status at `/tickets`. |

Staff can read paid material on the website. A review is logged separately from purchases or reader activity. Only series staff and administrators may inspect suspended chapters through review routes. Purchases, translations and progress survive suspension and reversible deletion. Only the administrator manages user details, credits, prices, assignments and privileges.

### Removing a series

Suspend the series first. The ordinary delete action is reversible. Restoring moves it back to suspended for review. Use suspension for a temporary legal restriction or moderation investigation.

For permanent removal, an administrator opens **حذف دائمی و غیرقابل بازگشت** on a deleted series at `/staff/series?state=deleted`. Enter the exact slug, a reason or case reference, the current password and a new authenticator code. Keep confidential case materials outside this form. A successful purge is audited and cannot be undone through the website.

The database transaction removes the catalog entry, chapters, translations, revisions, discussions, ratings, reports, bookmarks and segment manifests. Purchases, wallet and order records, progress and visits survive. The series name, chapter number and team remain as historical labels for recorded activity. Account holders can see their own history on `/account/removed`. Purging issues no automatic credits. Evaluate any refund obligations separately.

The worker removes unreferenced managed files in batches every minute. Monitor `media_removals` for retries. Imported source directories, backups, external storage and any copies on devices are outside this process. Check those separately for a takedown and reapply removals after restoring an older backup.

## Configuration

| Environment variable | Purpose and default |
| --- | --- |
| `NOVIMAN_DSN` | Required PostgreSQL connection string. Use a Unix socket locally or verify the server certificate for a remote connection. |
| `NOVIMAN_MFA_KEY` | 32 random bytes encoded as 64 hex digits. Required for production serving and for authenticator operations. Store separately from the database. |
| `NOVIMAN_COMIC_ORIGIN` | HTTPS download domain, without a path. |
| `NOVIMAN_COMIC_SECRET` | Parspack Secure Download signing secret for the protected comics directory. Use both host settings together. |
| `NOVIMAN_DATA` | Runtime storage root, default `var`. Contains public comment images and private local panels. |
| `NOVIMAN_LISTEN` | HTTP listening address, default `127.0.0.1:8000`. |
| `NOVIMAN_ORIGIN` | Public website origin, default `http://127.0.0.1:8000`. Use the external HTTPS origin in production. |
| `NOVIMAN_ENV` | Defaults to `local`. Set `production` to require an HTTPS origin, use secure session cookies and disable demo fixtures. Terminate TLS at the reverse proxy. |
| `NOVIMAN_TRUSTED_PROXIES` | Comma-separated proxy IP addresses or CIDR ranges for per-client rate limits. By default, the server uses the TCP peer address. |

The server reads process environment variables. Keep the data directory outside the public document root. Keep the database owner password, MFA key and download signing secret separate. The download host setup is described in the [comic publishing guide](docs/parspack.md).

## Deploy public access for the website and APK

The Android preview connects to `https://medisonjan.ir/api/v1/`. Guests can open the website, browse the catalog and read free translations. Account, staff and purchased-content access is enforced by Go.

1. In the Go service environment set `NOVIMAN_ENV=production`, `NOVIMAN_ORIGIN=https://medisonjan.ir` and `NOVIMAN_TRUSTED_PROXIES=127.0.0.1` for a local Nginx proxy. The supplied location targets `NOVIMAN_LISTEN=127.0.0.1:8000`. Match the upstream port to your existing Go service. Never expose demo accounts on a public service.
2. From the checkout, install the supplied location with `sudo install -m 0644 deploy/nginx/noviman-location.conf /etc/nginx/snippets/noviman-location.conf`. Include it in the existing HTTPS server block for this domain. Preserve TLS and ACME configuration and other virtual hosts. Forward the real client IP and Android bearer credentials.
3. Check and activate the configuration with `sudo nginx -t && sudo systemctl reload nginx`. Start the Go service with the PostgreSQL runtime login and private media directory.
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
- The reader checks publication and entitlement for the exact translation before fetching its body. Private comic delivery uses checked local segment requests or short-lived IP-bound Parspack links. Signed-in chapter responses include the saved position. Web chapter discussions load on demand. A stale device write returns HTTP 409 with the current anchor and still merges the furthest progress and completion.
- Translators can edit their assigned groups’ projects. Updates check the version and record the previous text. Publication, a durable notification job and the audit entry commit together. Workers select jobs with `FOR UPDATE SKIP LOCKED`, advance the cursor alongside deduplicated inbox rows and process up to 250 readers per transaction. A running server processes due translations every minute. Run `./noviman publish-due` for an immediate pass.
- Signed-in accounts can review, discuss, rate, react, vote and report. Attachments are decoded, bounded to 12 megapixels, scaled, and re-encoded as WebP. Administrators can moderate reports. Support tickets and notifications are account-scoped.
- Android readers can spend existing wallet coins on one specific translation. The server checks its current price and balance, then records the debit and entitlement in one transaction. Automatic spending is off by default and applies only to a tapped next chapter from the same group. External coin top-ups are disabled in this preview.
- Readers can choose inbox notifications for bookmarked releases, series status changes and followed groups. Group owners and administrators can publish as the group on its posts page. Administrators can update a series’ publication status in the dashboard. Group posts and discussions use the same reaction choices.

### Reader accounts and fixed prices

The web admin dashboard links to `/admin/users`. Search by account ID, username, name, email or phone. Account tabs show translation ownership, orders, coin purchases, wallet entries, reading by series and chapter, chapter opens and login attempts. An administrator can credit a positive number of coins with a reason. A repeated submission uses the same ledger entry. Credits and paid top-ups are listed separately.

New paid translations use the fixed rate for their series format. Set an unset rate under **نرخ ثابت فصل‌های پولی** in the admin dashboard. Choose novel or comic when creating a series.

Signed-in readers can rank any registered translation groups. Chapter and series selectors put ranked groups first, then sort remaining groups by follower count. Guest selectors use follower count. An explicit per-series choice takes precedence in the Android reader.

### Comics

Use the [Parspack publishing guide](docs/parspack.md) to prepare WebP files on your own machine and serve them directly from the protected download domain. Only the manifest goes to the VPS. Signing uses Parspack's Nginx Secure Download protocol. A remote chapter never falls back to proxying image bytes. Permanent removal lists external files in `remote_removals` for the storage operator.

```sh
# Workstation, with numbered, pre-cut static WebP panels
./noviman prepare-comic ./panels ./prepared

# VPS, after uploading the generated comics folder to the download host
./noviman register-comic 123 ./manifest.json
```

For local storage use `./noviman import-comic 123 ./panels`. Both paths require an existing comic translation and reject unsuitable input without resizing, splitting or re-encoding. The local demo command `./noviman demo-comic` creates a synthetic sample. The separate comment attachment pipeline still sanitizes user uploads.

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
