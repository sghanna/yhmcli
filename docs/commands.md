# Command reference

`yhmcli` v1.0.0-beta.4 is a public prerelease with multi-folder search and Apple Mail threads. Use this reference to read mail, preview changes and inspect delivery details before sending. Begin with [authentication](authentication.md) for account setup and [security](security.md) for credential and data handling. See [scripting](scripting.md) for automation and the [README](../README.md) for installation.

## Find a command

```sh
yhmcli --help
yhmcli mail --help
yhmcli mail drafts --help
yhmcli mail send --help
```

Every command accepts `-h` or `--help`. Long option names must be spelled in full. Common options can appear before the command or after its subcommands.

Examples use `you@yahoo.com` and reserved example recipient addresses. Replace `$id`, `$first`, `$second`, `$draft`, `$cursor`, `$conversationId` and `$token` with values returned by your own account. Copy IDs exactly. Keep IDs, tokens, message output and downloaded files private.

## Choose a backend and account

The default backend is `imap`. It connects directly to Yahoo using an app password stored in macOS Keychain. `apple-mail` reads the selected Yahoo account through Apple Mail on macOS.

```sh
yhmcli --backend imap --account you@yahoo.com mail list --top 5
yhmcli --backend apple-mail --account you@yahoo.com mail list --top 5
```

| Capability | Direct IMAP | Apple Mail |
| --- | --- | --- |
| Account selection | Explicit address or the sole registered account | Explicit address required |
| Account checks | Local registry, with optional IMAP login check | Selected account's local Mail configuration |
| Read commands | All commands documented below | Folders, list, search, drafts list, get, batch, attachments and header-based threads |
| Writes and sending | Supported with confirmation | Unsupported |
| Thread | Single-folder conversation or bounded header scan | Bounded header scan |
| Delta | Requires UIDONLY | Unsupported |
| One-folder listing order | Mailbox UID, reflecting addition to the folder | Received date, with native ID as a tie breaker |
| Date filters | IMAP calendar days | Local calendar days |
| Search query | Literal text across headers and body | Case-insensitive substring in subject, sender or message text |
| EML source | Original bytes retrieved over IMAP | Mail's text representation, which may change 8-bit content |

Apple Mail must be open, synced and allowed through macOS Automation permission. Exactly one enabled Mail account must match the supplied address and use `imap.mail.yahoo.com` on port 993 with TLS. There is no automatic fallback between backends. Body search can cause Mail to download message content. Narrow searches by date or sender to reduce work.

IDs belong to an account and backend. IMAP IDs begin with `y1.` and include folder identity and UIDVALIDITY. Apple Mail IDs begin with `am1.` and include local account, folder and message identity. Refresh a listing after moving a message or rebuilding Mail's index. Keep the same backend and account for subsequent commands.

## Common options

| Option | Meaning |
| --- | --- |
| `--backend imap\|apple-mail` | Choose the connection, default `imap` |
| `--account ADDRESS` | Select the Yahoo account |
| `--timeout SEC` | IMAP and SMTP inactivity timeout or total Apple Mail bridge timeout. Default 60 seconds, range 1–600 |
| `--json` | Emit JSON |
| `--plain` | Emit tab-separated rows without column headings |
| `--select FIELDS` | Select comma-separated row fields, such as `id,subject` |
| `--concise` | Remove `body` and `bodyPreview` from result rows |
| `--results-only` | Remove the JSON list envelope, including cursors and delta metadata |
| `--wrap-untrusted` | Escape and wrap external text fields and stderr warnings in `<untrusted>` tags |
| `--dry-run` | Preview arguments offline without credentials, network calls or writes |
| `--force` | Explicitly confirm a change or send |
| `--no-write` | Block mailbox changes, downloads, setup, login, logout and sends |
| `--no-send` | Block SMTP submission while permitting drafts and other changes |
| `--no-input` | Disable CLI prompts |
| `--enable-commands-exact PATHS` | Permit only the specified comma-separated command paths |
| `--enable-commands PATHS` | Permit named commands or groups and their descendants |
| `--disable-commands PATHS` | Block named commands or groups and their descendants |

