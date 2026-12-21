---
name: claude-code-accounts
description: Work with several Claude Code accounts on one machine using ccma. Use when the user mentions their work or personal (or any other) Claude account, asks which account this is or who is logged in, wants a session or conversation from another account, wants to continue one on another account, says to continue or look at a session by its id, has hit a usage limit and wants to go on elsewhere, or wants a directory to use a certain account.
---

# Claude Code accounts

An account is a Claude Code config directory: `~/.claude-<name>`, and `~/.claude` for `default`. Each
has its own login, settings, history and sessions. The name is only this machine's name for it.

With `ccma` set up, `~/.claude` can be a link to one of the others, the active account. `ccma status`
then says `slot: managed`.

## Which account is this?

A session runs on the account `CLAUDE_CONFIG_DIR` points to, or on `~/.claude` when it is unset. The
text about accounts at the start of the session names it. `ccma context` prints it again.

`ccma which` answers another question: which account `claude` would start with in this directory. The
two can differ.

## Look things up

These change nothing:

| To find | Run |
|---|---|
| Accounts, logins, usage, limits, running sessions | `ccma status`, or `ccma status --json` |
| The account a directory leads to, and why | `ccma which` |
| Sessions of a directory in every account, newest first | `ccma sessions --cwd DIR` |
| A session by id, in every account (or in one: `<account>:<session-id>`) | `ccma find <session-id>` |

Sessions are written as `<account>:<session-id>`. `ccma find` and `ccma move` also take the id alone. To
search by content, search `projects/` in the config directory of every account.

## "Continue session <id>"

You cannot turn into another session, but you can pick up its work here. Do not ask which account it is
in, look:

1. `ccma find <id>` gives its account, status, directory and transcript path. If several accounts hold a
   copy, take the newest, which is first.
2. If its status is `live`, it is open somewhere else. Say so and ask before you go on.
3. If it is in another account, reading it sends its content to the organization of this session's account.
   Compare the organizations in `ccma status`. Unless they are the same, tell the user and ask before you
   open the transcript.
4. Read the transcript: the last compaction summary if there is one, the user's messages, and the end. It is
   JSON lines and can be large, so extract these instead of reading the whole file.
5. Say in a few lines where it stopped, check the files it worked on, and carry on. If its directory is not
   the current one, say so first.
6. Mention how to resume the real conversation with its full context. In this account that is
   `cd <directory> && claude --resume <id>`. In another account it is `ccma run <account> -- --resume <id>` in
   that directory, or the move below to have it on this account.

## Continue a conversation on another account

Only when the user asks. `ccma move <session-id> <account>` copies it and keeps the
original. It asks first, and without a terminal the answer is no, so:

1. Find the session with `ccma sessions` or `ccma find`. It must not be running, so the session you are
   in cannot be moved from inside. Tell the user to exit it and run `ccma continue [account]` in the
   same directory.
2. Run the move with `--yes` once the user has asked for exactly that move.
3. If it says that the target belongs to another organization, stop and tell the user: the admins there may
   be able to read the whole history. Add `--allow-org-change` only after they accept that.
4. Give the user the command it prints. Do not start it yourself, since it needs their terminal.

If it reports that the target holds a different copy, nothing was moved. Tell the user and do not delete
either copy.

## Tie a directory to an account

`ccma claim <account> [DIR]` makes `ccma run`, and plain `claude` with the shim, use that account below the
directory. `ccma unclaim <account> [DIR]` releases it. It affects new sessions, not this one.

## Leave to the user

- `ccma use` switches the active account for everything that uses `~/.claude`. Never add `--stop`
  unasked: it ends other running sessions.
- `ccma setup` moves `~/.claude`, and needs every Claude Code process stopped.
- `ccma run` and `ccma continue` start an interactive `claude`.
- Logging in: `ccma run <account>`, then `/login`.

## Never

- Copy or edit `.credentials.json`, or move a login between accounts in any other way.
- Set `CLAUDE_CONFIG_DIR` to `~/.claude`. Claude Code then reads another global config file, and the account
  looks logged out. Unset the variable instead.
- Copy session files by hand. `ccma move` checks for running sessions and for diverged copies.
