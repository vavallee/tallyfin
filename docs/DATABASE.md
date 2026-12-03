# Database

PostgreSQL 16 or later. Tallyfin needs no extensions.

## Commands

`migrate` and `db-check` need only `TALLYFIN_DATABASE_URL` (or
`TALLYFIN_DATABASE_URL_FILE`); `rekey` also needs the keyring.

| Command | What it does |
|---|---|
| `tallyfin migrate` | Applies pending migrations, each in one transaction with its row in `schema_migrations`, then applies the role grants. |
| `tallyfin rekey` | Re-encrypts stored secrets under the first keyring key ([rotation](CONFIGURATION.md)). |
| `tallyfin db-check` | Compares the database with the binary and changes nothing. Exits non-zero unless they match. |

`migrate` changes nothing, and says why, when the database has a migration the
binary does not (an older binary), an applied file differs, or a new file is
numbered below an applied one. Only one `migrate` runs on a database at a time;
others wait.

`serve` applies pending migrations before it listens, unless
`TALLYFIN_MIGRATE_ON_START` is `false`.

## One role (default)

Point `TALLYFIN_DATABASE_URL` at a role that owns the schema. The audit log is
then **not** protected from the application by the database.

## Three roles (optional)

1. As a superuser, in the Tallyfin database, run
   [`internal/store/sql/roles.sql`](../internal/store/sql/roles.sql), then set a
   password on each role.
2. Run `tallyfin migrate` as `tallyfin_owner`.
3. Run the service as `tallyfin_app` with `TALLYFIN_MIGRATE_ON_START=false`.

| Role | May |
|---|---|
| `tallyfin_owner` | change the schema |
| `tallyfin_app` | read and write data; not change the schema or the migration ledger; only add to and read `audit_event`, except through two functions that purge entries older than 29 days and cut addresses older than 6 |
| `tallyfin_ro` | read data, except `credential`, `identity`, `session`, `api_token`, `newsletter` and `setting_secret` |

`roles.sql` assumes the `public` schema.

## Statement timeout

Tallyfin's connections cancel a statement after 30 seconds. `roles.sql` sets the
same limit on `tallyfin_app` and `tallyfin_ro` for any other client using them.
`migrate` has no limit.
