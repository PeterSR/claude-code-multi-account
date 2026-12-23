# claude-code-multi-account: design

This is a switcher for Claude Code accounts stored by the claude-code-multi-account spec
(github.com/PeterSR/claude-code-multi-account-spec). An account is a managed home with any number of names,
or a plain directory `~/.claude-<name>` (spec A2). `~/.claude` plus `~/.claude.json` are links to the active one
(spec B7, the slot), so plain `claude`, IDE extensions, the desktop app and anything else that assumes `~/.claude`
follow a switch. A launcher sits beside it for running another account side by side. On macOS there is no slot, because
the login is a keychain item that does not follow the link.

Only the binary is called `ccma`. Everything else (repository, Go module, files, directories,
environment variables, the name written into state files) uses the full name.

## Safety model

Claude Code takes `~/.claude` as a plain path and never resolves the link. A session started
through the slot therefore follows a switch mid-conversation: its transcript continues in the other
account, and a token refresh would write one login into the other account's `.credentials.json`.

- **Pinned launches.** `ccma exec` (used by the shim) resolves the slot once and execs the real
  `claude` with `CLAUDE_CONFIG_DIR` set to the account's own directory. Such a process is pinned: a later switch
  does not affect it. With the shim installed, only launches that bypass it (IDE, desktop app,
  tools that start `claude` by absolute path) follow the slot.
- **Finding blockers.** A process is a Claude Code process when its `argv[0]` base name is
  `claude`, or its `/proc/<pid>/exe` lies under a `claude/versions/` directory, or it is a `node`
  (or `node<digits>`) process with an argument that ends in `cli.js` or `cli.mjs` and contains
  `@anthropic-ai/claude-code` or `@anthropic-ai/claude-agent-sdk` (also run by `nodejs` or `bun`). Any other mention of that string (an editor, grep, a shell) does not
  count. Only the user's own processes are considered. It
  follows the slot (a blocker) when `/proc/<pid>/environ` has `CLAUDE_CONFIG_DIR` unset, empty, or
  lexically equal to `~/.claude`, or has `CLAUDE_SECURESTORAGE_CONFIG_DIR` defined as empty or
  `~/.claude`. Every other Claude Code process is pinned; their pids are passed to the library's
  `Activate` as `exemptPids`, so the library's own session check (B3) only stops on
  sessions that really follow the slot. A process whose environ cannot be read is a blocker.
- **Other systems.** macOS gives processes, arguments and environments through sysctl. It leaves out the environment of a
  protected process without saying so, so an empty one counts as unreadable. Windows has a process snapshot, and arguments and
  environments are read from the memory of each process. The desktop app is also called `claude.exe` there, and is told apart by
  the `app.asar` of an Electron app. The parent chain ends where a parent is gone, since Windows does not adopt orphans.
  Stopping processes is not supported on Windows, which has no SIGTERM.
- **Socket shims.** Package `shim` of claude-code-socket-transport (nothing to do with `ccma shim`) puts
  agents that are not Claude Code sessions in the session registry, marked `"ccsockShim": true`. They read
  nothing from `~/.claude` but their own entry, so `use` passes their pids in `exemptPids` too. The marker
  alone is never enough: the entry has to be live (B3), its `procStart` has to equal that of the process,
  and that process has to be listed with arguments and a program that are not Claude Code's. Anything else
  is left to the library's check. `use --stop` never signals them, and they are not among the blockers.
  `setup` and `move-home` still refuse while one runs, since it holds paths into the directory that moves.
  The spec words `exemptPids` as processes that run with `CLAUDE_CONFIG_DIR` set to an account directory;
  a shim is exempt for the reason behind that rule, that it does not follow the slot.
