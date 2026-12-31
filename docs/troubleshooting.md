# When something doesn't work

[Home](../README.md) · [Installation](install.md) · [Account setup](authentication.md)

## Terminal says command not found

If you just unpacked the archive, open its folder and try `./yhmcli --version`. If that works, check `command -v yhmcli` and the [PATH instructions](install.md). If macOS blocks an unnotarized download, use the tagged source build.

## I don't see an app password option

Some accounts can't create an app password. Check [Yahoo's instructions](https://help.yahoo.com/kb/account/sln15241.html). Never substitute your normal password. If Yahoo already works in Apple Mail, try [the read-only connection](authentication.md#apple-mail).

## My Mac asks for permission

Mail access can trigger an Automation prompt for the calling app. If you declined earlier, review System Settings → Privacy & Security → Automation. Direct Yahoo access can instead trigger a Keychain dialog, particularly after an update. Check the program and source before approving access.

## Apple Mail can't identify my account

Open Mail, check that your Yahoo inbox is syncing and use the exact email address from Accounts. The adapter needs a unique enabled account using SSL on `imap.mail.yahoo.com` port 993. It stops when two accounts match. Don't change a working mail server just to satisfy the beta.

## A receipt is missing

Check the selected folder and the account first. Try listing folders, widening the dates and removing extra filters. A full page can have a continuation cursor. Read any warnings. Synced data can be incomplete, and a provider may hide older results. Direct search uses IMAP. Apple Mail looks at subject, sender and message text, which can be slow. Narrow with `--after` or `--from` before increasing `--timeout`.

## Yahoo returned too many results

A single IMAP response line can contain up to 1 MiB. A large folder can reach this limit when Yahoo returns all matching message IDs together. Narrow a list or search with `--after` and `--before`. For `mail delta`, the line limit can stop a sync below the 250,000-ID maximum. Delta has no date filters. Keep the last successful token and use a date-limited search for the messages you need.

## The ID stopped working

List the folder again. Copy the entire ID from a fresh result using the same connection and account. Moves, mailbox identity changes and index rebuilds can invalidate old IDs. Don't edit the ID.

## The app refuses a change

Check whether you selected Apple Mail or enabled `--no-write`, `--no-send` or a command allowlist. Check only the relevant settings. Don't paste an environment dump into an issue. Use a review or dry run first. Keep protections in place if an assistant or another person's policy set them.

## I don't know if the email sent

Stop before trying again. Check Yahoo Sent and Drafts. A message might have been accepted for some recipients or sent while the original draft stayed behind. A successful SMTP submission means acceptance by Yahoo. It cannot confirm arrival.

## Still stuck?

Please [open an issue](https://github.com/sghanna/yhmcli/issues/new?template=bug_report.md) with the version, connection, macOS version and a short example using made-up details. Even one clear sentence about where you got stuck is helpful. For a security issue, [report privately](../SECURITY.md).
