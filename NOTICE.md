# Vitae — modified software notice

**Modified 2026-12-25. GNU Affero General Public License version 3 only
([AGPL-3.0-only](LICENSE)).** You may copy, modify and redistribute this
covered work under that license. It comes without warranty, to the extent
permitted by law. Copyright remains with the respective authors.

## Origin and authorship

- **[Dossier](https://github.com/AienTech/dossier)**, maintained by AienTech.
  The imported history credits Alien, Ali Hassan and Nilu. The upstream
  baseline is [Dossier 1.16.0](https://github.com/AienTech/dossier/commit/4810ce947a132941817d8b5eedad8906f440cb2f)
  (2026-12-13). Its web application, desktop client, design, documentation,
  tests and packaging form the basis of Vitae.
- **[FNXDOOM/dossier](https://github.com/FNXDOOM/dossier)**, intermediate
  checkout at `9b26243d58323abb0871a762867cedda4bbc3a10`. From 2026-12-19
  through 2026-12-24, Nikhil added the Flutter client, Go service, web
  bridge, migration work, tests and documentation. The working tree also
  contained pending profile basics, language and photo work, mobile API
  changes and tests when imported on 2026-12-25. Their individual dates
  and authors were not independently established.
- **[Vitae](https://github.com/FNXDOOM/vitae)** is an independent derivative.
  The new Git history begins with an attributed snapshot. Its importer
  does not claim authorship of the imported material. No endorsement by
  the Dossier project is implied.

## Changes made for Vitae on 2026-12-25

Replaced product names and monograms, updated package and repository
metadata, adjusted corresponding labels and tests, changed the default
production image to a local build, and moved publishing workflows out of
the active workflow directory. Added this notice, a changelog, build and
installation instructions, and free access to the reviewed source for
the running build. These changes are licensed under AGPL-3.0-only.
See [CHANGELOG.md](docs/CHANGELOG.md) for subsequent changes.

`DOSSIER_*` settings, database and migration names, file formats, cookies,
device and integration identifiers, and the robots.txt token remain for
compatibility. Dossier wiki links, original demonstration media, service
endpoints, community and donation links refer to the upstream project.
The original desktop author contact and Windows runner copyright notice
are retained. The V monogram is specific to this fork.

## Other notices

- Web fonts: [font sources](docs/FONTS.md) and each family's
  `src/fonts/*/OFL.txt`. Mobile fonts: [license texts](mobile/assets/fonts/licenses).
  Preserve the copyright statements, reserved names and SIL OFL 1.1 terms.
  Roboto Regular uses the [Apache License 2.0](mobile/assets/fonts/licenses/roboto-Apache-2.0.txt).
- The inherited mobile client used [Icons8](https://icons8.com) graphics.
  Their [standard terms](https://icons8.com/license) restrict redistribution
  of the original files. On 2026-12-25 Vitae replaced all nine with original
  drawings under AGPL-3.0-only. See [asset attribution](docs/ATTRIBUTION.md)
  for historical credits and [editable artwork](scripts/mobile-icons.mjs).
- Portal definitions: [Dossier portals](https://github.com/AienTech/dossier-portals)
  (identified as CC0 in the inherited development guide). Retain the
  provider credits, links and usage notices. Access to outside services
  is governed by each provider's terms.
- Dependencies retain their own licenses. See `yarn.lock`, `desktop/yarn.lock`,
  `backend/go.mod`, `backend/go.sum` and `mobile/pubspec.lock`. Keep required
  notices with distributed dependencies and verify each final bundle,
  including Electron, Chromium, native libraries and fonts.

## Source for network users

Choose **Download source** on the sign-in screen or sidebar, or request
`/vitae-source.zip` on the same server. The ZIP includes this notice,
the license, source, migrations, configuration templates and build scripts.
There is no charge or sign-in requirement. Operators must rebuild the
archive with their changes and keep the offer accessible to all remote users.
