# Choose how to read Yahoo Mail

[Home](../README.md) · [Privacy](security.md) · [Troubleshooting](troubleshooting.md)

Use one connection per request. Open a fresh terminal for each walkthrough so that settings from one example don't affect another.

## Apple Mail

Choose this route if you already see Yahoo mail in the Mac Mail app, or Yahoo doesn't offer an app password. There is no separate yhmcli login for this connection.

1. In Mail, check that your Yahoo account is enabled. If you need to add it, use Mail → Add Account and follow Yahoo's sign-in prompts. You decide which services to sync.
2. Open the Yahoo inbox in Mail and allow synchronization to finish. Find the exact email address under Mail → Settings → Accounts.
3. Replace the sample address and run

```sh
export YHMCLI_BACKEND=apple-mail
export YHMCLI_ACCOUNT=you@yahoo.com
export YHMCLI_NO_WRITE=1
export YHMCLI_NO_SEND=1
yhmcli auth status --check
yhmcli mail folders list
yhmcli mail list --unread --top 5
```

Mail needs to be open. Your terminal may request [Automation permission](https://support.apple.com/guide/mac-help/mchl07817563/mac). Only approve a host you trust. Full Disk Access is unnecessary for this mode.

Status verifies exactly one matching, enabled Yahoo account with SSL on `imap.mail.yahoo.com` port 993. It doesn't check Yahoo's network session or whether Mail has synced every folder. The bridge asks Mail for data using a fixed JavaScript for Automation script embedded in the Go executable.

You can list folders, drafts and messages, search a folder, read messages, batch reads, inspect attachments and explicitly save files. The example's `--no-write` setting blocks downloads. Mailbox changes and sending are unavailable, even with `--force`. No direct credentials are saved or used. Close the window to leave this configuration.

## Direct Yahoo

Use this route for direct IMAP reads and SMTP submission. It requires a Yahoo-issued app password. Eligibility varies. If Yahoo doesn't offer one, use Apple Mail for reading.

### Guided Mac setup

In a build that includes `auth setup`, run the following from an interactive terminal. The beta.3 release still uses the [Terminal steps](#terminal-setup) below.

```sh
yhmcli auth setup
```

1. Choose **Open Yahoo Security**. Sign in to Yahoo in your usual browser. In **External connections**, expand **App passwords** and choose **Create app password**. [Yahoo explains eligibility and revocation](https://help.yahoo.com/kb/account/sln15241.html).
2. Name the app **yhmcli**, choose **Generate password**, then **Copy**. You can also type the generated code to avoid leaving it on the clipboard.
3. Return to the setup window. Choose **I have my app password**. Enter your full Yahoo address and the generated code. Choose **Connect Yahoo**. Keep your regular password on Yahoo’s site.
4. When sign-in succeeds, close the setup window. Choose **Done** on Yahoo’s page. If you copied the password, replace it on the clipboard and check any clipboard manager you use.

The local window uses a temporary WebKit session. It does not run a web server, read browser tabs or collect cookies. It verifies IMAP and saves the credential without opening any message. A successful login does not test search, changes or delivery. To check access, run

```sh
yhmcli auth status --check --no-write --no-send
yhmcli mail list --top 1 --no-write --no-send --select id
```

An app password may also permit changes and sending. These flags limit this invocation only. To select one address in advance, use `--account you@yahoo.com`. An existing registration stays in place. Use `auth status --check` for that account.

### Terminal setup

1. In a fresh terminal, run `yhmcli doctor --json`. This verifies encrypted connections to Yahoo without sending credentials. Seeing `"authenticated":false` is expected.
2. Check [Yahoo's app password instructions](https://help.yahoo.com/kb/account/sln15241.html). Generate a separate password named for yhmcli if the option is available.
3. Replace the sample address and run the next commands in an interactive terminal. Enter the **app password** at the hidden prompt. Your normal Yahoo password should stay out of yhmcli. Never pass either password as an argument, an environment variable or a message to an assistant.

```sh
yhmcli auth login --account you@yahoo.com
yhmcli auth status --account you@yahoo.com --check
yhmcli mail list --account you@yahoo.com --top 5 --no-write
```

Login verifies IMAP first and then stores the app password in macOS Keychain. It doesn't send mail or verify SMTP login. Use `auth status` without `--check` to inspect local registration. For this beta, start with a dedicated test account and use your usual mail client to check the results.

## More than one account

Direct mode lists saved account addresses with `yhmcli auth list`. If exactly one is registered, it can be selected automatically. Otherwise use `--account` or `YHMCLI_ACCOUNT`. Use `yhmcli whoami` before a change. Apple Mail mode always requires an explicit account and only reports that account. A flag takes precedence over an environment default.

Keep the same account and connection when reusing IDs. Refresh your listing after moving mail, changing folders or rebuilding an index. Neither mode searches every account at once.

## Disconnect

**Direct Yahoo.** To remove one local credential, use a fresh terminal and specify the exact account.

```sh
yhmcli auth logout --account you@yahoo.com --dry-run
```

After checking the address, repeat without `--dry-run` and confirm. This removes the local Keychain item and registration. Separately remove the matching app password in Yahoo Account Security to invalidate it at Yahoo. Any other client sharing that password will also lose access.

**Apple Mail.** To stop a terminal from controlling Mail, turn off its Mail permission under System Settings → Privacy & Security → Automation. This affects other scripts from that terminal too. Mail continues to manage its own account and sync. No account removal is necessary to stop using yhmcli.
