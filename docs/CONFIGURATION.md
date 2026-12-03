# Configuration

Tallyfin reads its configuration from environment variables when it starts
(`internal/config`). It refuses to start if any value is invalid, and reports
every problem in one message. No message contains a secret value.

## Secrets from files

Each secret can be set as `NAME` or as `NAME_FILE`, the path of a file holding
it, such as a Kubernetes Secret volume or a Docker secret. The file form keeps
the secret out of the process environment. Setting both is an error. Leading
and trailing whitespace, including the newline `echo` writes, is removed.

## Variables

| Variable | Secret | Default | Rule |
|---|---|---|---|
| `TALLYFIN_DATABASE_URL` | yes | none, required | PostgreSQL connection URL |
| `TALLYFIN_KEYRING` | yes | none, required | `id:base64-key[,id:base64-key…]`. The first key encrypts new values; the others still decrypt older ones. Each key decodes to 32 bytes; ids are 1–32 of `A-Z a-z 0-9 _ -`; ids and keys are unique. |
| `TALLYFIN_SESSION_KEY` | yes | none, required | Base64, decoding to at least 32 bytes; must differ from every keyring key |
| `TALLYFIN_HTTP_ADDR` | no | `:8080` | Listen address, `host:port` or `:port` |
| `TALLYFIN_PUBLIC_URL` | no | `http://localhost:8080` | Absolute `http` or `https` URL that browsers use. With `https`, responses carry `Strict-Transport-Security`. |
| `TALLYFIN_ALLOWED_HOSTS` | no | none | Comma-separated host names or addresses, without scheme or port, answered to besides the public URL's and `localhost`, `127.0.0.1`, `::1` |
| `TALLYFIN_TRUSTED_PROXIES` | no | none | Comma-separated addresses or CIDR prefixes of reverse proxies. A prefix of length zero is refused. |
| `TALLYFIN_MIGRATE_ON_START` | no | `true` | `false` makes `serve` refuse to start while a migration is pending ([three roles](DATABASE.md)) |
| `TALLYFIN_CACHE_DIR` | no | `/var/lib/tallyfin/cache` | Absolute path; created if missing; must be writable |
| `TALLYFIN_EXPORT_DIR` | no | `/var/lib/tallyfin/exports` | Absolute path; created if missing; must be writable |

Generate a key with `openssl rand -base64 32`. A keyring with one key:

```sh
TALLYFIN_KEYRING="k1:$(openssl rand -base64 32)"
```

To rotate encryption keys:

1. Put a new key first and keep the old one after it (`k2:<new>,k1:<old>`).
2. Stop the service and run `tallyfin rekey`. It re-encrypts every stored
   secret under the first key in one transaction, or changes nothing.
3. Remove the old key.

`rekey` needs only `TALLYFIN_DATABASE_URL` and `TALLYFIN_KEYRING` (or their
`_FILE` forms).

`TALLYFIN_SESSION_KEY` is a single key. Separate keys for sessions, CSRF, API
tokens and setup are derived from it. Changing it invalidates all of them.

## Host names

A request whose `Host` is not an allowed name is answered 421
`host_not_allowed`. This stops DNS rebinding, where a web page points its own
domain at your server. It includes the server's LAN address: if you browse to
it by address, add the address to `TALLYFIN_ALLOWED_HOSTS` or set it in
`TALLYFIN_PUBLIC_URL`. `/healthz` and `/readyz` answer under any name.

Until sign-in is built, those two are also the only routes that answer without a
credential; the rest of the API returns 401.

## Reverse proxies

`X-Forwarded-For`, `X-Forwarded-Proto`, `X-Forwarded-Host`, `Remote-User` and
`Remote-Groups` are removed unless the connection comes from an address in
`TALLYFIN_TRUSTED_PROXIES`. List only your proxies: any client inside a listed
range can state its own address.

## Commands that need less

`serve` needs the whole configuration. `healthcheck` reads only
`TALLYFIN_HTTP_ADDR`, and succeeds when `/readyz` on this host answers 200.

## Help & Info

The Help & Info page lists every variable. A secret shows only `configured` or
`not set`.
