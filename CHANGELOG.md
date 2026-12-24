# Release notes

## 1.0.0-beta.3 · December 24, 2026

**This release supports Apple silicon Macs running macOS 15 or later.** Beta.2 was the last release for Intel Macs. Source builds now require Go 1.27.5 or later.

Claude reviewed beta.2 and supplied regression tests. Codex implemented the fixes and added tests for related cases.

- Read mixed text in order, including text after attachments. HTML tables and headings have clearer spacing. The reader lists unnamed files and warns when it can recover only part of a message.
- Save intact attachments individually by ID. The client refuses to save a damaged part or forward a message with invalid base64. A missing closing boundary alone can still allow forwarding. Check the original if you see an incomplete-message warning. If a save stops partway through, the error lists files already written.
- Preserve binary data in quoted-printable attachments and normalize line endings in attached email text. Reject an attached email with an unknown transfer encoding instead of relabeling its contents.
- Keep decoded sender names in quotes. Flag malformed sender headers and identify the header that prevents a reply.
- When you reply to your own sent message, use the original To recipients unless Reply-To directs the reply elsewhere. Reply-all includes Cc. Neither copies the original Bcc list.
- Reset the IMAP and SMTP timeout as data moves. Apple Mail still uses one timeout per bridge call. Distinguish explicit server refusals from uncertain outcomes after a lost response. Check the mailbox before retrying.
- Report how many folder names the full IMAP listing skipped because it could not decode them. Keep other Apple Mail batch results when a message changes.
- Reject unknown command names in deny lists. Warn when no result row contains a selected field. Wrap repeated batch results only once.

We tested this beta offline with synthetic messages and simulated connections. Live Yahoo sign-in, changes and delivery remain unverified.

## 1.0.0-beta.2 · December 24, 2026

### New in this beta

- Search selected folders together and follow a conversation from a message ID on either backend.
- Filter by Cc, participant and attachment presence. Search headers without reading bodies.
- Report per-folder coverage, skipped folders and truncated scans. Keep every location when consolidating matching headers.
- Apply repeated command restrictions together. Preserve dry-run and write protections when switches repeat.

### Fixes recommended by AGY

AGY (Antigravity) reviewed the Go client. We checked all 13 groups of findings and used offline tests to verify the fixes. For example, custom flags containing `UID 101` could make the client assign message 102 to the wrong ID.

- Keep IMAP message IDs, dates and sizes separate from flag keywords and body text. Check the starting folder before scanning a thread. Honor oldest-first searches when choosing the IMAP scan window.
- Use In-Reply-To for conversation IDs when References is missing. Match Apple Mail recipients by name or address and report missing data without losing other batch results.
- Preserve downloaded email attachments byte for byte after transfer decoding. Warn on missing closing boundaries and number unnamed email files.
- Escape stderr warnings with `--wrap-untrusted`, clarify folder previews and reject stdin bodies over 25 MiB.

## 1.0.0-beta.1 · December 23, 2026

First public beta, currently undergoing testing. A Go CLI for Yahoo Mail on macOS.

- Read a Yahoo account already synced in Apple Mail.
- Connect directly with an app password for IMAP and SMTP, including drafts, organization and delivery.
- Preview actions offline, review recipients and limit commands for scripts and assistants.
- Use JSON, tab-separated output, paging and folder change tracking.
- Download Apple silicon or Intel builds and follow the included guides.

Apple Mail checks included listing a synced inbox and reading messages individually and in a batch. Direct Yahoo sign-in, changes and end-to-end delivery still need testing. We cross-compiled the Intel build and tested the Apple silicon build. The binaries are ad hoc signed and not notarized. See [the quick start](README.md) and [security notes](docs/security.md).
