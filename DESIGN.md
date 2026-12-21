# claude-code-multi-account: design

This is a switcher for Claude Code accounts stored by the claude-code-multi-account spec
(github.com/PeterSR/claude-code-multi-account-spec). Real accounts live in `~/.claude-<name>`, and
`~/.claude` plus `~/.claude.json` are links to the active one (spec B7, the slot), so plain
`claude`, IDE extensions, the desktop app and anything else that assumes `~/.claude` follow a
switch. A launcher sits beside it for running another account side by side. Linux only for now
(on macOS the login is a keychain item that does not follow the link; Windows B7 has not been run).

Only the binary is called `ccma`. Everything else (repository, Go module, files, directories,
environment variables, the name written into state files) uses the full name.

## Safety model

Claude Code takes `~/.claude` as a plain path and never resolves the link. A session started
through the slot therefore follows a switch mid-conversation: its transcript continues in the other
account, and a token refresh would write one login into the other account's `.credentials.json`.

- **Pinned launches.** `ccma exec` (used by the shim) resolves the slot once and execs the real
  `claude` with `CLAUDE_CONFIG_DIR=~/.claude-<active>`. Such a process is pinned: a later switch
  does not affect it. With the shim installed, only launches that bypass it (IDE, desktop app,
  tools that start `claude` by absolute path) follow the slot.
- **Finding blockers.** A process is a Claude Code process when its `argv[0]` base name is
  `claude`, or its `/proc/<pid>/exe` lies under a `claude/versions/` directory, or it is a `node`
  (or `node<digits>`) process with an argument that ends in `cli.js` or `cli.mjs` and contains
  `@anthropic-ai/claude-code`. Any other mention of that string (an editor, grep, a shell) does not
  count. Only the user's own processes are considered. It
  follows the slot (a blocker) when `/proc/<pid>/environ` has `CLAUDE_CONFIG_DIR` unset, empty, or
  lexically equal to `~/.claude`, or has `CLAUDE_SECURESTORAGE_CONFIG_DIR` defined as empty or
  `~/.claude`. Every other Claude Code process is pinned; their pids are passed to the library's
  `Activate`/`Adopt` as `exemptPids`, so the library's own session check (B3) only stops on
  sessions that really follow the slot. A process whose environ cannot be read is a blocker.
- **Never kill yourself.** `use` and `setup` walk their own parent chain. If an ancestor is a
  blocker they refuse (switching would pull the rug from under the session running the command), and
  they never signal an ancestor. The chain is walked through unfiltered `/proc/<pid>/stat` reads, not
  the user-filtered process table; if it cannot be followed to pid 1 (a read error), `use` and
  `setup` refuse.
- **Stopping.** Blockers are stopped only with `--stop` (or after a yes at a prompt): SIGTERM, wait
  up to 30 s, rescan. Never SIGKILL. A respawned blocker makes `use` refuse. The rescan after the stop happens outside the library's
  lock; the library's own live-session check under the lock (B3, inside `Activate`) is the final
  guard against a session that starts in between.
- **Migration is a user step.** `setup` refuses while any Claude Code process of the user runs,
  pinned or not, because every process writes the hard-coded `~/.claude` paths (spec A1) and a
  write in the moment between moving `~/.claude` and creating the link would recreate a real
  directory.
- **Tests never touch the real home.** Every command reads `HOME`; tests use a temporary home and a
  fake process table.

## Commands

