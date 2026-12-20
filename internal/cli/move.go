package cli

import ma "github.com/PeterSR/claude-code-multi-account-spec/go"

// cmdMove is registered but waits for spec B8. Wire it by setting Env.Mover in main.go.
func cmdMove(e *Env, args []string) int {
	if e.Mover == nil {
		e.errorf("not available yet: needs spec B8")
		return 2
	}
	p, err := parseArgs(args, []string{"yes"}, nil)
	if err != nil || len(p.Pos) != 2 {
		e.errorf("usage: ccma move <account:id> <account> [--yes]")
		return 2
	}
	ref, err := ma.ParseSessionRef(p.Pos[0])
	if err != nil {
		return e.fail(err)
	}
	return e.Mover.Move(e, ref, p.Pos[1], p.Bools["yes"])
}
