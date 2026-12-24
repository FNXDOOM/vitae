# Vitae

Vitae is a self-hosted job search workspace for one person. Keep a career
profile, tailor a résumé and cover letter to each opening, and track
applications from draft to offer. You control the database and choose
which integrations can access your data.

**Modified from Dossier · [AGPL-3.0-only](LICENSE) · [Attribution and changes](NOTICE.md) · [Changelog](CHANGELOG.md)**

## Features

- Build profiles from existing documents, organize skills and experience,
  and export themed résumés and letters as PDFs.
- Save postings, compare requirements with profile evidence and track
  applications on a board, in a table or on the dashboard.
- Optionally use a local or hosted AI provider for drafting and revision.
  Review generated documents before sending them.
- Connect job sources, scheduled searches, Gmail, Google Calendar or an
  MCP client as needed. Export, restore and back up your data.
- Run the desktop shell against a local or hosted server, or use the
  Flutter companion in demo mode or with a paired server.

## Architecture

| Component | Responsibility |
| --- | --- |
| `src/app`, `src/components`, `src/lib` | Next.js web UI, server actions, HTTP routes, authentication, document jobs, scheduling and PDF rendering |
| `prisma/` | PostgreSQL and SQLite schemas, migrations, seed data and generated client inputs |
| `backend/` | Optional private Go service for the mobile API, using the same database. Next.js exposes the bridge at `/api/mobile/v1`. |
| `mobile/` | Flutter client with local demo data and a paired native mode |
| `desktop/` | Electron shell and packaging for an embedded server or a remote installation |
| `docker/`, `Dockerfile`, `compose*.yml` | Development environment, production image, startup and migrations |
| `site/` | Separate static project website |

## Installation

