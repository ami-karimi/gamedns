# License compliance notes

This note records the AGPL-3.0 compliance repair for the Arta fork of
HyperDNS. It is a maintenance note, not legal advice.

## What was wrong

The tracked `LICENSE` was not the canonical GNU AGPL-3.0 text. It was a
condensed 329-line / 15,914-byte abridgement of the 661-line / 34,523-byte
license published by the FSF: section bodies had been shortened or dropped
(for example, section 13's remote-network source-offer requirement and the
warranty and liability text of sections 15 and 16 were reduced), so the file
carried the AGPL-3.0 heading without the full terms.

The release workflow also copied no license file into the offline bundle,
even though `offline-bundle/README.txt` listed `LICENSE` as shipped.

## What changed

- `LICENSE` now contains the verbatim canonical text from
  https://www.gnu.org/licenses/agpl-3.0.txt (UTF-8, LF, no BOM, 661 lines,
  34,523 bytes).
- `NOTICE` records the upstream project and commit, the upstream license, the
  license applied to Arta's modifications, and where the third-party notices
  live.
- `.github/workflows/release.yml` copies `LICENSE`, `NOTICE` and the in-tree
  third-party license files into the offline bundle under `licenses/`.
- `offline-bundle/README.txt` lists those files in its manifest.

## Why LICENSE and NOTICE ship with binaries and bundles

AGPL-3.0 section 4 requires anyone conveying verbatim copies to give all
recipients a copy of the license, and section 6 covers conveying object code
(the compiled `hyperdns` binary). Section 13 additionally requires that users
interacting with a modified version over a network be offered its
Corresponding Source. Shipping `LICENSE` and `NOTICE` beside the binary, and
keeping the source URL in `NOTICE` current, is what makes the distributed
artifacts auditable. A release archive without the license text conveys the
software without the terms it is offered under.

## Third-party assets

The daemon embeds assets whose licenses differ from the AGPL and which must
travel with the binary:

- Swagger UI (`web/swagger/`): Apache License 2.0 - `web/swagger/LICENSE`.
- JetBrains Mono (`web/fonts/`): SIL Open Font License 1.1 -
  `web/fonts/LICENSE-JetBrainsMono.txt`.
- Vazirmatn (`web/fonts/`): SIL Open Font License 1.1 -
  `web/fonts/LICENSE-Vazirmatn.txt`.

The release bundle carries them under `licenses/`. Adding a new embedded
third-party asset means adding its license to the bundle as well.

## Remaining follow-up

`offline-bundle/LICENSE` is still an abridged duplicate of the old text; the
release workflow uses the root `LICENSE` and does not ship this copy. It
should be replaced with the canonical text or removed in a follow-up change.

Not legal advice.
