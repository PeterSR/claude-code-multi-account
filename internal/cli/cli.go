package cli

import "strings"

const usage = `usage: ccma <command> [args]

commands:
  setup <name> [--yes]                 adopt ~/.claude as ~/.claude-<name> and create the slot
  status [--json]                      slot, accounts, limits, sessions, blockers
  use <account> [--stop] [--yes]       switch the slot
  run <account|@pool> [-- args]        launch claude under an account
  exec [-- args]                       pin to the active account and exec claude (used by the shim)
  shim                                 print the shell function and PATH wrapper instructions
  find <session-id>                    locate a session in every account
  sessions [--cwd DIR]                 sessions of a directory in every account
  move <account:id> <account> [--yes]  continue a session in another account
  limits statusline [-- cmd args]      status line wrapper that records rate limits
  limits hook                          StopFailure hook that records rate limits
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
	case "setup":
		return cmdSetup(e, rest)
	case "status":
		return cmdStatus(e, rest)
	case "use":
		return cmdUse(e, rest)
	case "run":
		return cmdRun(e, rest)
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
	case "limits":
		return cmdLimits(e, rest)
	}
	e.errorf("unknown command %q\n%s", args[0], strings.TrimRight(usage, "\n"))
	return 2
}
