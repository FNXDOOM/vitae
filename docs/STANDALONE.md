# Standalone Go and Flutter Web pilot

This opt-in configuration serves the live application tracker and native Flutter API over one HTTPS origin. Go handles password sign-in, device approval, application reads and writes, and browser sign-out. **Connected apps** lists paired devices and personal tokens. Revoking a token blocks future requests from that client. Browser sign-out ends the current browser session across tabs and leaves paired devices connected.

Use an isolated database and a separate local HTTPS origin. Keep the existing deployment available. The browser sign-in and pairing forms are server-rendered Go HTML; the signed-in application is Flutter. There is no Next.js, Prisma client or Node server in this configuration.

## Build and initialize

1. Build from the repository with `go -C backend build ./cmd/dossier-backend`. The local Go module in `prisma/` embeds both SQL histories during compilation. Keep that directory beside `backend/` at build time. The executable can run without the source tree.
2. From `mobile/`, build `flutter build web --release --no-web-resources-cdn --dart-define=VITAE_STANDALONE=true`. Serve only the resulting `build/web` directory. A normal demo build in the same directory replaces the live build.
3. Set `DATABASE_URL` to a disposable `file:` database or a dedicated PostgreSQL database. For a **new empty database only**, run `dossier-backend init-db`. It applies the embedded SQL and Go tables in a transaction. PostgreSQL needs a public default schema and permission to install `citext`. This command has no upgrade path and writes no Prisma migration records. Keep fresh Go installations separate from Prisma migration tooling.
4. For an existing installation use a current, backed-up schema copy. Skip `init-db`. Normal startup checks core tables, then applies additive Go migrations, including `GoWebSession`. Existing Prisma history stays unchanged. This check does not validate every column or replace an upgrade rehearsal.
5. Inject `DOSSIER_SECRET` and the existing Argon2id `DOSSIER_PASSWORD` hash securely. For a new installation use a random secret of at least 32 characters and `dossier-backend hash-password`. It prompts twice without echo, or reads the first line from piped standard input. Only the hash goes to standard output. Do not pass passwords as arguments or put them in Flutter build flags.

## Serve

Use process environment variables; the binary does not load `.env`. Set `DOSSIER_GO_STANDALONE=true`, clear `DOSSIER_NEXT_INTERNAL_URL` and set `DOSSIER_GO_FLUTTER_DIR` to the absolute live build directory. Omitting the directory serves only the native API and browser forms. Set `DOSSIER_GO_SOURCE_ARCHIVE` to the matching reviewed `public/vitae-source.zip` before sharing the service. Verify `/vitae-source.zip` downloads that archive. The existing source packaging and Chromium test scripts use Node as a development tool.

For direct HTTPS set `DOSSIER_GO_TLS_CERT` and `DOSSIER_GO_TLS_KEY` to the server certificate chain and private key. Keep the key outside the Flutter directory. The default listener is `127.0.0.1:8081`. Alternatively use `DOSSIER_GO_TRUST_PROXY=true` only on an isolated listener behind a trusted TLS terminator that replaces `X-Forwarded-For`, `X-Forwarded-Host` and `X-Forwarded-Proto` with single verified values. Keep one Go replica while the pairing limiter is process-local.

Start `dossier-backend` without arguments. Check `/api/health` and open `/` to sign in. For a native client enter that HTTPS origin and approve its code at the generated `/pair?id=…` link. Existing [capability flags](BACKEND.md) still control optional features. Enable only the operations under test.

Go uses the existing password fingerprint and login counters. It reserves attempts before hashing, caps concurrent checks at two per process and retains global backoff across Go restarts. Sessions last 24 hours or 30 days with persistence. The year-long known-browser cookie affects throttling only. Go-issued sessions include a revocable ID; a legacy session can approve a pairing but needs a new sign-in for Flutter Web. Next.js does not check the Go session table. Do not expose the legacy server on the pilot origin or assume revocation propagates to legacy session readers.

The [browser contract](../backend/browser.openapi.yaml) requires the HttpOnly session cookie plus a matching public session ID for Flutter requests. Mutations require the same origin. Device bearer credentials cannot administer connections. Inactive tokens remain visible for manual removal. For uncertain writes preserve the original session, scope, request body and idempotency key. If the session ended, reconcile persisted results before attempting another change.

## Local verification and rollback

Run `go -C backend test -tags=integration ./...` and, from `mobile/`, `flutter analyze` and `flutter test`. With the live build, Playwright Chromium and repository development dependencies installed, set `DOSSIER_TEST_STANDALONE_WEB=1` and run `go -C backend test -race -tags=integration -count=1 -run '^TestStandalone' ./internal/api`. The fixture starts a temporary loopback HTTPS server with a test certificate, creates a disposable database, signs in, syncs, reloads, approves a phone and signs out. For PostgreSQL point `DOSSIER_TEST_POSTGRES_URL` only at a disposable test cluster with database creation rights.

To roll back a local trial, stop the pilot, restore the previous frontend and bridge configuration, and clear the standalone, TLS, Flutter and source settings. Keep the existing database and Go tables intact. A fresh pilot database is disposable. Never run `init-db` against production.

## Remaining dependencies

The original application remains necessary for OAuth and connector flows, provider calls, AI jobs, generated document edits and restores, PDF rendering, imports, exports and additional web workflows. Some Flutter links still target legacy web pages. The standalone pilot cannot complete those handoffs. Browser parity, schema upgrades, production data measurements, real devices and providers, deployment observation and coordinated rollback remain release gates. See the [migration checklist](MIGRATION_CHECKLIST.md).
