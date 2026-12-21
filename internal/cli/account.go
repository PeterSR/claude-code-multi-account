package cli

import (
	"fmt"
	"slices"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// account is the name of the one home that a reference leads to: a name, a home id or the ids of the
// login. It is the name the library uses in its results, so the two can be compared.
func (e *Env) account(ref string) (string, error) {
	dirs, err := ma.SelectAccounts(e.Inputs(), []string{ref})
	if err != nil {
		return "", err
	}
	if len(dirs) != 1 {
		names := make([]string, len(dirs))
		for i, d := range dirs {
			names[i] = d.Name
		}
		return "", &ma.Error{Code: ma.CodeReferenceAmbiguous,
			Message: fmt.Sprintf("%s is signed in to several accounts here, name one: %s", ref, strings.Join(names, ", "))}
	}
	return dirs[0].Name, nil
}

// known is account, or the reference itself when it leads nowhere: whoever uses it gets the error.
func (e *Env) known(ref string) string {
	if name, err := e.account(ref); err == nil {
		return name
	}
	return ref
}

// home is the home of an account name, nil when there is none.
func (e *Env) home(name string) (*ma.Home, error) {
	homes, err := ma.Homes(e.Inputs())
	if err != nil {
		return nil, err
	}
	for i, h := range homes {
		if h.Name == name || slices.Contains(h.Aliases, name) {
			return &homes[i], nil
		}
	}
	return nil, nil
}

// calledBy are the names of a home for people. default is left out when there is another one: it is
// only the slot.
func calledBy(h *ma.Home) string {
	names := slices.DeleteFunc(slices.Clone(h.Aliases), func(n string) bool { return n == ma.DefaultName && len(h.Aliases) > 1 })
	if len(names) == 0 {
		return h.Name
	}
	return strings.Join(names, ", ")
}

func shortLogin(l *ma.Login) string {
	return short(l.AccountUUID) + "." + short(l.OrganizationUUID)
}

// mayLaunch asks before claude starts for somebody else than the account is meant for. The first
// launch with a login records that login as the one it is meant for.
func (e *Env) mayLaunch(name string) bool {
	return e.mayUse(name, "Start it anyway, for example to sign in again?")
}

func (e *Env) mayUse(name, question string) bool {
	h, err := e.home(name)
	if err != nil {
		e.fail(err)
		return false
	}
	if h == nil || h.Login == nil {
		return true
	}
	if env, err := ma.Env(e.Inputs(), name, ma.EnvOptions{}); err == nil && len(env.OverriddenBy) > 0 {
		return true // that login is not used
	}
	if h.ExpectedLogin == nil {
		if _, err := ma.ConfirmLogin(e.Inputs(), name); err != nil {
			e.errorf("warning: cannot record who %s is meant for: %v", name, err)
		}
		return true
	}
	if *h.ExpectedLogin == *h.Login {
		return true
	}
	email := ""
	if id, err := ma.Identity(e.Inputs(), name); err == nil && id != nil && id.EmailAddress != nil {
		email = *id.EmailAddress + ", "
	}
	e.errorf("%s is signed in to another account (%s%s) than the one it is meant for (%s).", name, email, shortLogin(h.Login), shortLogin(h.ExpectedLogin))
	e.errorf("If that is right, run `ccma confirm %s`.", name)
	if e.Terminal && e.confirm(question, false) {
		return true
	}
	e.errorf("nothing was started or changed")
	return false
}

// cmdConfirm records who is signed in now as the login an account is meant for.
func cmdConfirm(e *Env, args []string) int {
	p, err := parseArgs(args, nil, nil)
	if err != nil || len(p.Pos) != 1 {
		e.errorf("usage: ccma confirm <account>")
		return 2
	}
	name, err := e.account(p.Pos[0])
	if err != nil {
		return e.fail(err)
	}
	r, err := ma.ConfirmLogin(e.Inputs(), name)
	if err != nil {
		return e.fail(err)
	}
	who := shortLogin(&r.Login)
	if id, err := ma.Identity(e.Inputs(), name); err == nil && id != nil {
		who = fmt.Sprintf("%s, %s (%s)", str(id.EmailAddress, "?"), str(id.OrganizationName, "?"), who)
	}
	e.printf("%s is meant for %s", name, who)
	return 0
}

// cmdCreate makes an empty account.
func cmdCreate(e *Env, args []string) int {
	p, err := parseArgs(args, nil, nil)
	if err != nil || len(p.Pos) != 1 {
		e.errorf("usage: ccma create <name>")
		return 2
	}
	r, err := ma.Create(e.Inputs(), p.Pos[0])
	if err != nil {
		return e.fail(err)
	}
	e.printf("created %s in %s", r.Name, r.ConfigDir)
	e.printf("start it with `ccma run %s`, then sign in with /login", r.Name)
	return 0
}
