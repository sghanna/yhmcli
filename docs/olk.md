# Coming from OLK

[Home](../README.md) · [OLK project](https://github.com/rlrghb/olkcli) · [Command reference](commands.md)

If you already use OLK, much of the command line should feel familiar. Both projects use Go. Here's where to start with an already selected account.

| In OLK | In yhmcli |
| --- | --- |
| `olk whoami` | `yhmcli whoami` |
| `olk mail list --unread --top 5` | `yhmcli mail list --unread --top 5` |
| `olk mail list --json --select id,subject` | `yhmcli mail list --json --select id,subject` |
| `olk mail get "$id" --format text` | `yhmcli mail get "$id" --format text` |
| `olk mail search 'from:store@example.org subject:receipt'` | `yhmcli mail search --from store@example.org --subject receipt` |
| `olk mail folders list` | `yhmcli mail folders list` |
| `olk mail drafts list` | `yhmcli mail drafts list` |

Keep each provider's message IDs separate. Use Yahoo folder names from `mail folders list`. JSON field names overlap, but filters, ordering, IDs, continuation tokens and errors depend on the provider. Check the [scripting guide](scripting.md) before reusing a workflow.

The biggest difference is login. Yahoo offers an app password to eligible accounts. On a Mac you can also read a Yahoo account already connected to Apple Mail. Microsoft sign-in, shared mailbox permissions and Graph-specific options don't apply here.

The familiar safety flags include `--dry-run`, `--no-write`, `--no-send`, `--no-input`, `--wrap-untrusted` and command allowlists. Use the `YHMCLI_` environment prefix. Confirmation with `--force` must be explicit. For tools beyond Yahoo mail, including Outlook calendars and OneDrive, use OLK directly.
