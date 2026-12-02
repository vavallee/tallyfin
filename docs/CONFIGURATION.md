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
| `TALLYFIN_HTTP_ADDR` | no | `:8080` | Listen address |
| `TALLYFIN_PUBLIC_URL` | no | `http://localhost:8080` | Absolute `http` or `https` URL that browsers use |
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

## Help & Info

The Help & Info page lists every variable. A secret shows only `configured` or
`not set`.