- **Never kill yourself.** `use` and `setup` walk their own parent chain. If an ancestor is a
  blocker they refuse (switching would pull the rug from under the session running the command), and
  they never signal an ancestor. The chain is walked through unfiltered `/proc/<pid>/stat` reads, not
  the user-filtered process table; if it cannot be followed to pid 1 (a read error), `use` and
  `setup` refuse. They also refuse when `CLAUDECODE` says that they run in a session and none is among the ancestors, as in
  a container.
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
| `ccma create <name>` | Spec A2 `Create`: an empty managed home and its first name. |
| `ccma setup <name>` | Once: adopt the current `~/.claude` as a managed home called `<name>` and create the slot. See below. |
| `ccma alias add\|rename\|remove` | Spec A2 aliases. `rename` and `remove` refuse while a process runs with the link as `CLAUDE_CONFIG_DIR` (or may do so), and ask when settings or plugin files mention it. `--link` is the macOS link. |
| `ccma move-home <account>` | Turn a plain home into a managed one. See below. |
| `ccma confirm <account>` | Spec A3 `ConfirmLogin`. |
| `ccma status` | Slot state and active account; the homes grouped by who is signed in, each with all its names, limits (available, until), usage and live sessions; blockers, and socket shims that do not block. |
| `ccma use <account> [--stop]` | Switch the slot. Refuses while blockers run unless `--stop`. Prints the sessions it stopped with their resume commands and offers `ccma move` for each. |
| `ccma run [account|@pool] [-- args]` | Launch `claude` with the spec's launch env (B1) under the named account, the first available of a pool (B6), or the directory's choice (below). In a terminal, and without `-p`, it stays as the parent and offers the next account when this one runs out. Otherwise it execs. |
| `ccma continue [account] [--from A] [--yes] [--allow-org-change] [-- args]` | Move the newest session of this directory to the named or next account (as `move`), then run it there as `run` does. Without `--from` it also asks when an account that cannot be read may have a newer copy of it. |
| `ccma resume [account:]<id> [account] [--yes] [--allow-org-change] [-- args]` | Resume the copy that spec B4 `FindSession` takes, in its own directory, after a `move` when another account is named. Refuses a session without its directory before anything is asked or moved, and one that is or may be running in any account (records that cannot be read: see `move`). Asks when an account that cannot be read may have a newer copy. `OrganizationsFor` (spec B8) says whether to ask about another organization first, and gives the arguments, with `--allow-account-switch` when another login had the session. |
| `ccma pickup [account:]<id> [account] [--allow-org-change] [-- args]` | Start a new conversation in the current directory, on the named account or the directory's, with a prompt to read the end of the session's transcript, say where it stopped and wait. Copies nothing. `OrganizationsFor` says whether to ask first, as for `resume`. |
| `ccma which` | The directory's choice, its reason, and the availability of each option. |
| `ccma claim <account> [DIR]`, `ccma unclaim` | Spec A3 `Claim` and `Unclaim`. |
| `ccma exec [-- args]` | What the shim calls: exec `claude` under the directory's choice. Leaves an explicit `CLAUDE_CONFIG_DIR` alone. |
| `ccma shim` | Print the shell function (`claude() { command ccma exec -- "$@"; }`) for bash, zsh and fish, and how to install a `claude` wrapper earlier in `PATH` for tools that do not read shell functions. The wrapper must not replace the real binary. |
| `ccma find [account:]<id>` | Spec B4 `LocateSession` across all accounts, or only the named one. `FindSession` says what could not be looked into. |
| `ccma sessions [--cwd DIR]` | Spec B4 `SessionsForAll` for a directory (default: the current one). |
| `ccma move [account:]<id> <account> [--yes] [--allow-org-change]` | A bare id means the one other account that holds the session; with several it refuses, and when an account cannot be read it asks. Spec B8 `PlanMove` then `MoveSession`. Refuses a session that is or may be running in any account. When nothing but session records that cannot be read makes that uncertain, it names them and asks, which `--yes` does not answer (then `MoveSession` with `Force`); a `sessions` directory that cannot be listed in the source or target stops it. Also refuses a target holding a diverged copy, and a target whose settings keep its sessions elsewhere, since `claude` would not find it there. A hop whose `crossesOrg` is not `false` (another organization's admins may read the history; `from`, `to` and `reason` of the plan are in the question) needs an interactive yes or `--allow-org-change`; `--yes` alone is not enough. Prints how to continue: `cd <cwd> && ccma run <account> -- --resume <id>` (the `cd` when the cwd is known) and the plain `claude` form once the account is active. |
| `ccma limits statusline [-- cmd args]` | Optional status line wrapper: runs the user's own status line command with the same stdin, prints its output, then records limits for the session's account. |
| `ccma limits set <account> --until WHEN`, `ccma limits clear <account>` | Record or forget limits by hand (B5). |
| `ccma limits hook` | Optional `StopFailure` hook: on a `rate_limit` error, records what the account's usage says (spec B2). |
| `ccma context [hook]` | What Claude should know about the accounts. `hook` is the `SessionStart` and `SubagentStart` hook of the plugin. See below. |

### The directory's choice

Spec A4 `Resolve` with `ignoreHookEnv`: environment, claims and markers, then the active account by
its real name so the launch is pinned. From a list or pool the first available account is taken; if
all are limited, the first runs with a warning, because a limit is advice (extra usage may apply). A
binding that cannot be resolved is an error and nothing starts.

### Who an account is meant for

`run`, `exec`, `resume`, `continue` and `pickup` record the login at the first launch that finds one. When another one is there later,
a claim or marker fails in the library (`LOGIN_MISMATCH`), and a launch by name or of the active account asks, or refuses
without a terminal. A yes starts it once and records nothing, since the reason may be to sign in again. `exec` leaves everything as
it is when there is neither a slot nor a binding.

### move-home

Refuses while any Claude Code process of the user runs, pinned or not, because it cannot be proved from session records that none
writes to the directory, and while a socket shim of the account runs or may run. The files that `setup` rewrites are backed up first. On Linux a link that already lies at the new place is swapped
with the directory in one `renameat2(RENAME_EXCHANGE)`, so the old path never disappears; a filesystem without it is refused. Elsewhere
the directory is renamed and the library makes the name; if that fails it is renamed back. Then paths and links are
rewritten as in `setup`, and a slot that went through the old path is linked straight to the home.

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
- Spec B3 `AccountOfHook` finds it from the payload, since Claude Code can remove `CLAUDE_CONFIG_DIR` from the
  environment of its children (`CLAUDE_CODE_SUBPROCESS_ENV_SCRUB`). When it cannot tell, for example after a switch
  under the session, the hooks say and record nothing. `ccma context` by hand then says that it is not known.
- A limit is recorded only when `overriddenBy` is known and empty. With that variable it is not known, since keys are
  removed too.
- The text holds names and paths. No emails or organizations, which Claude does not need, and no limits,
  which would soon be old. With one account there is no text.
- It names the skill only when it is installed: in the plugin that runs the hook, else in `skills/` of the
  session's config directory.
- The plugin (`plugin/`) is called `multi-account-for-claude-code`, since Claude Code reserves plugin names that
  start with `claude-`. Its hooks stay silent when `ccma` is missing or too old.

### setup

1. Refuse on macOS, and unless the slot is `unmanaged`, `~/.claude-<name>` does not exist, and no Claude
   Code process of the user runs.
2. Report pre-0.3 spec names found (`~/.claude-account`, `.multi-account.json` in accounts,
   `CLAUDE_MULTI_ACCOUNT` in the environment), since the libraries ignore them now.
3. Back up `~/.claude/plugins/*.json`, `~/.claude/settings.json` and `~/.claude.json` into
   `~/.claude/.claude-code-multi-account-backup-<timestamp>/`. It is always a new folder, so an earlier backup is
   never overwritten.
4. Spec B7 `Adopt(name)`. A refusal here leaves nothing changed but the backup.
5. In the adopted account's copies of those files, rewrite every occurrence of `<home>/.claude/` (with the slash, so `<home>/.claude-other/` is left
   alone) anywhere inside every JSON string value (never a key) to the path of the managed home, which no rename changes. That
   covers hook and `statusLine` commands in settings.json too. Values containing `~/.claude/`,
   `$HOME/.claude/` or `${HOME}/.claude/` are not rewritten and are listed as needing a manual
   edit. The rewrite is lexical, so formatting, key order and numbers stay byte for byte, and a
   file without a match is not written. A file that is itself a symbolic link is never written
   through; it is reported. Plugin caches and marketplaces hold absolute paths that would otherwise read
   through the link into another account.
6. Find symbolic links in every account, the adopted one included (top level, `skills/`,
   `agents/`, `commands/`), whose target starts with `<home>/.claude/`, and repoint them to
   the managed home after a yes (`--yes` or an interactive answer); without one they are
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
- `limits statusline` and `limits hook` record for the login of the session they run in (above, spec B5).

## Code layout

- Go module `github.com/PeterSR/claude-code-multi-account`, `cmd/ccma`, packages `internal/proc`
  (process table: interface plus an implementation for each system), `internal/cli` (commands, taking an
  environment struct with home, env, stdin/stdout, process table and clock so tests can fake all of
  it).
- `plugin/` is the Claude Code plugin (hooks and skill), `.claude-plugin/marketplace.json` lists it.
- Depends on the spec's Go library, `github.com/PeterSR/claude-code-multi-account-spec/go`.
- Standard library and `golang.org/x/sys` only besides the spec library.