`--json` and `--plain` are mutually exclusive. `--select` uses top-level field names and removes unselected row fields. JSON list envelopes retain metadata unless `--results-only` removes the envelope. `--wrap-untrusted` marks content for a downstream reader and changes field values. It does not make message content trustworthy.

A dry run previews supplied arguments. It does not validate message IDs against a mailbox, read attachment files, resolve reply recipients or establish that Yahoo will accept an operation. It does not resolve a default account from the local registry. A preview for multiple folders reports the full `folders` list and omits the singular `folder` field. With Apple Mail, an offline preview reports `supported` even for an unavailable command.

`--review` is available on send, reply, forward and draft send. It builds or reads the message and shows resolved recipients, subject, text and attachment names without submitting or changing the mailbox. Use it separately from `--dry-run`. Combining them is rejected. A review can read local attachment files and requires an account. Reviewing an existing message or draft uses direct IMAP.

Mailbox changes, logout and sends ask for confirmation in an interactive terminal. Scripts must supply `--force`. Login always needs an interactive hidden prompt. Explicit downloads save without a confirmation prompt. `--no-input` does not control macOS permission dialogs. Safety switches and allowlists are local controls and do not narrow Yahoo credential permissions.

### Environment defaults

Command-line values override `YHMCLI_BACKEND`, `YHMCLI_ACCOUNT`, `YHMCLI_MAIL_FOLDER`, `YHMCLI_TIMEOUT` and `YHMCLI_SELECT`. Boolean switches enabled through the environment remain enabled when flags are omitted.

| Variable | Purpose |
| --- | --- |
| `YHMCLI_BACKEND` | `imap` or `apple-mail` |
| `YHMCLI_ACCOUNT` | Yahoo account address |
| `YHMCLI_MAIL_FOLDER` | Default folder for list, delta, search and positional threads. Unset or empty means `INBOX` |
| `YHMCLI_ENABLE_COMMANDS_EXACT` | Exact command-path allowlist |
| `YHMCLI_ENABLE_COMMANDS`, `YHMCLI_DISABLE_COMMANDS` | Command or group allowlist and denylist |
| `YHMCLI_TIMEOUT` | Timeout in seconds, range 1–600. Unset or empty means 60 |
| `YHMCLI_SELECT` | Comma-separated output fields |
| `YHMCLI_JSON`, `YHMCLI_PLAIN`, `YHMCLI_CONCISE`, `YHMCLI_RESULTS_ONLY` | Output switches |
| `YHMCLI_WRAP_UNTRUSTED` | External-text wrapping |
| `YHMCLI_DRY_RUN`, `YHMCLI_NO_WRITE`, `YHMCLI_NO_SEND`, `YHMCLI_NO_INPUT` | Safety switches |

Boolean values accept `1`, `true`, `yes`, `on`, `0`, `false`, `no`, `off` or an empty value, without case sensitivity. There is no environment equivalent for `--force`. Neither noninteractive input nor an environment setting automatically confirms an operation. If both an environment allowlist and a command-line allowlist are present, the command must pass both. Paths use dots, such as `mail.folders.list`. Group rules also match descendants. For example, `mail.drafts` matches every draft command. Any matching deny rule blocks execution, even when an allow rule matches. Each name in a deny list must be an exact, case-sensitive command or group such as `mail.send` or `mail.drafts`. An unknown name stops the command before account access. An explicitly empty allowlist permits no commands.

```sh
yhmcli --enable-commands mail --disable-commands mail.drafts mail list --dry-run
yhmcli --enable-commands-exact mail.list,mail.get mail list --dry-run --json
```

## Version and connection checks

### `version` and `--version`

```sh
yhmcli version --json
yhmcli --version
```

Show the installed version without accessing an account. `version` supports the usual output formatting. `--version` prints the executable name and version directly.

### `doctor`

