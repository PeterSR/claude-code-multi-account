# claude-code-multi-account

Switches Claude Code accounts that are stored by the
[claude-code-multi-account spec](https://github.com/PeterSR/claude-code-multi-account-spec).
Real accounts live in `~/.claude-<name>`. `~/.claude` and `~/.claude.json` are links to the active
one (the spec's "slot"), so plain `claude`, IDE extensions and the desktop app follow a switch.
The command is `ccma`. It builds for Linux, macOS and Windows, but
has only been run on Linux; `setup` and `use` need Linux. See [DESIGN.md](DESIGN.md).

## Install

    go install github.com/PeterSR/claude-code-multi-account/cmd/ccma@latest

Or build from a clone:

    git clone https://github.com/PeterSR/claude-code-multi-account
    cd claude-code-multi-account && go build -o ccma ./cmd/ccma

## Commands

    ccma setup <name> [--yes]            adopt ~/.claude as ~/.claude-<name> and create the slot
    ccma status [--json]                 slot, accounts, limits, live sessions, blockers
    ccma use <account> [--stop]            switch the slot
    ccma run [account|@pool] [-- args]   launch claude; without an account, the directory's or the active one
    ccma continue [account] [-- args]    continue this directory's newest session on another account
    ccma resume [account:]<id> [account] resume a session where it is, or on another account
    ccma pickup [account:]<id> [account] start a new conversation that reads where another one stopped
    ccma which                           the account this directory leads to, and why
    ccma claim <account> [DIR]           tie a directory to an account (unclaim releases it)
    ccma exec [-- args]                  what the shim calls: like run, but replaces itself with claude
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

The id can have its account in front, `work:<id>`. Without it every account is searched, and the newest
copy is used. `pickup` leaves the session as it is, so it also works for one that is still running, and it
uses the directory's account unless you name one. Both ask before another organization gets to see the
conversation.

## Safety model

- A process started through the slot follows a switch mid-conversation, so `use` refuses while any
  Claude Code process follows the slot (`CLAUDE_CONFIG_DIR` unset, empty or `~/.claude`, or an
  unreadable environment). `--stop` sends SIGTERM, waits up to 30 s and never sends SIGKILL.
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

A limit belongs to the login, so a second directory with the same login is limited too. `ccma status` lists
each login with the names it has here. Some plans also
limit one model by itself. `ccma status` shows such a limit by Claude Code's short name for it, for example
`fable 40%`, and it counts only when `claude` runs that model: the one the session last used, else
`--model`, `ANTHROPIC_MODEL` or the account's settings. A limit is not recorded when a variable or setting,
such as an API key, replaces the login.

To also record limits during a session, or in sessions `ccma run` did not start, add either or both of
these to settings.json. They are independent of each other, and the plugin already has the second:

    "statusLine": {"type": "command", "command": "ccma limits statusline -- my-statusline"},
    "hooks": {"StopFailure": [{"hooks": [{"type": "command", "command": "ccma limits hook"}]}]}

## Development

    go vet ./... && gofmt -l . && go test ./...
    scripts/check-platforms.sh      # compiles for Linux, macOS and Windows, amd64 and arm64

Tests use a temporary home, a fake process table, a fake signaller and a fake exec. Nothing real
is touched.

MIT licensed.