| Command | What it does |
|---|---|
| `ccma setup <name>` | Once: adopt the current `~/.claude` as `~/.claude-<name>` and create the slot. See below. |
| `ccma status` | Slot state and active account; per account: identity (email, organization), limits (available, until), live sessions; each login (Claude Code's account and organization ids) with the names signed in to it; blockers. |
| `ccma use <account> [--stop]` | Switch the slot. Refuses while blockers run unless `--stop`. Prints the sessions it stopped with their resume commands and offers `ccma move` for each. |
| `ccma run [account|@pool] [-- args]` | Launch `claude` with the spec's launch env (B1) under the named account, the first available of a pool (B6), or the directory's choice (below). In a terminal, and without `-p`, it stays as the parent and offers the next account when this one runs out. Otherwise it execs. |
| `ccma continue [account] [--from A] [--yes] [--allow-org-change] [-- args]` | Move the newest session of this directory to the named or next account (as `move`), then run it there as `run` does. |
| `ccma resume [account:]<id> [account] [--yes] [--allow-org-change] [-- args]` | Resume the newest copy of a session in its own directory, after a `move` when another account is named. Refuses a session that is or may be running. |
| `ccma pickup [account:]<id> [account] [--allow-org-change] [-- args]` | Start a new conversation in the current directory, on the named account or the directory's, with a prompt to read the end of the session's transcript, say where it stopped and wait. Copies nothing. `PlanMove` says whether it crosses organizations, which needs the same consent as a move. |
| `ccma which` | The directory's choice, its reason, and the availability of each option. |
| `ccma claim <account> [DIR]`, `ccma unclaim` | Spec A3 `Claim` and `Unclaim`. |
| `ccma exec [-- args]` | What the shim calls: exec `claude` under the directory's choice. Leaves an explicit `CLAUDE_CONFIG_DIR` alone. |
| `ccma shim` | Print the shell function (`claude() { command ccma exec -- "$@"; }`) for bash, zsh and fish, and how to install a `claude` wrapper earlier in `PATH` for tools that do not read shell functions. The wrapper must not replace the real binary. |
| `ccma find [account:]<id>` | Spec B4 `LocateSession` across all accounts, or only the named one. |
| `ccma sessions [--cwd DIR]` | Spec B4 `SessionsForAll` for a directory (default: the current one). |
| `ccma move [account:]<id> <account> [--yes] [--allow-org-change]` | A bare id means the one other account that holds the session; with several it refuses. Spec B8 `PlanMove` then `MoveSession`. Refuses a live or possibly live session and a target holding a diverged copy. A hop whose `crossesOrg` is not `false` (another organization's admins may read the history) needs an interactive yes or `--allow-org-change`; `--yes` alone is not enough. Prints how to continue: `cd <cwd> && ccma run <account> -- --resume <id>` (the `cd` when the cwd is known) and the plain `claude` form once the account is active. |
| `ccma limits statusline [-- cmd args]` | Optional status line wrapper: runs the user's own status line command with the same stdin, prints its output, then records limits for the session's account. |
| `ccma limits set <account> --until WHEN`, `ccma limits clear <account>` | Record or forget limits by hand (B5). |
| `ccma limits hook` | Optional `StopFailure` hook: on a `rate_limit` error, records what the account's usage says (spec B2). |
| `ccma context [hook]` | What Claude should know about the accounts. `hook` is the `SessionStart` and `SubagentStart` hook of the plugin. See below. |

### The directory's choice

Spec A4 `Resolve` with `ignoreHookEnv`: environment, claims and markers, then the active account by
its real name so the launch is pinned. From a list or pool the first available account is taken; if
all are limited, the first runs with a warning, because a limit is advice (extra usage may apply). A
binding that cannot be resolved is an error and nothing starts.

### Continuing at a limit

- The offer comes only when the account was available before the run and is limited after it. Limits
  come from the login's limits file, whoever wrote it, and the account's usage from any provider (spec B2, not when
  stale), which `run` reads itself. The status line wrapper and the hook are not needed for this.
- The session is the one Claude Code last recorded for the child's pid, else the newest session of
  the directory written during the run.
- Limits of one model count only for that model: the last one that answered in the session (`/model` changes
  it), else the one it was started with. Claude Code names such a limit by a short key and does not say which
  model ids it covers. This tool takes a key that is a word of the model's name: `fable` covers `claude-fable-5-2`
  and `fable[1m]`. When the model is not known, only limits of all models count.
- Never when something else than the account's login was billed (`overriddenBy`).
- Never after a signal ended the run, and at most 10 times per `ccma run`.
- Next account: the directory's list or pool when the current account is part of it, else every
  other logged-in account in name order.
- Shim launches are a plain exec with no parent left to make an offer; `ccma continue` covers them.

### The session's account and the plugin

- Which account a running session uses is not the directory's choice: `claude` obeys only
  `CLAUDE_CONFIG_DIR`. `context`, `limits hook` and `limits statusline` therefore ignore claims, markers
  and `CLAUDE_CODE_MULTI_ACCOUNT`.
- Claude Code can remove `CLAUDE_CONFIG_DIR` from the environment of its children
  (`CLAUDE_CODE_SUBPROCESS_ENV_SCRUB`). The `transcript_path` it gives to hooks lies in the config directory
  and is used then. When the two disagree nothing is said or recorded.
- The text holds names and paths. No emails or organizations, which Claude does not need, and no limits,
  which would soon be old. With one account there is no text.
- It names the skill only when it is installed: in the plugin that runs the hook, else in `skills/` of the
  session's config directory.
- The plugin (`plugin/`) is called `multi-account-for-claude-code`, since Claude Code reserves plugin names that
  start with `claude-`. Its hooks stay silent when `ccma` is missing or too old.

### setup

1. Refuse unless Linux, the slot is `unmanaged`, `~/.claude-<name>` does not exist, and no Claude
   Code process of the user runs.
2. Report pre-0.3 spec names found (`~/.claude-account`, `.multi-account.json` in accounts,
   `CLAUDE_MULTI_ACCOUNT` in the environment), since the libraries ignore them now.
3. Back up `~/.claude/plugins/*.json`, `~/.claude/settings.json` and `~/.claude.json` into
   `~/.claude/.claude-code-multi-account-backup-<timestamp>/`. A backup folder left by an earlier attempt that stopped
   before Adopt is reused.
4. Spec B7 `Adopt(name)`. A refusal here leaves nothing changed but the backup.
5. In the adopted account's copies of those files, rewrite every occurrence of `<home>/.claude/` (with the slash, so `<home>/.claude-other/` is left
   alone) anywhere inside every JSON string value (never a key) to `<home>/.claude-<name>/`. That
   covers hook and `statusLine` commands in settings.json too. Values containing `~/.claude/`,
   `$HOME/.claude/` or `${HOME}/.claude/` are not rewritten and are listed as needing a manual
   edit. The rewrite is lexical, so formatting, key order and numbers stay byte for byte, and a
   file without a match is not written. A file that is itself a symbolic link is never written
   through; it is reported. Plugin caches and marketplaces hold absolute paths that would otherwise read
   through the link into another account.
6. Find symbolic links in every account, the adopted one included (top level, `skills/`,
   `agents/`, `commands/`), whose target starts with `<home>/.claude/`, and repoint them to
   `<home>/.claude-<name>/` after a yes (`--yes` or an interactive answer); without one they are
   only listed.
7. Print how to install the shim and how to undo (the steps are printed; there is no `unsetup`).

Other behaviour fixed during implementation:

- `exec` and `run` apply the spec library's whole launch env delta (B1), which also unsets
  `CLAUDE_SECURESTORAGE_CONFIG_DIR`; that variable alone would make a process follow the slot's
  login.
- `use` has no `--yes`: stopping processes needs `--stop` or an interactive yes, and there is no other question.
- Shim loops: `exec` sets `CLAUDE_CODE_MULTI_ACCOUNT_CLI_EXEC=1` in the child's environment. A wrapper is recognised by
  `ccma exec` text or the absolute path of this executable in its first 64 KiB. When `exec` itself
  starts with `CLAUDE_CODE_MULTI_ACCOUNT_CLI_EXEC=1`, it is strict: only a binary (or a node script) that does not mention
  `ccma` and `exec` is accepted, otherwise it exits 127 with a message instead of looping.
- `limits statusline` runs the user's command first and prints its output, then records limits with a
  200 ms lock wait, skipping an entry that is already there (same window, model, until). Nothing is
  stored. Everything is under a recover and the exit code is always 0; if the environment cannot be
  set up, the command still runs unwrapped.
- `limits statusline` and `limits hook` record for the login of the session they run in (the resolution, spec B5), and
  record nothing when the resolution has `overriddenBy`.

## Code layout

- Go module `github.com/PeterSR/claude-code-multi-account`, `cmd/ccma`, packages `internal/proc`
  (process table: interface plus `/proc` implementation), `internal/cli` (commands, taking an
  environment struct with home, env, stdin/stdout, process table and clock so tests can fake all of
  it).
- `plugin/` is the Claude Code plugin (hooks and skill), `.claude-plugin/marketplace.json` lists it.
- Depends on the spec's Go library, `github.com/PeterSR/claude-code-multi-account-spec/go`.
- Standard library only besides the spec library.
