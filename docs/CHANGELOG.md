# Vitae changelog

Dates use ISO 8601. Record changes to covered software with their dates,
including any changes to installation, migrations or the source offer.

## Unreleased

### 2026-12-27 — Document themes

- Fresh Go installations include the 16 built-in document themes. Existing
  installations retain their current themes. Added an optional read-only
  style catalog for standalone clients. PDF rendering still uses the bridge.

### 2026-12-27 — Standalone source downloads

- Added `vitae-source` for reviewing and building the source archive with Go.
  The sign-in page links to the license from that archive. When configured,
  the ZIP must contain `vitae/NOTICE.md` and `vitae/LICENSE` at startup.

### 2026-12-27 — Standalone document recovery

- Paired devices can check earlier unit rewrites and whole-document jobs
  through standalone Go. The two checks are independently disabled by default.
  Flutter keeps pending requests when checks are disabled. Starting AI work
  still requires the signed bridge.

### 2026-12-25 — Initial fork

- Imported Dossier 1.16.0 and the existing FNXDOOM web, Go and Flutter work,
  including pending local edits. See [NOTICE.md](../NOTICE.md) for provenance.
- Adopted the Vitae name and V monogram. Updated repository and release
  links, package metadata, installation guidance and brand-specific tests.
- Replaced nine inherited Icons8 assets with original navigation icons
  and retained the historical attribution.
- Kept existing storage, authentication, integration and configuration
  identifiers. No new migration is required by the branding changes.
- Added a build-time source archive, network download links and license
  information. Parked automated publishing workflows for review.