```sh
yhmcli --backend imap doctor --timeout 30 --json
```

Check certificates, TLS and advertised capabilities on Yahoo IMAP port 993 and SMTP port 465 without logging in. This makes network connections and cannot prove that account credentials work. Apple Mail mode does not support `doctor`.

### `whoami`

```sh
yhmcli whoami --account you@yahoo.com --json
yhmcli --backend apple-mail --account you@yahoo.com whoami --json
```

Direct mode resolves the selected local account without logging in. Apple Mail mode verifies the selected Mail account's local configuration.

## Authentication

See [authentication](authentication.md) for the complete setup procedure. These preview examples do not register or remove credentials.

### `auth setup`

```sh
yhmcli auth setup --dry-run
```

Remove `--dry-run` in an interactive Mac terminal to start the [guided window](authentication.md#guided-mac-setup). Direct mode only. The optional `--account` or `YHMCLI_ACCOUNT` fixes the address. Setup checks Yahoo IMAP before saving a new credential in Keychain. It refuses existing registrations. The window requires input and local writes. Disabling `auth.login` also blocks `auth.setup`. For an exact allowlist, specify `auth.setup` explicitly.

### `auth login`

```sh
yhmcli auth login --account you@yahoo.com --dry-run
```

Direct mode only. Requires `--account`. For an actual login, remove `--dry-run` in an interactive terminal and enter the app password only at the hidden prompt. The command verifies IMAP before saving to Keychain. It refuses an already registered account. SMTP login is checked when submitting a message. Never put an app password in arguments, environment variables or message text.

### `auth list`

```sh
yhmcli auth list --json
yhmcli --backend apple-mail --account you@yahoo.com auth list --json
```

Direct mode lists local registered addresses. Apple Mail mode returns only the explicitly selected account after checking its configuration.

### `auth status`

```sh
yhmcli auth status --account you@yahoo.com --json
yhmcli auth status --account you@yahoo.com --check --json
yhmcli --backend apple-mail --account you@yahoo.com auth status --check --json
```

Direct mode without `--check` reports local registration and account count. `--check` verifies IMAP login and reports UIDONLY support. In Apple Mail mode, both forms inspect local configuration. Mail manages authentication and synchronization.

### `auth logout`

```sh
yhmcli auth logout --account you@yahoo.com --dry-run
```

Direct mode only. Removes the selected local credential and registration after confirmation. Yahoo revocation is a separate action in Yahoo Account Security. Use `--account` when more than one local account is registered.

## List and search

### Shared listing options

`mail list`, `mail search` and `mail drafts list` share these options. Drafts list chooses the Drafts folder itself and does not accept `--folder`.

| Option | Meaning |
| --- | --- |
| `-f`, `--folder FOLDER` | Folder path, default `INBOX` or `YHMCLI_MAIL_FOLDER` |
| `-n`, `--top N` | Page size, default 25, range 1–10000 |
| `-u`, `--unread` | Only unread messages |
| `--flagged` | Only starred messages |
| `--from TEXT` | Sender filter |
| `--to TEXT` | To-recipient filter |
| `--subject TEXT` | Subject filter |
| `--after YYYY-MM-DD` | Received on or after the date |
| `--before YYYY-MM-DD` | Received before the date |
| `--order newest\|oldest` | Order, default `newest` |
| `--cursor ID` | Continue after the last message ID of the previous page |

Filters combine. In direct mode, one text filter per search can contain non-ASCII characters. Empty search values and control characters are rejected. Keep the folder, order and filters unchanged when using a cursor. JSON includes `nextCursor` when a page is full. A final full page can be followed by an empty page.

### `mail list`

```sh
yhmcli mail list --folder INBOX --unread --flagged --top 10 --json
yhmcli mail list --after 2026-01-01 --before 2026-02-01 --order oldest --json
yhmcli mail list --folder INBOX --top 25 --cursor "$cursor" --json
```

List message metadata without marking messages read. Direct listings may report `hasAttachments` as `null`. Fetch the message to establish attachment status. Apple Mail listings omit some fields available from a full message. Direct mode warns when UIDONLY is unavailable because older mail may be hidden.

### `mail search [QUERY]`

```sh
yhmcli mail search 'receipt' --from store@example.org --top 10 --json
yhmcli mail search --to reader@example.org --subject Invoice --after 2026-01-01 --json
```

Search with the shared listing options. `QUERY` is optional and literal. It is not a provider-specific query language. Apple Mail searches can be slow when checking message bodies.

### Search across folders

Choose one account and backend first. Search the inbox, sent messages and archive together with `--scope conversation`. To choose specific folders, repeat `--folder` with paths from `mail folders list`. The two forms are mutually exclusive. An ordinary search still uses the selected folder, which defaults to Inbox.

```sh
yhmcli mail search receipt --scope conversation --no-body --json
yhmcli mail search --folder INBOX --folder Archive --participant lee@example.org --json
yhmcli mail search --cc team@example.org --has-attachment --scan-limit 50 --json
```

| Option | What it checks |
| --- | --- |
| `--cc TEXT` | One case-insensitive substring in a Cc address or display name |
| `--participant TEXT` | A substring in From, To or Cc. It excludes Bcc. Check the actual addresses before attributing a reply. |
| `--has-attachment` | Apple Mail’s attachment count or IMAP MIME structure. No file download. Inline and named parts can differ between providers. Apple Mail may not know about files in messages it has not downloaded. A zero count there is inconclusive. |
| `--no-body` | Match free text against sender or subject only. Without it a literal query may also search message contents. Use `--from` or `--subject` for non-ASCII text in metadata-only IMAP searches. |
| `--scan-limit N` | Inspect up to N candidate headers per folder. Default 250, range 1–10000. |
| `--scope conversation` | Resolve Inbox, Sent and Archive in this account. Other folders require explicit paths. |

These options, more than one explicit folder, and the new thread mode below use a bounded scan. Choose at most 32 explicit folders. Apple Mail inspects a window in Mail’s own collection order before applying filters. IMAP search starts with the highest matching UIDs by default. With `--order oldest`, it starts with the lowest. Some filters run after that first selection, so a limited window can miss matches. A date range limits matches. It cannot bring an older message into a truncated Apple Mail window. Check the reported scan bounds before interpreting results.

Apple Mail matches `--to` against recipient names and addresses. A bounded header search uses the decoded To field. Before a body search reads text, it checks any requested recipient against Mail’s recipient list. Empty text may mean a genuinely empty message or one that Mail hasn’t downloaded. If the search needs that text, the client reports incomplete coverage.

The client merges matches by received time. Undated matches sort last and trigger a warning. A missing date on an unrelated message does not affect the order. A date filter can still leave gaps when Mail cannot establish whether a message falls within the window. Search defaults to newest first, with a global `--top` of 25. A matching Message-ID and identical full headers after line-ending normalization consolidate copies into one result with a `locations` array of folder and message IDs. Each location keeps its own read and flag state. Delivery headers can differ across copies without breaking a thread when the author, recipients, date, subject and reply headers agree. This comparison does not inspect bodies. Bounded scans reject `--cursor`. Existing one-folder searches without these options keep their original paging.

Keep the JSON envelope when coverage matters.

- `searchedFolders` and `failedFolders` show which folders responded and which could not be searched. Each entry in `failures` gives a folder and a reason code. If all fail, the command returns an error.
- `coverage` gives the inspected count and scan truncation for each responding folder. `scanned` is the total for those folders. The outer `truncated` also accounts for the result limit.
- `complete` is true only when the selected scan finished without reported gaps or truncation. It applies to the chosen folders and filters. Apple Mail can only see mail synced to this Mac. Missing headers and incomplete synchronization may hide connections.
- Read `warning` and stderr. `--select` keeps the envelope. `--results-only` discards it. An incomplete empty result cannot establish that a message is absent.

## Read messages

### `mail get ID`

```sh
yhmcli mail get "$id" --json
yhmcli mail get "$id" --format text
yhmcli mail get "$id" --format html --json
yhmcli mail get "$id" --format eml --out ./message.eml --dry-run
```

`--format` accepts `full`, `text`, `html` or `eml`, default `full`. Full results include message fields and the preferred body, choosing HTML when available. Text and HTML formats convert from the available alternative when needed. HTML is emitted as text and is never rendered or used to fetch remote images.

`--out FILE` is valid only with `--format eml`. Remove `--dry-run` to save to a new file. Existing paths are refused. Without `--out`, EML goes to binary stdout and requires redirection or a pipe. EML to stdout cannot be combined with `--json`, `--plain`, `--wrap-untrusted` or `--select`. The client refuses raw EML output to a terminal. Direct IMAP also bounds an individual response literal to 100 MiB and a response to 256 MiB, so oversized messages can fail retrieval.

Mixed messages show readable text in order, including text after an attachment. The reader chooses one version of alternative text and HTML. A damaged part triggers a warning. You can still read usable parts and save intact attachments by ID. A damaged attachment cannot be saved, and the client can refuse to forward a damaged message. An unparseable sender appears with a warning and must be verified before replying. Other messages in a batch remain available. The reader accepts spaces, tabs and omitted padding in otherwise valid base64. If a multipart message lacks its closing boundary or a quoted-printable part ends in an ambiguous soft line break, the reader keeps decodable parts and warns that content may be incomplete. A missing closing boundary alone does not prevent forwarding. Check the original before forwarding a message with that warning.

Direct reads use a read-only folder selection and BODY.PEEK. Apple Mail reads depend on locally available source. Use direct IMAP when original EML bytes matter.

### `mail batch --id ID`

```sh
yhmcli mail batch --id "$first" --id "$second" --body-format text --json
yhmcli mail batch --id "$first,$second" --body-format html --json
```

Read 1–20 IDs, including IDs from different folders in the same account and backend. Repeat `--id` or separate IDs with commas. Optional `--body-format text|html` selects the body representation. Results follow input order. Missing messages return an `unavailable` row. Apple Mail also marks a changed message unavailable in a batch. Refresh the listing before requesting that message again.

### Follow a conversation from a message

```sh
yhmcli mail thread --id "$id" --scope conversation --scan-limit 100 --json
yhmcli mail thread --id "$id" --folder INBOX --folder Sent --after 2026-01-01 --json
```

Use a row’s opaque `id` from the same account and backend. Without a folder choice, `--id` searches the original folder. Explicit folders must include that folder. The starting message takes one scan slot and remains the anchor even outside the date window. A missing, moved or stale starting message requires a new listing.

On both backends, `--id` follows exact Message-ID, In-Reply-To and References links in both directions across the selected headers. A matching subject alone never joins messages. A shared reference can link messages even when the original is missing. Check `inReplyTo` for direct reply evidence. Results are oldest first, with a default `--top 50`. Use `--complete` to lift the result cap. The per-folder scan limit still applies.

The `conversationId` on a parsed message uses the first message ID in References, then In-Reply-To, then the message’s own ID. The client checks repeated header lines in that order.

Apple Mail always uses header scans for threads. A positional conversation ID also uses a header scan in direct mode with multiple folders, `--scope`, `--no-body`, an explicit scan limit or dates. Choose exactly one starting ID form. Bounded threads omit bodies and reject `--body-format`. Use a separate authorized `mail get` for content.

### `mail thread CONVERSATION`

```sh
yhmcli mail thread "$conversationId" --folder INBOX --top 50 --body-format text --json
yhmcli mail thread "$conversationId" --folder INBOX --complete --json
```

In the original single-folder direct mode, pass a message’s `conversationId`. The command searches Message-ID, References and In-Reply-To in one folder, oldest first. `-f` or `--folder` selects that folder. `-n` or `--top` defaults to 50 and accepts 1–10000. `--body-format text|html` selects the body representation.

Use an ASCII conversation ID. A full page without `--complete` triggers a warning because more messages may match. `--complete` fetches all matching messages and ignores the page-size limit for retrieval. It can use substantial memory. Missing or unrelated threading headers can leave messages outside the result. This is a folder-scoped header search, with no cross-folder conversation reconstruction.

### `mail delta`

```sh
yhmcli mail delta --folder INBOX --top 1000 --json
yhmcli mail delta --folder INBOX --token "$token" --top 1000 --json
yhmcli mail delta --folder INBOX --token - --json
```

Direct mode only, requiring UIDONLY. `-f` or `--folder` selects the folder. `-n` or `--top` limits returned changes, default 1000, range 1–10000. `--token TOKEN` compares against prior state. `--token -` reads the token from stdin.

The first call reports current messages. Later calls report new IDs, read/star changes and removals. Rows contain `id` with read/star state, or `removed: true`. Bodies are not fetched. Repeat with the returned `deltaToken` until `deltaComplete` is true, then retain that token for the next check. Keep the JSON envelope so these fields remain available.

Each call compares three searches and can reflect concurrent changes on a later run. A folder can contain at most 250,000 messages in this snapshot and a token can contain at most 2 MiB of text. A single search response line over 1 MiB can stop a sync before it reaches those limits. Tokens contain private, unencrypted metadata. Restart without a token after an account, folder or UIDVALIDITY mismatch.

### `mail attachments ID`

```sh
yhmcli mail attachments "$id" --json
yhmcli mail attachments "$id" --save --out ./downloads --dry-run
yhmcli mail attachments "$id" --attachment-id 1 --out ./one-attachment --dry-run
```

List attachment IDs, sanitized names, content types and sizes. `--save` saves all attachments. `--attachment-id ID` selects and saves one attachment even without `--save`. `--out DIRECTORY` defaults to the current directory.

Embedded emails count as attachments, including inline `message/rfc822` and `message/global` parts in IMAP searches. Saving an attached email keeps the decoded bytes the backend supplied, including any blind-copy headers. Unnamed messages use their attachment ID, for example `message-2.eml`. Sending or forwarding rebuilds embedded messages to remove blind-copy headers.

Remove `--dry-run` only when ready to save. Choose a new download directory. The client strips path components and leading dots from attachment names, refuses existing paths and creates files with private permissions. Duplicate names require saving one attachment at a time into separate directories. `--no-write` blocks downloads. Treat saved content as untrusted.

## Organize messages

These commands require direct IMAP. The examples are offline previews. Remove `--dry-run` only after reviewing the target and intended change. Interactive execution asks for confirmation. Automated execution requires explicit `--force`.

### `mail mark ID --read|--unread`

```sh
yhmcli mail mark "$id" --read --dry-run
yhmcli mail mark "$id" --unread --dry-run
```

Set read status. Exactly one of `--read` and `--unread` is required.

### `mail flag ID [STATUS]`

```sh
yhmcli mail flag "$id" flagged --dry-run
yhmcli mail flag "$id" notFlagged --dry-run
```

Set or clear the star. Status defaults to `flagged` and accepts `flagged` or `notFlagged`.

### `mail move ID DESTINATION`

```sh
yhmcli mail move "$id" Archive --dry-run
```

Move a message to an existing folder using server MOVE support. Use the returned new message ID for later operations. If no new ID is available, list the destination again.

### `mail delete ID`

```sh
yhmcli mail delete "$id" --dry-run
```

Move the message to Yahoo's Trash folder. This requires MOVE support. The client never expunges a folder. Yahoo may later empty Trash under its own retention rules.

## Folders

### `mail folders list`

```sh
yhmcli mail folders list --json
yhmcli mail folders list --well-known drafts --json
```

List folder IDs and display names. Direct mode also returns IMAP flags and hierarchy delimiters. The full list warns how many folder names it skipped because it could not decode them. Apple Mail folder paths use slash separators.

`--well-known` selects one of `archive`, `deleteditems`, `inbox`, `junkemail`, `sent` or `drafts`. Direct mode resolves server special-use flags with known-name fallbacks. Apple Mail resolves known names among the account's top-level folders and requires a unique match.

### `mail folders create --name NAME`

```sh
yhmcli mail folders create --name Receipts --dry-run
```

Direct mode only. Create the full folder path supplied by `-n` or `--name`. Use the hierarchy convention reported by the server.

### `mail folders rename ID --name NAME`

```sh
yhmcli mail folders rename Receipts --name Purchases --dry-run
```

Direct mode only. Rename an existing user folder, using its ID from the folder list. System folders and protected names cannot be renamed. Folder deletion is unavailable.

## Compose and deliver

All commands in this section require direct IMAP mode. A successful submission means Yahoo accepted the message. It does not establish delivery. Check Sent and any draft cleanup before retrying after interruption, partial delivery or an uncertain outcome. The client never automatically retries submission or appends a second Sent copy.

### Shared composition options

| Option | Applies to | Meaning |
| --- | --- | --- |
| `-t`, `--to ADDRESS` | Send, forward, draft create/update | Repeatable recipient or comma-separated address list |
| `--cc ADDRESS`, `--bcc ADDRESS` | All composition commands | Repeatable recipient or comma-separated address list |
| `-s`, `--subject TEXT` | Send, draft create/update | Subject text |
| `-b`, `--body TEXT` | Send, reply, draft create/update | Body text, or `-` to read up to 25 MiB from stdin. Longer input fails without truncation |
| `--html` | All composition commands | Treat the supplied body or comment as HTML |
| `--attach PATH` | All composition commands | Repeatable local attachment path |
| `--review` | Send, reply, forward, draft send | Show resolved delivery details without sending |
| `--draft` | Reply, forward | Save to Drafts |

Supply at least one address for each recipient option. Empty groups are invalid. Use a full domain such as `example.org` and an ASCII mailbox address. Unicode display names are supported. Header control characters are rejected. Attachment paths can begin with `~`. Each local attachment must be a regular file no larger than 25 MiB. Actual composition reads the files. Yahoo may impose a lower limit on the entire encoded message. EML attachments have Bcc and Resent-Bcc headers removed, including nested messages.

### `mail send`

```sh
yhmcli mail send --to reader@example.org --subject Update --body 'For review' --review --no-write
yhmcli mail send --to reader@example.org --cc colleague@example.org --bcc archive@example.org --subject Update --body - --attach ./report.pdf --dry-run
```

`--to` and `--subject` are required. The body is optional. Repeat recipient and attachment options as needed. Use `--body -` during actual composition or review to read body text from stdin. An offline preview leaves stdin unread and reports a placeholder.

### `mail reply ID`

```sh
yhmcli mail reply "$id" --body 'Thanks for the update.' --review --no-write
yhmcli mail reply "$id" --reply-all --body 'Draft reply' --draft --dry-run
```

`--body` is required. `-a` or `--reply-all` includes original To and Cc recipients, removing the selected sender account even when its capitalization differs. Other addresses are deduplicated by comparing domains without regard to case and preserving case before the @ sign. The reply honors Reply-To, includes a quotation and preserves available threading headers. When you reply to your own sent message, the original To recipients receive your follow-up unless Reply-To directs it elsewhere. Use `--reply-all` to include Cc. Neither option copies the original Bcc recipients. Add `--cc`, `--bcc`, `--html` or repeated `--attach` as needed.

The subject derives from the original and receives `Re: ` when needed. Reply has no `--to` or `--subject` override. Choose either `--draft` or `--review`. Without either, the command sends after confirmation.

### `mail forward ID`

```sh
yhmcli mail forward "$id" --to reader@example.org --comment 'For review' --review --no-write
yhmcli mail forward "$id" --to reader@example.org --attach ./notes.txt --draft --dry-run
```

`--to` is required. `-c` or `--comment` supplies optional introductory text. A dash here is a literal dash. Use `--cc`, `--bcc`, `--html` and repeated `--attach` as needed. The original is attached as `forwarded-message.eml` after blind-copy headers are removed. The subject derives from the original and receives `Fwd: ` when needed.

Forward has no `--body` or `--subject` option. Choose either `--draft` or `--review`. Without either, it sends after confirmation.

## Drafts

`mail drafts list` works with either backend. All draft changes and draft submission require direct IMAP. Commands targeting an existing draft require a current ID for a message flagged as a draft in Yahoo Drafts.

### `mail drafts list`

```sh
yhmcli mail drafts list --top 10 --json
yhmcli mail drafts list --subject Review --order oldest --cursor "$cursor" --json
```

Use the shared listing filters and pagination options, except `--folder`. Direct mode selects Yahoo Drafts and filters for the draft flag. Apple Mail selects the locally recognized Drafts folder. Refresh this listing after updating or attaching to a draft because the replacement has a new ID.

### `mail drafts create`

```sh
yhmcli mail drafts create --to reader@example.org --subject Review --body 'Draft text' --attach ./report.pdf --dry-run
```

Save a draft with optional `--to`, `--cc`, `--bcc`, `--subject`, `--body`, `--html` and repeated `--attach`. You can leave out the recipients and subject. If you specify a recipient, supply a valid address. Use `--body -` to read stdin during actual creation. This command has no `--review` flag.

### `mail drafts update ID`

```sh
yhmcli mail drafts update "$draft" --subject 'Revised subject' --body 'Revised text' --dry-run
yhmcli mail drafts update "$draft" --cc '' --bcc '' --dry-run
```

Provide at least one of `--to`, `--cc`, `--bcc`, `--subject`, `--body` or `--attach`. Omitted fields remain unchanged. Pass an empty string as the sole value of a recipient option to clear that field. An empty subject or body clears that field. `--html` sets the type of a supplied replacement body and alone does not count as an update.

Replacing the body retains existing attachments. For complex drafts such as related HTML with inline images, signed messages or encrypted messages, yhmcli refuses to replace the body if it cannot preserve the structure. Edit those drafts in your mail app. `--attach` adds attachments. Attachment removal is unavailable. The command appends a replacement draft, then moves the old version to Trash. These are separate operations and require safe retirement of the old draft through MOVE. Inspect cleanup warnings before repeating an action.

### `mail drafts attach ID FILE`

```sh
yhmcli mail drafts attach "$draft" ./report.pdf --dry-run
```

Add one local file to a draft. This appends a replacement draft and moves the old version to Trash, with the same cleanup considerations as update.

### `mail drafts send ID`

```sh
yhmcli mail drafts send "$draft" --review --no-write
yhmcli mail drafts send "$draft" --dry-run
```

Review or submit a saved draft. The stored sender must match the selected account and the draft must contain no Resent headers. At least one valid recipient is required. The command refreshes Date and supplies a missing Message-ID during composition.

After a successful submission, the old draft moves to Trash. A cleanup warning means the send succeeded but retirement may be incomplete. Do not submit it again. Check a saved draft immediately before sending if another client may have edited it.

### `mail drafts delete ID`

```sh
yhmcli mail drafts delete "$draft" --dry-run
```

Move a saved draft to Trash using MOVE. Permanent deletion is unavailable.

## Output and failures

Exit status is `0` for success, `1` for an operation error and `2` for invalid command syntax. JSON results are usually objects, with lists under `results`. Operation errors use an `error` object when JSON mode is active. Syntax and validation errors also use JSON when JSON output is selected.

Inspect warnings even after a successful exit. Listings can be incomplete during concurrent changes. Draft cleanup can be uncertain after a successful append or send. A partial SMTP rejection can occur after Yahoo accepted other recipients. Review the account before retrying any operation with an uncertain outcome.

The beta provides no calendar, contacts, drive, rules, categories, automatic-reply management, folder deletion or permanent-message deletion commands.
