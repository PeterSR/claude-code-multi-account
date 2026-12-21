package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

type statusProc struct {
	PID      int    `json:"pid"`
	Class    string `json:"class"`
	Why      string `json:"why,omitempty"`
	Ancestor bool   `json:"ancestor,omitempty"`
}

type statusAccount struct {
	Name         string  `json:"name"`
	State        string  `json:"state"`
	Active       bool    `json:"active"`
	AliasOf      *string `json:"aliasOf"`
	Email        *string `json:"email"`
	Org          *string `json:"organization"`
	Available    bool    `json:"available"`
	AvailableAt  *string `json:"availableAt"`
	LiveSessions int     `json:"liveSessions"`
	// Usage is how much is used, by window. UsageStale says it is too old to trust.
	Usage      map[string]ma.UsageWindow `json:"usage"`
	UsageStale bool                      `json:"usageStale"`
	// UsageLimits is the same by Claude Code's meters, which include those of one model.
	UsageLimits []ma.UsageLimit `json:"usageLimits"`
	// Limits are the recorded limits that have not passed. available covers only those of all models.
	Limits []ma.LimitInfo `json:"limits"`
}

// statusLogin is one real account, by Claude Code's own ids, and the local names signed in to it.
type statusLogin struct {
	AccountUUID      string   `json:"accountUuid"`
	OrganizationUUID string   `json:"organizationUuid"`
	Email            *string  `json:"email"`
	Org              *string  `json:"organization"`
	Names            []string `json:"names"`
}

type statusDoc struct {
	Slot      ma.SlotInfo     `json:"slot"`
	Accounts  []statusAccount `json:"accounts"`
	Logins    []statusLogin   `json:"logins"`
	Processes []statusProc    `json:"processes"`
}

func str(p *string, def string) string {
	if p == nil {
		return def
	}
	return *p
}

