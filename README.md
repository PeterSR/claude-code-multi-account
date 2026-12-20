# ccma

`ccma` switches Claude Code accounts that are stored by the
[claude-code-multi-account spec](https://github.com/PeterSR/claude-code-multi-account-spec).
Real accounts live in `~/.claude-<name>`. `~/.claude` and `~/.claude.json` are links to the active
one (the spec's "slot"), so plain `claude`, IDE extensions and the desktop app follow a switch.
Linux only for now. The working name `ccma` is provisional. See [DESIGN.md](DESIGN.md).

## Install

    go install github.com/PeterSR/claude-code-multi-account/cmd/ccma@latest

Until the spec library is tagged the module uses a local `replace` directive, so build from a
checkout that sits beside the spec repository:

    git clone https://github.com/PeterSR/claude-code-multi-account-spec
    git clone https://github.com/PeterSR/claude-code-multi-account
    cd claude-code-multi-account && go build -o ccma ./cmd/ccma

## Commands

    ccma setup <name> [--yes]            adopt ~/.claude as ~/.claude-<name> and create the slot
    ccma status [--json]                 slot, accounts, limits, live sessions, blockers
    ccma use <account> [--stop] [--yes]  switch the slot
    ccma run <account|@pool> [-- args]   launch claude under an account (pool: first available)
    ccma exec [-- args]                  pin to the active account and exec claude (the shim calls this)
    ccma shim                            print the shell function and PATH wrapper instructions
    ccma find <session-id>               locate a session in every account
    ccma sessions [--cwd DIR]            sessions of a directory in every account
    ccma move <account:id> <account>     move a stopped session to another account (asks before another organization)
    ccma limits statusline [-- cmd args] status line wrapper that records rate limits
    ccma limits hook                     StopFailure hook that records rate limits

Run `ccma shim` after `setup`, so a plain `claude` pins itself to the account that is active when
it starts.

## Safety model

- A process started through the slot follows a switch mid-conversation, so `use` refuses while any
  Claude Code process follows the slot (`CLAUDE_CONFIG_DIR` unset, empty or `~/.claude`, or an
  unreadable environment). `--stop` sends SIGTERM, waits up to 30 s and never sends SIGKILL.
- Processes started by `ccma exec` or `ccma run` are pinned to an account directory and are not
  affected by a switch.
- `use` and `setup` refuse when an ancestor of the `ccma` process is such a process, and never
  signal an ancestor.
- `setup` refuses while any Claude Code process of the user runs, backs up the files it rewrites,
  and never reads or copies credentials.
- The shim wrapper must live in its own directory. Never overwrite the real `claude` binary.

## Status line and hook

Wrap your own status line command so rate limits are recorded for the account the session runs
under (settings.json):

    "statusLine": {"type": "command", "command": "ccma limits statusline -- my-statusline"},
    "hooks": {"StopFailure": [{"hooks": [{"type": "command", "command": "ccma limits hook"}]}]}

## Development

    go vet ./... && gofmt -l . && go test ./...

Tests use a temporary home, a fake process table, a fake signaller and a fake exec. Nothing real
is touched.

MIT licensed.
