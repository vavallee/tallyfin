<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.png">
    <img src="docs/assets/logo-light.png" alt="Tallyfin" width="500">
  </picture>
</h1>

Playback monitoring, history, statistics and notifications for
[Jellyfin](https://jellyfin.org): what [Tautulli](https://tautulli.com) is for
Plex.

> **Status: pre-alpha.** This repository is a rewrite that starts from an empty
> history. Nothing here is usable yet. The scope is being written down in
> `docs/SCOPE.md` before any feature code lands.

## Goals

- **Feature parity with Tautulli** as the baseline, for every feature Jellyfin's
  API can support: live activity, watch history, statistics and graphs, users
  and libraries, notifications, newsletters, imports and exports.
- **One API manager.** A single policy layer for every outbound call (Jellyfin
  servers, notification targets) and every inbound one (tokens, scopes, rate
  limits).
- **Security from the first commit.** Tallyfin holds a Jellyfin administrator
  credential and your users' viewing history, and is built on that assumption.

## Design constraints

- Tallyfin is a separate service that observes Jellyfin over its HTTP API and
  websocket. It is not a Jellyfin plugin and contains no Jellyfin code.
- Supported servers: Jellyfin 10.11 and 12.x.
- Go backend, PostgreSQL, React web interface.
- Developed test-first. See [CLAUDE.md](CLAUDE.md) for the engineering rules.

## Security

Report vulnerabilities privately; see [SECURITY.md](SECURITY.md).

## License

[GPL-3.0](LICENSE). Tallyfin is not affiliated with Jellyfin, Tautulli or Plex.
