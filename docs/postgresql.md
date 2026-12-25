# PostgreSQL on Debian 13

For a new installation use an empty database. Existing installations with the matching 001_core migration upgrade in place. The command refuses unrelated schema histories.

## Upgrade from 001_core

Verify the backup, stop writers and run the owner commands below with the new binary. Allow a maintenance window for a users table rewrite and the creation of two indexes. Reapply the runtime grants and restart the service before distributing Android 0.5.0. No reseed or reset is needed. A second migration run is safe.

The database generates a persistent UUID for each account. It is an identifier, never a credential. Only the authenticated account and login responses include it. Preserve it in backups. An older reader with a valid saved session can verify its ownership with the upgraded service when updating to 0.5.0.

## Install

Debian 13 ships PostgreSQL 17. Use the latest security updates for the chosen major version. The [PostgreSQL Debian repository](https://www.postgresql.org/download/linux/debian/) also offers newer majors. The Go application uses `pgx` and needs no PostgreSQL client library at runtime. The CI matrix includes PostgreSQL 17, 18 and 19.

For a new local installation using Debian's default packages, install PostgreSQL and create two non-superuser roles. These examples assume a matching Linux service user named `noviman_runtime` and peer authentication over the Unix socket. Adapt role names or authentication to your setup. Web administrators have no Linux or PostgreSQL login.

```sh
sudo apt install postgresql postgresql-contrib
sudo -u postgres createuser --no-superuser --no-createdb --no-createrole noviman_owner
sudo -u postgres createuser --no-superuser --no-createdb --no-createrole noviman_runtime
sudo -u postgres createdb -O noviman_owner -E UTF8 noviman_clean
```

Connect as the owner using your configured authentication method. A local owner DSN using peer auth requires the matching Linux user. If using a password, supply it via a protected PostgreSQL credentials file. Keep the listener local and use certificate-verified TLS for remote database connections. The dedicated owner must have permission to create the trusted `pg_trgm` extension. Only trusted owners should have CREATE privileges on the application schema.

```sh
export NOVIMAN_DSN='postgresql:///noviman_clean?host=/var/run/postgresql'
./noviman migrate
psql "$NOVIMAN_DSN" -v ON_ERROR_STOP=1 -f deploy/postgresql/runtime.sql
```

The owner runs migrations and applies the runtime grants from the same release. The service uses its own restricted role. Keep the owner credentials outside the web service. Example service values for a local Unix socket follow.

```sh
NOVIMAN_DSN='postgresql:///noviman_clean?host=/var/run/postgresql'
NOVIMAN_ENV=production
NOVIMAN_ORIGIN=https://medisonjan.ir
NOVIMAN_LISTEN=127.0.0.1:8000
NOVIMAN_TRUSTED_PROXIES=127.0.0.1
NOVIMAN_DATA=/var/lib/noviman
```

Generate `NOVIMAN_MFA_KEY` once with `openssl rand -hex 32`. Put the value in a protected service environment file and an encrypted offline backup. Use the same key for the server and staff operator commands. Set the private media host separately as described in [Parspack delivery](parspack.md). Never seed demo users in production.

## Check the installation

1. Verify the service starts with runtime credentials. Register a reader, log in with the username and email, and save progress.
2. Enroll a staff candidate using the account page. Confirm the person's identity independently. Run `./noviman make-admin USERNAME` as the database owner to bootstrap an administrator. A fresh code is required on the next sign-in.
3. Check that the selected administrator can manage roles but a regular reader cannot. Check a locked and an owned translation, a comic, resume position and wallet balances.
4. Before moving a test domain to a freshly seeded database, upgrade test devices to at least 0.5.0 or clear storage on older previews. Numeric IDs can be reused after a reset.

## Routine releases and recovery

Back up PostgreSQL and media before changing releases. Keep encrypted off-host backups of the database, media and durable keys. Verify restores into an isolated database. Use consistent base backups and WAL archiving where a periodic dump leaves too much exposure. A major PostgreSQL upgrade is a separate operation using PostgreSQL's supported tools.

When a release adds a migration, stop writers, run the matching owner migration, reapply grants, then restart with runtime credentials. Validate before reopening access. An application rollback that needs an earlier schema also needs a matching backup. Preserve any subsequent financial activity when planning recovery.

Monitor worker errors and check `media_removals` for retries. Review `remote_removals` for approved permanent takedowns on external storage. Reapply takedowns after restoring backups.
