# Security and privacy

[Home](../README.md) · [Report a security problem](../SECURITY.md) · [Account setup](authentication.md)

You can run `yhmcli --version` and `--dry-run` without signing in. The program has no hosted intermediary, telemetry, background synchronization or local mailbox database. Mail, your terminal, your shell and any AI assistant have their own storage and privacy settings.

## Apple Mail

yhmcli asks the running Mail app for information with macOS Apple Events. It passes request data as JSON through standard input to a fixed script. It does not read Mail's database, ask for Full Disk Access or retrieve your Yahoo password. Apple handles sign-in and syncing.

The bridge verifies a single configured account and checks message identity on retrieval. It can read messages, including private attachments, and save files when explicitly requested. Content searches may cause Mail to download messages. This beta exposes no mailbox changes or delivery through that connection.

The [macOS Automation grant](https://support.apple.com/guide/mac-help/mchl07817563/mac) applies to the calling host. Other scripts from that host may have more power. Turn off the host's Mail permission to stop that route. Read-only mode limits yhmcli's commands.

## Direct Yahoo

- Use one dedicated [app password](https://help.yahoo.com/kb/account/sln15241.html) per installation. Enter it only in the masked field in `auth setup` or at the hidden Terminal prompt in `auth login`. It may permit reading, writing and sending. No provider-enforced read-only scope has been established.
- The Go client verifies certificates and hostnames for [Yahoo's IMAP and SMTP endpoints](https://help.yahoo.com/kb/imap-settings-sln4075.html), `imap.mail.yahoo.com:993` and `smtp.mail.yahoo.com:465`. TLS starts before authentication. `doctor` contacts those servers without logging in.
- The password goes into macOS Keychain under `com.github.sghanna.yhmcli.app-password.v1`. The address is the item key. The account registry under `~/.config/yhmcli/accounts.json` contains addresses. When yhmcli writes the registry, it restricts the directory and file to the owner. Reading an existing registry leaves its permissions unchanged. Local privileged software and password copies in memory remain risks.
- To disconnect, use [the sign-out steps](authentication.md#disconnect). Local logout and server-side revocation are separate. If the registry update fails, retry logout with the exact address to clear a potential orphaned Keychain item.

### Guided sign-in on Mac

The embedded setup page runs in a nonpersistent WebKit view. Its only browser action opens the fixed Yahoo Security link in the default browser when requested. The page accepts the generated app password in a masked field. It clears the field on submission and passes the address and code to the local client in memory. The client verifies IMAP before storing the code. Clipboard history, browser extensions on Yahoo’s site and privileged local software can still expose a copied password. The HTML file on disk is a sample-only demonstration.

## Message handling

Review recipients, blind copies, sender, message text and attachments before delivery. A preview is informational. A later command can see different file bytes or a changed draft. The program does not retry a send. If delivery may have succeeded, check Sent before another attempt.

Treat downloaded files and HTML as untrusted. yhmcli does not add a macOS quarantine marker to saved attachments. Check the file type and source before opening one. Use a new directory you control. An EML export may include sensitive headers. Forwarding rebuilds the attached message and may invalidate digital signatures. Quoted messages and attached files may contain private information even if blind-copy headers are removed for sending.

Keep shell history, captured output, address lists, IDs, draft previews, paging cursors and sync tokens private. Prefer `--body -` for sensitive content and `--token -` for sync state. Avoid shell tracing. Local switches and untrusted-text markers help prevent mistakes but cannot contain an unrestricted assistant.

## What has been checked

The beta includes offline tests for identity checks, confirmation gates, local file handling, mocked Keychain operations, synthetic Apple Mail responses, IMAP protocol behavior and SMTP with a test server. An anonymous connection check reached both Yahoo endpoints. We also read a synced Yahoo inbox through Apple Mail. A second listing showed the same read flags for the sampled messages. These checks don't validate your account's eligibility, interactive permissions, real mailbox changes or end-to-end delivery.

During development, direct IMAP sign-in and a single Inbox header read succeeded. The setup window was tested with fictional credentials. No live write or send was part of that check.