func cmdStatus(e *Env, args []string) int {
	p, err := parseArgs(args, []string{"json"}, nil)
	if err != nil || len(p.Pos) != 0 {
		e.errorf("usage: ccma status [--json]")
		return 2
	}
	in := e.Inputs()
	slot, err := ma.Slot(in)
	if err != nil {
		return e.fail(err)
	}
	list, err := ma.List(in)
	if err != nil {
		return e.fail(err)
	}
	doc := statusDoc{Slot: *slot, Accounts: []statusAccount{}, Logins: []statusLogin{}, Processes: []statusProc{}}
	now := e.Clock.Now()
	for _, a := range list.Accounts {
		sa := statusAccount{Name: a.Name, State: a.State, AliasOf: a.AliasOf, Available: true, UsageLimits: []ma.UsageLimit{}, Limits: []ma.LimitInfo{}}
		sa.Active = slot.Name != nil && *slot.Name == a.Name
		if a.State == ma.StateOK {
			if id, err := ma.Identity(in, a.Name); err == nil && id != nil {
				sa.Email, sa.Org = id.EmailAddress, id.OrganizationName
			}
			if at, err := ma.AvailableAt(in, a.Name, now, ""); err == nil && at.AvailableAt != nil {
				sa.Available, sa.AvailableAt = false, at.AvailableAt
			}
			if u, err := ma.Usage(in, a.Name); err == nil && u != nil {
				sa.Usage, sa.UsageStale, sa.UsageLimits = u.Windows, u.Stale, u.Limits
			}
			if r, err := ma.Limits(in, a.Name); err == nil {
				for _, l := range r.Limits {
					if t, ok := ma.ParseInstant(l.Until); ok && t.After(now) {
						sa.Limits = append(sa.Limits, l)
					}
				}
			}
			if ls, err := ma.LiveSessions(in, a.Name); err == nil {
				for _, s := range ls.Sessions {
					if s.Status == ma.SessionLive {
						sa.LiveSessions++
					}
				}
			}
		}
		doc.Accounts = append(doc.Accounts, sa)
	}
	if doc.Logins, err = e.logins(); err != nil {
		return e.fail(err)
	}
	procs, perr := e.ScanClaude()
	for _, c := range procs {
		doc.Processes = append(doc.Processes, statusProc{PID: c.PID, Class: c.Class.String(), Why: c.Why, Ancestor: c.Ancestor})
	}
	if p.Bools["json"] {
		b, _ := json.MarshalIndent(doc, "", "  ")
		e.printf("%s", b)
		return 0
	}
	if slot.Name != nil {
		e.printf("slot: managed, active account %s", *slot.Name)
	} else {
		e.printf("slot: %s", slot.State)
	}
	e.printf("accounts:")
	for _, a := range doc.Accounts {
		mark := " "
		if a.Active {
			mark = "*"
		}
		line := fmt.Sprintf(" %s %s", mark, a.Name)
		switch {
		case a.State != ma.StateOK:
			line += "  " + a.State
		case a.AliasOf != nil:
			line += "  alias of " + *a.AliasOf
		default:
			line += fmt.Sprintf("  %s  %s", str(a.Email, "no login"), str(a.Org, "-"))
			if a.Available {
				line += "  available"
			} else {
				line += "  limited until " + *a.AvailableAt
			}
			for _, l := range a.Limits {
				if l.Model != nil {
					line += "  " + *l.Model + " limited until " + l.Until
				}
			}
			line += usageText(a.Usage, a.UsageLimits, a.UsageStale)
			if a.LiveSessions > 0 {
				line += fmt.Sprintf("  %d live session(s)", a.LiveSessions)
			}
		}
		e.printf("%s", line)
	}
	if len(doc.Logins) > 0 {
		e.printf("logins (who is signed in, and the names for it here):")
		for _, l := range doc.Logins {
			e.printf("   %s  %s  account %s  organization %s: %s", str(l.Email, "?"), str(l.Org, "-"),
				short(l.AccountUUID), short(l.OrganizationUUID), strings.Join(l.Names, ", "))
		}
	}
	if perr != nil {
		e.printf("processes: cannot scan (%v)", perr)
		return 0
	}
	var bl, pin []string
	for _, c := range doc.Processes {
		desc := fmt.Sprintf("%d", c.PID)
		if c.Ancestor {
			desc += " (ancestor)"
		}
		if c.Class == "blocker" {
			bl = append(bl, fmt.Sprintf("%s: %s", desc, c.Why))
		} else {
			pin = append(pin, desc)
		}
	}
	if len(bl) == 0 {
		e.printf("blockers: none")
	} else {
		e.printf("blockers (follow the slot): %d", len(bl))
		for _, b := range bl {
			e.printf("  %s", b)
		}
	}
	e.printf("pinned: %d%s", len(pin), map[bool]string{true: " (" + strings.Join(pin, ", ") + ")", false: ""}[len(pin) > 0 && len(pin) <= 20])
	return 0
}

// logins groups the accounts by who is signed in. An account behind several links counts once, and
// one without a login is left out.
func (e *Env) logins() ([]statusLogin, error) {
	in := e.Inputs()
	accounts, err := ma.SelectAccounts(in, nil)
	if err != nil {
		return nil, err
	}
	out, at := []statusLogin{}, map[ma.Login]int{}
	for _, a := range accounts {
		if a.Login == nil {
			continue
		}
		i, ok := at[*a.Login]
		if !ok {
			i = len(out)
			at[*a.Login] = i
			l := statusLogin{AccountUUID: a.Login.AccountUUID, OrganizationUUID: a.Login.OrganizationUUID}
			if id, err := ma.Identity(in, a.Name); err == nil && id != nil {
				l.Email, l.Org = id.EmailAddress, id.OrganizationName
			}
			out = append(out, l)
		}
		out[i].Names = append(out[i].Names, a.Name)
	}
	return out, nil
}

// short is the first part of a uuid, enough to tell a few apart. --json has the whole.
func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// usageText is "  5h 64%  7d 31%  fable 2%" from the usage, empty when there is none.
func usageText(w map[string]ma.UsageWindow, limits []ma.UsageLimit, stale bool) string {
	out := ""
	for _, k := range [][2]string{{"five_hour", "5h"}, {"seven_day", "7d"}} {
		if u, ok := w[k[0]]; ok && u.Utilization != nil {
			out += fmt.Sprintf("  %s %.0f%%", k[1], *u.Utilization)
		}
	}
	for _, l := range limits {
		if l.ScopeKey != nil && l.Percent != nil {
			out += fmt.Sprintf("  %s %.0f%%", *l.ScopeKey, *l.Percent)
		}
	}
	if out != "" && stale {
		out += " (old)"
	}
	return out
}
