# claude-code-multi-account

Switches Claude Code accounts that are stored by the
[claude-code-multi-account spec](https://github.com/PeterSR/claude-code-multi-account-spec).
Each account has its own config directory and one or more names. `~/.claude` and `~/.claude.json` can be links to
the active one (the spec's "slot"), so plain `claude`, IDE extensions and the desktop app follow a switch.
The command is `ccma`, for Linux, macOS and Windows. See [Systems](#systems) for what differs, and
[DESIGN.md](DESIGN.md) for how it works.

## Install

    go install github.com/PeterSR/claude-code-multi-account/cmd/ccma@latest

Or build from a clone:

    git clone https://github.com/PeterSR/claude-code-multi-account
    cd claude-code-multi-account && go build -o ccma ./cmd/ccma

## Commands

    ccma create <name>                   make a new account to sign in to
    ccma setup <name> [--yes]            give ~/.claude a name and make it the switchable active account
    ccma status [--json]                 slot, accounts, limits, live sessions, blockers
    ccma use <account> [--stop]            switch the slot
    ccma run [account|@pool] [-- args]   launch claude; without an account, the directory's or the active one
    ccma continue [account] [-- args]    continue this directory's newest session on another account
    ccma resume [account:]<id> [account] resume a session where it is, or on another account
    ccma pickup [account:]<id> [account] start a new conversation that reads where another one stopped
    ccma which                           the account this directory leads to, and why
    ccma claim <account> [DIR]           tie a directory to an account (unclaim releases it)
    ccma exec [-- args]                  what the shim calls: like run, but replaces itself with claude
    ccma alias add|rename|remove         give an account another name, or change or remove one
    ccma move-home <account> [--yes]     move an account to its fixed place, so its names can change
    ccma confirm <account>               accept who is signed in as the one the account is meant for
    ccma shim                            print the shell function and PATH wrapper instructions
    ccma find [account:]<session-id>     locate a session in every account, or in one
    ccma sessions [--cwd DIR]            sessions of a directory in every account
    ccma move [account:]<id> <account>   move a stopped session to another account (asks before another organization)
    ccma limits set|clear <account>      record a limit by hand (--until 5h, 2d or a time), or forget limits
    ccma limits statusline [-- cmd args] status line wrapper that records rate limits
    ccma limits hook                     StopFailure hook that records rate limits
    ccma context                         what the plugin tells Claude about your accounts

Run `ccma shim` after `setup`, so a plain `claude` pins itself to the account that is active when
it starts.

## Names

An account has a fixed directory with a meaningless id, and names that lead to it:

    ccma create work                    a new account
    ccma alias add work caterflow       a second name for it
    ccma alias rename work nemlig       a new name; settings, sessions and login stay where they are

`~/.claude-<name>` is a link to the directory, so scripts and other tools that use that path keep working. A
directory `~/.claude-<name>` that you already have counts as an account as it is, once Claude Code has run on it, but
there the name is the directory. `ccma move-home <name>` moves it to a fixed place once, and leaves a link behind (not on macOS). It needs every Claude
Code session closed, for as long as the move takes: they write to that path at any time. Moving a conversation
(`ccma move`) is something else, and needs only that conversation closed.

Wherever a command takes an `<account>` you can give a name, the id of its directory (`h.7f3a9c2e41b0`), or who is
signed in: `<account id>` or `<account id>.<organization id>`. When several directories are signed in to that
account and one is needed, the command lists them and does nothing. `ccma status` groups the names by who is
signed in; `--json` has the full ids.

The first time `ccma` starts an account it notes who is signed in. If somebody else is signed in later, a directory
tied to the account does not start it, and `ccma run` asks first. `ccma confirm <account>` accepts the change.

## Tell Claude about your accounts

Claude does not know that you have several accounts, so it looks for everything in `~/.claude`. The
plugin in this repository tells it, at the start of every session and subagent, which account it runs
on and which others there are. It also adds a skill for working across accounts, such as finding a
conversation from another one, and records rate limits (see [Limits](#limits)). In a session:

    /plugin install multi-account-for-claude-code --marketplace PeterSR/claude-code-multi-account

Plugins belong to an account, so do this once in each. `ccma` must be on the `PATH`. `ccma context`
shows the text: names and paths, never emails or organizations. With one account there is none.

## Which account runs

A directory can have its own account: `ccma claim personal ~/dev/personal`. Below it, `ccma run` and
(with the shim) plain `claude` use that account, whatever is active. Anywhere else they use the
active one. `ccma which` tells you the answer and the reason. For an order of preference, put a
`.claude-code-multi-account` file with `work, personal` in the directory; such files are ignored
inside git working trees unless `CLAUDE_CODE_MULTI_ACCOUNT_CLI_TRUST_REPO_MARKERS=1`, so a cloned repository cannot pick your
account.

When a directory `~/.claude-<name>` cannot be read, it may be the account for the directory you work in. Unless
something else decides, `exec`, `run` and `which` then stop and say which directory it is, and so does plain
`claude` with the shim. This also happens when it is no account at all but belongs to another tool. You can:

- make that directory readable, or remove it if you do not need it;
- choose an account for good: `ccma claim default ~` uses `default` for everything below your home directory. Give
  another account or directory as you like;
- choose one for this time only: `ccma run default`.

When the home directory itself cannot be listed, `ccma claim` does not work either: make it readable, or use
`ccma run`. A link `~/.claude-<name>` that is left of a deleted account is passed over. One to a drive that is not mounted stops them like a
directory that cannot be read.

`ccma exec` and `ccma run` do not pass on `CLAUDE_SECURESTORAGE_CONFIG_DIR`, also when there is only one account
or `CLAUDE_CONFIG_DIR` is set: with it every account would use the login of one directory. If you keep your
login elsewhere with that variable, start the real `claude` without the shim.

## When an account runs out

`ccma run` waits for `claude` in a terminal. If the account reached its limit during the run, it
offers to continue the same conversation on the next account: the next in the directory's list or
pool, else another logged-in account. Moving to another organization always asks, since its admins
may be able to read the history.

After a plain `claude`, run `ccma continue` in the same directory. A limit never stops you from
starting an account, since extra usage may apply; the tool only prefers another when you gave it a
choice.

## Continue a session by its id

    ccma resume <id>             the same conversation, on the account and in the directory it is in
    ccma resume <id> personal    the same conversation, moved to personal first
    ccma pickup <id>             a new conversation here, which reads the end of the old one and tells you
                                 where it stopped

The id can have its account in front, `work:<id>`. Without it every account is searched, and the newest copy
is used. When an account cannot be read, a newer copy can be there, so `resume`, `move` and `continue` ask first, and
`work:<id>` (for `continue`: `--from work`) says that you mean that one. They stop when the session runs in any
account, and `resume` also when the directory of the session is not there any more. `pickup` leaves the session as it
is, so it also works for one that is still running, and it uses the directory's account unless you name one.

Claude Code records each running `claude` in the `sessions` directory of its account. When records there cannot be
read, for example ones that `sudo claude` left, it cannot be told whether the session runs. `resume`, `move` and
`continue` then name what cannot be read and ask, which `--yes` does not answer, so without a terminal they stop. A
conversation cannot be moved from or to an account whose `sessions` directory cannot be listed.

They ask before another organization gets to see the conversation, also in the account where it is when
somebody has signed in to another organization there since. After a move that you agreed to, `resume` does not ask again
while the same login is there. When it cannot be told who reads it, for example because an API key
replaces a login, the question says why. If `claude` itself refuses a session that another login had,
`ccma resume <id> -- --allow-account-switch` tells it that you mean it.

When the `settings.json` of an account sets `CLAUDE_CONFIG_DIR`, `claude` keeps its sessions in that other directory. `ccma`
does not follow that: `resume` and `move` say where they are and stop. `ccma run <account> -- --resume <id>`, in the
directory of the session, resumes such a one.

A session can also be in a directory without an account name, such as `~/.claude-ClientA` or the one that
`CLAUDE_CONFIG_DIR` leads to. `find` and `sessions` then show the directory. `resume` and `pickup` work, but the
conversation cannot be moved to another account. When such a directory has a newer copy than the account that
`move` or `continue` would take it from, they ask first, and with `--yes` they stop.

## Safety model

- A process started through the slot follows a switch mid-conversation, so `use` refuses while any
  Claude Code process follows the slot (`CLAUDE_CONFIG_DIR` unset, empty or `~/.claude`, or an
  unreadable environment). `--stop` sends SIGTERM, waits up to 30 s and never sends SIGKILL.
- Entries that [claude-code-socket-transport](https://github.com/PeterSR/claude-code-socket-transport)
  writes for agents that are not Claude Code sessions do not block `use`, once it is verified that the
  process that wrote one is still running and is not Claude Code. `status` lists them as socket shims.
  `setup` and `move-home` still refuse while one runs.
- `move-home`, `alias rename` and `alias remove` refuse while a Claude Code process could write to the path that
  changes.
- Processes started by `ccma exec` or `ccma run` are pinned to an account directory and are not
  affected by a switch.
- `use` and `setup` refuse when an ancestor of the command is such a process, and never
  signal an ancestor.
- `setup` refuses while any Claude Code process of the user runs, backs up the files it rewrites,
  and never reads or copies credentials.
- The shim wrapper must live in its own directory. Never overwrite the real `claude` binary.

## Limits

`ccma run` checks the account's usage when a session ends, so it needs no setup to notice a limit.
The numbers come from what Claude Code caches, or from any tool that publishes usage as the spec
describes. `ccma limits set` records one by hand.

A limit belongs to the login, so a second directory with the same login is limited too. Some plans also
limit one model by itself. `ccma status` shows such a limit by Claude Code's short name for it, for example
`fable 40%`, and it counts only when `claude` runs that model: the one the session last used, else
`--model`, `ANTHROPIC_MODEL` or the account's settings. A limit is not recorded when a variable or setting,
such as an API key, replaces the login, or when that cannot be told: with `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB`
Claude Code hides its keys from hooks and the status line.

To also record limits during a session, or in sessions `ccma run` did not start, add either or both of
these to settings.json. They are independent of each other, and the plugin already has the second:

    "statusLine": {"type": "command", "command": "ccma limits statusline -- my-statusline"},
    "hooks": {"StopFailure": [{"hooks": [{"type": "command", "command": "ccma limits hook"}]}]}

## Systems

| | Linux | macOS | Windows |
|---|---|---|---|
| Accounts side by side, claims, names, moving conversations | Yes | Yes | Yes |
| `setup` and `use`, the switchable `~/.claude` | Yes | No: the login of `~/.claude` is not a file | Yes, if you can make file links (developer mode) |
| `use --stop` | Yes | - | No: close the sessions yourself |
| `~/.claude-<name>` for a new account | A link | Only if you ask, see below | A link |

On macOS the login is stored under the path that `claude` was started with. So `ccma` starts an account by its fixed path
and keeps its names in small files, and a rename never signs you out. If another tool needs the path
`~/.claude-work`, `ccma alias add work work --link` makes the link. Started through it you sign in once more, with the
same account. `move-home` also costs one new sign-in there.

The tests run on all three. They cannot sign in to Claude, so logins on macOS and Windows have not been tried.
If you use one of them, please try this with a new account directory and open an issue with the result, also when it works:
create an account and sign in, rename it with `ccma alias rename`, restart the computer, and check that `ccma run` with the
new name is still signed in.

## Development

    go vet ./... && gofmt -l . && go test ./...
    scripts/check-platforms.sh      # compiles for Linux, macOS and Windows, amd64 and arm64

Tests use a temporary home, a fake process table, a fake signaller and a fake exec. Only the test of the real
process table starts a process, its own. Nothing real is touched.

MIT licensed.
