# Release notes

## 1.0.0-beta.1 · December 23, 2026

First public beta, currently undergoing testing. A Go CLI for Yahoo Mail on macOS.

- Read a Yahoo account already synced in Apple Mail.
- Connect directly with an app password for IMAP and SMTP, including drafts, organization and delivery.
- Preview actions offline, review recipients and limit commands for scripts and assistants.
- Use JSON, tab-separated output, paging and folder change tracking.
- Download Apple silicon or Intel builds and follow the included guides.

Apple Mail checks included listing a synced inbox and reading messages individually and in a batch. Direct Yahoo sign-in, changes and end-to-end delivery still need testing. We cross-compiled the Intel build and tested the Apple silicon build. The binaries are ad hoc signed and not notarized. See [the quick start](README.md) and [security notes](docs/security.md).