Start with a clean checkout of [FNXDOOM/vitae](https://github.com/FNXDOOM/vitae)
or extract the source ZIP and enter its `vitae/` directory. You can build
from the ZIP without Git. This fork builds locally; no published image or
installer is required.

### Docker Compose

Use Docker with Compose, a POSIX shell and OpenSSL. Run these commands in
the project root. Build before adding any private configuration. Use a new
directory for each release and keep the database volume and secrets safe.

```sh
docker build -t vitae:local .
umask 077
test ! -e .env && {
  echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"
  echo "DOSSIER_SECRET=$(openssl rand -base64 32)"
  echo "DOSSIER_TELEMETRY=off"
} > .env
docker run --rm -it vitae:local hash-password
```

Enter a new password twice. Add the printed hash as `DOSSIER_PASSWORD=`
followed by the entire `argon2id:…` value in `.env`. If the file already
exists, preserve the previous secrets and supply only missing settings.

```sh
docker compose -p vitae -f compose.production.yml up -d
docker compose -p vitae -f compose.production.yml ps
```

The app waits for PostgreSQL, migrates the database and seeds the built-in
themes. Visit [localhost:3000](http://localhost:3000) and sign in. If startup
fails, inspect `docker compose -p vitae -f compose.production.yml logs app`
locally. Keep logs private. Use `stop` with the same Compose options to
stop the services without removing their volumes.

### Local Node.js development

Use Node.js 24 with the Yarn version pinned in `package.json` (enable
Corepack), a writable data directory and either PostgreSQL or SQLite.
Install dependencies and generate both clients **before** setting an
SQLite URL.

```sh
corepack enable
yarn install --immutable
yarn generate
node node_modules/playwright-core/cli.js install --only-shell chromium
yarn hash-password
```

Copy `.env.example` to `.env` without overwriting existing settings.
For a local SQLite installation set `DATABASE_URL=file:/absolute/path/vitae.db`
outside the source tree, set `DOSSIER_DATA_DIR` to another private writable
directory, then configure the hash and secret below. Install Chromium's
system dependencies if required by your OS.

```sh
yarn prisma migrate deploy
yarn prisma db seed
yarn dev --hostname 127.0.0.1
```

Use a locally built production image for network access. For development,
restart after changing reviewed sources to refresh the download. See
[development](DEVELOPMENT.md), [Go setup and capability flags](backend/README.md)
and [Flutter setup](mobile/README.md). The optional services are outside
the default production Compose stack.

## Configuration

The original `DOSSIER_*` names remain valid. See [.env.example](.env.example)
for integration settings and [backend/.env.example](backend/.env.example)
for the Go process. The examples contain development placeholders.

| Setting | Purpose |
| --- | --- |
| `DOSSIER_PASSWORD` | Required Argon2id hash from `hash-password`. Never use the plaintext password. |
| `DOSSIER_SECRET` | Stable random secret of at least 32 characters for sessions and stored credentials. Back it up separately. |
| `POSTGRES_PASSWORD` | Strong, URL-safe database password for production Compose. |
| `DATABASE_URL` | Connection URL for direct runs. Production Compose constructs this internally. |
| `DOSSIER_DATA_DIR` | Writable backup and export directory. Production Compose mounts `/data`. |
| `DOSSIER_TELEMETRY` | Set to `off` to decline the upstream usage ping. See [Privacy](PRIVACY.md). |
| `DOSSIER_PUBLIC_URL` | Public HTTPS origin for Google redirects when configured. |

Keep secrets in private runtime configuration. Never place credentials,
personal documents, database files or exports in tracked files, `public/`,
build arguments or `NEXT_PUBLIC_*` variables. A hosted model can receive
the profile and documents used for its requests. Review [Security](SECURITY.md)
and [Privacy](PRIVACY.md) before enabling integrations.

## Deployment

1. Review licensing and source contents as described below. Build with
   `yarn build` or the Docker instructions above from the same reviewed
   tree as all companion services.
2. Keep one web instance per database. Terminate TLS at a reverse proxy,
   forward the original host and scheme, and leave the database and Go
   listener private. Set `DOSSIER_PORT` to change the loopback port.
3. Verify `/api/health`, sign-in, backups and a representative PDF. Confirm
   the source ZIP is downloadable from the public origin without credentials.
   Keep `/vitae-source.zip` and `/vitae-license.txt` outside proxy login
   gates and stale caches. Do not expose a development server.
4. Preserve the exact build artifact, source ZIP and checksums together.
   Publishing workflows are inactive. Review every target and license
   before enabling them or distributing binaries.

### Upgrades

Back up the database, data volume and secrets first. Build the reviewed
revision, keep the Compose project name and persistent storage unchanged,
and restart with the production Compose command. Check migrations and the
source offer again. For rollback, restore the matching application, source
archive and pre-upgrade database together. Review [mobile migration
constraints](MIGRATION_CHECKLIST.md) before enabling mixed writers.

## Corresponding source

The sign-in page, sidebar, setup guide and **Settings → About** link to the
free source download. The connected mobile screen has a code button.
API integrators should surface the same link wherever users interact with
the service. A different web, Go or client revision requires its own matching
source offer. Never assume a moving branch represents a deployed version.

`yarn build` verifies [the source inventory](source-manifest.json) and packs
the project into `public/vitae-source.zip` before compiling. Only reviewed
paths and SHA-256-checked contents enter the ZIP. Text uses LF endings.
The license and notice are also served at `/vitae-license.txt`. Keep both
files with the standalone server's `public/` directory and copy `.next/static`
to `.next/standalone/.next/static` when packaging manually.

After editing, review **all** changed and new files for secrets, licensing
and completeness, date the changes, and stage the intended files. Run
`yarn source:review`, inspect and stage `source-manifest.json`, then use
`yarn source:pack` to inspect the ZIP. The manifest is a publication
allowlist; pattern checks cannot recognize every credential. Build in a
clean checkout. Include any additional build inputs, modified dependencies,
installation scripts and interface definitions before deployment.

```sh
curl -fsS http://127.0.0.1:3000/vitae-source.zip -o /tmp/vitae-check.zip
cmp public/vitae-source.zip /tmp/vitae-check.zip
```

For Docker, compare with the archive **inside** the running image or its
build log checksum. Check that a fresh extraction builds. Keep source
available for as long as required by [the license](LICENSE), including
alongside any binary downloads.

## Verification

Run `yarn typecheck`, `yarn lint` and `yarn test` with a dedicated test
database. The database suite clears test data. The Playwright suite
(`yarn test:e2e`) requires a production build, Chromium and a disposable
PostgreSQL database. Run `go test ./...` from `backend/` and `flutter test`
from `mobile/`. See [development checks](DEVELOPMENT.md#tests-and-checks).

## Known limitations

One user per installation. Background jobs, nightly backups and the PDF
browser run in the web process. Flutter web is demo-only. Some integrated
services and historical guides remain upstream Dossier resources.

## Acknowledgements

Vitae builds on [Dossier](https://github.com/AienTech/dossier) by AienTech
and contributors, and the [FNXDOOM fork](https://github.com/FNXDOOM/dossier).
See [NOTICE.md](NOTICE.md) for authorship, historical asset credits and the
bundled font licenses. Covered changes
remain under the [GNU AGPL version 3 only](LICENSE), without warranty.
