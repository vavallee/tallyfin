// Package ingest connects to each Jellyfin server, turns what it sends into the
// inputs of the play rules (internal/domain/play) and stores the result
// (docs/ARCHITECTURE.md 5).
//
// Each server has one worker, held by a lease so that only one replica works on
// a server. Every input is applied and stored in one transaction.
package ingest
