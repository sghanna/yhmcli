# Scripting and synchronization

[Home](../README.md) · [All flags](commands.md) · [Agent guide](agents.md)

## Choose the smallest output you need

```sh
yhmcli mail list --unread --top 10 --json --select id,subject,isRead
yhmcli mail list --plain --select receivedDateTime,from,subject
yhmcli mail list --json --results-only --select id
```

`--json` returns an object. Lists use a `results` array with optional metadata such as `warning` and `nextCursor`. `--select` filters individual rows while preserving the envelope. `--results-only` drops the envelope and paging metadata. Check stderr for warnings, including on single objects when `--select` omits the warning. With `--wrap-untrusted`, warnings on stderr carry the same escaped tags as warnings in JSON. Keep the envelope for synchronization. If you need the actual saved file path, omit `--wrap-untrusted`, which adds tags around that field. `--plain` emits tab-separated rows without a header. Explicitly choose fields for stable column order.

For nonempty results, a `--select` field missing from every row produces a warning on stderr. The command keeps its success status. Dry runs skip this check.

Check the exit code before reading output. Success is 0, operation or policy failure is 1 and invalid syntax is 2. In JSON mode errors normally appear in an `error` field. A failure can still follow a successful change, particularly when the last response is lost. Never automatically retry delivery.

## Continue a listing

This example uses the optional `jq` command. Run it in a private terminal with a selected account. The second request keeps the original folder, sort order, account and filters.

```sh
if page=$(yhmcli mail list --folder INBOX --top 10 --unread --json --no-write); then
  printf '%s\n' "$page" | jq '{warning, subjects: [.results[].subject]}'
  cursor=$(printf '%s\n' "$page" | jq -r '.nextCursor // empty')
  if [ -n "$cursor" ]; then
    yhmcli mail list --folder INBOX --top 10 --unread --cursor "$cursor" --json --no-write
  fi
fi
```

A full page can be followed by an empty one. Incoming mail and moves can change what's available. Restart a stale listing. Apple Mail uses received dates and local calendar days. Direct Yahoo uses folder UID order and IMAP calendar dates. Direct searches can return a warning when older mail may be hidden.

## Track changes in a direct Yahoo folder

```sh
yhmcli mail delta --folder INBOX --top 100 --json --no-write
```

The first page reports messages the client hasn't seen. Further requests compare message IDs, read status and stars. A removed row means the ID left the folder. It doesn't distinguish a move from a deletion.

1. Apply the returned `results` once and keep `deltaToken` with that folder and account. Treat it as private, unencrypted mailbox metadata.
2. Supply that token to the next request. Prefer `--token -` to read from standard input. Keep fetching until `deltaComplete` is true.
3. Save the final token for the next check. If the folder identity changes, start a fresh comparison. A later pass can pick up concurrent changes.

If `token` holds the previous token, the next call is

```sh
printf '%s' "$token" | yhmcli mail delta --folder INBOX --token - --top 100 --json --no-write
```

This requires UIDONLY and supports up to 250,000 message IDs and a 2 MiB token. An ordinary search response can reach the 1 MiB line limit sooner. It compares separate searches and doesn't download bodies. A token isn't a backup. Keep it out of build logs, shared shells and bug reports.

## Limit a script

```sh
YHMCLI_ENABLE_COMMANDS_EXACT=mail.list,mail.get,mail.search \
YHMCLI_NO_WRITE=1 YHMCLI_NO_SEND=1 YHMCLI_NO_INPUT=1 \
yhmcli mail list --json --concise --wrap-untrusted
```

Command-line and environment restrictions both apply. See [command policies](commands.md#environment-defaults). Local checks can't restrict a second program running with your credentials.
