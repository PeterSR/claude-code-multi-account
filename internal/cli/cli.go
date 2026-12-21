package cli

import "strings"

const usage = `usage: ccma <command> [args]

commands:
  create <name>                        make a new account to sign in to
  setup <name> [--yes]                 give ~/.claude a name and make it the switchable active account
  status [--json]                      slot, accounts, limits, sessions, blockers
  use <account> [--stop]               switch the slot
  run [account|@pool] [-- args]        launch claude; without an account, the directory's or the active one
  continue [account] [-- args]         continue this directory's newest session on another account
  resume [account:]<id> [account]      resume a session where it is, or on another account
  pickup [account:]<id> [account]      start a new conversation that reads where another one stopped
  which                                the account this directory leads to, and why
  claim <account> [DIR]                tie a directory to an account (unclaim releases it)
  exec [-- args]                       what the shim calls: like run, but replaces itself with claude
  alias add|rename|remove              give an account another name, or change or remove one
  move-home <account> [--yes]          move an account to its fixed place, so its names can change
  confirm <account>                    accept who is signed in as the one the account is meant for
  shim                                 print the shell function and PATH wrapper instructions
  find [account:]<session-id>          locate a session in every account, or in one
  sessions [--cwd DIR]                 sessions of a directory in every account
  move [account:]<id> <account>        move a stopped session to another account
  limits set|clear <account>           record a limit by hand, or forget limits
  limits statusline [-- cmd args]      status line wrapper that records rate limits
  limits hook                          StopFailure hook that records rate limits
  context [hook]                       what Claude should know about the accounts; hook adds it to a session

An <account> is a name, a home id (h.<12 digits>), or the ids of the login: <account id>[.<organization id>].
`

// Run dispatches a command line (without the program name) and returns the exit code.
func Run(e *Env, args []string) int {
	if len(args) == 0 {
		e.errorf("%s", strings.TrimRight(usage, "\n"))
		return 2
	}
	rest := args[1:]
	switch args[0] {
	case "help", "-h", "--help":
		e.printf("%s", strings.TrimRight(usage, "\n"))
		return 0
	case "create":
		return cmdCreate(e, rest)
	case "alias":
		return cmdAlias(e, rest)
	case "move-home":
		return cmdMoveHome(e, rest)
	case "confirm":
		return cmdConfirm(e, rest)
	case "setup":
		return cmdSetup(e, rest)
	case "status":
		return cmdStatus(e, rest)
	case "use":
		return cmdUse(e, rest)
	case "run":
		return cmdRun(e, rest)
	case "continue":
		return cmdContinue(e, rest)
	case "resume":
		return cmdResume(e, rest)
	case "pickup":
		return cmdPickup(e, rest)
	case "which":
		return cmdWhich(e, rest)
	case "claim":
		return cmdClaim(e, rest, true)
	case "unclaim":
		return cmdClaim(e, rest, false)
	case "exec":
		return cmdExec(e, rest)
	case "shim":
		return cmdShim(e, rest)
	case "find":
		return cmdFind(e, rest)
	case "sessions":
		return cmdSessions(e, rest)
	case "move":
		return cmdMove(e, rest)
	case "context":
		return cmdContext(e, rest)
	case "limits":
		return cmdLimits(e, rest)
	}
	e.errorf("unknown command %q\n%s", args[0], strings.TrimRight(usage, "\n"))
	return 2
}
