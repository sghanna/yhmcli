# Small things to try

[Home](../README.md) · [Command reference](commands.md)

Start with your [selected account](authentication.md). The read examples work with either connection. Replace the sample values with IDs or folder names from your own listing.

## Find a receipt

Start with the sender or subject. If you know the store but forget the month, a subject search can be faster than checking message bodies in Apple Mail.

```sh
yhmcli mail list --subject receipt --top 10
yhmcli mail search invoice --from store@example.org --after 2026-01-01
yhmcli mail folders list
yhmcli mail search invoice --folder Archive --top 5
```

Check the folder name in your own account. A search covers one folder by default. Repeat `--folder` to search more than one. Use `--before` for an exclusive ending date. To include all of January, choose February 1 as the end.

## Open a message and inspect its files

```sh
id='PASTE_THE_FULL_ID'
yhmcli mail get "$id" --format text
yhmcli mail attachments "$id"
```

To preview a save, copy an attachment ID into the next example.

```sh
yhmcli mail attachments "$id" --attachment-id 1 --out ./receipt-files --dry-run
```

A real save needs local write permission. Use a new private directory and check the sender before opening a file. An existing file blocks a save. If a multi-file download stops halfway through, check which files already exist.

## Review a reply

Direct Yahoo only. This reads the original so you can check the recipient, quoted text and attachments. It leaves your mailbox unchanged.

```sh
yhmcli mail reply "$id" --body 'Thanks, I received it.' --review --no-write
```

For a reply to everyone, add `--reply-all` to the review and check the list again. To prepare a draft instead, use this offline preview.

```sh
yhmcli mail reply "$id" --body 'Thanks, I received it.' --draft --dry-run
```

The draft command saves to Yahoo only after you remove `--dry-run`, allow writes and confirm. Keep `--draft` in place. Without it, a confirmed reply goes to the recipients.

## File a message

Direct Yahoo only. Check your identity and destination before considering a move.

```sh
yhmcli whoami
yhmcli mail folders list --well-known archive
yhmcli mail move "$id" Archive --dry-run
```

A move changes the message ID. Use the new ID or list the destination again. If the outcome is uncertain, check both folders before repeating an action.
