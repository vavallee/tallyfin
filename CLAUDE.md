# Tallyfin

Tautulli for Jellyfin: Go service, PostgreSQL, React web interface. Repository
`vavallee/tallyfin`, GPL-3.0. Scope authority: `docs/SCOPE.md`.

## Engineering rules

These apply to every change, by people and by agents.

### Test-driven development

1. Write a test that fails for the reason you expect. Run it and see it fail.
2. Write the least code that makes it pass.
3. Refactor with the tests green.

No production code without a test that failed first. A bug fix starts with a
test that reproduces the bug. A pull request that adds behaviour without tests
is not ready for review.

### Clean code

- Functions do one thing and are short enough to read without scrolling.
- Names state intent; a comment explains why, never what.
- No dead code, no commented-out code, no speculative abstractions.
- No duplication: the third copy is refactored, not pasted.
- Errors are handled where they occur or returned with context. Never ignored.
- Dependencies point inward: domain logic does not import HTTP or SQL packages.

### Security

- Every outbound request goes through the API manager. No package constructs
  its own `http.Client`.
- Every route declares its role and token scope, and a test asserts both.
- Secrets never reach logs, error messages or API responses.
- User-scoped data is filtered in SQL, before `LIMIT`.

### Licensing

Tallyfin is GPL-3.0. Tautulli (GPL-3.0) logic may be ported, with attribution in
the file header. Jellyfin (GPL-2.0) code is never copied: Tallyfin only consumes
its network API. Check the license of every new dependency before adding it;
anything incompatible with GPL-3.0 is disqualifying.

## Workflow

- All changes land by pull request to `main`, with CI green.
- Commits are authored as `vavallee`.
- Nothing homelab-specific (hostnames, addresses, cluster names) is committed:
  this repository is public.
