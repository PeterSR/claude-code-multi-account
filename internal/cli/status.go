package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

type statusProc struct {
	PID      int    `json:"pid"`
	Class    string `json:"class"`
	Why      string `json:"why,omitempty"`
	Ancestor bool   `json:"ancestor,omitempty"`
}

type statusShim struct {
	PID int `json:"pid"`
}

type statusAccount struct {
	Name         string  `json:"name"`
	Home         *string `json:"home"`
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
	Slot     ma.SlotInfo     `json:"slot"`
	Accounts []statusAccount `json:"accounts"`
	Logins   []statusLogin   `json:"logins"`
	// Homes are the config directories, each once, with every name it has.
	Homes     []ma.Home    `json:"homes"`
	Processes []statusProc `json:"processes"`
	// SocketShims are the entries of the active account that do not block `use`. liveSessions counts them too.
	SocketShims []statusShim `json:"socketShims"`
	// Problems say what could not be read, so that accounts may be missing here.
	Problems []string `json:"problems"`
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
	doc := statusDoc{Slot: *slot, Accounts: []statusAccount{}, Logins: []statusLogin{}, Processes: []statusProc{}, SocketShims: []statusShim{}, Problems: []string{}}
	now := e.Clock.Now()
	for _, a := range list.Accounts {
		sa := statusAccount{Name: a.Name, Home: a.Home, State: a.State, AliasOf: a.AliasOf, Available: true, UsageLimits: []ma.UsageLimit{}, Limits: []ma.LimitInfo{}}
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
	found := &ma.Detected{}
	if d, err := ma.Detect(in, ma.DetectOptions{}); err == nil {
		found = d
	}
	doc.Logins = e.logins(found.Accounts)
	if doc.Homes, err = ma.Homes(in); err != nil {
		doc.Homes = homesOf(found)
		doc.Problems = append(doc.Problems, e.unlisted(err)+", so accounts may be missing here")
	}
	procs, perr := e.ScanClaude()
	for _, c := range procs {
		doc.Processes = append(doc.Processes, statusProc{PID: c.PID, Class: c.Class.String(), Why: c.Why, Ancestor: c.Ancestor})
	}
	var shims []int
	if slot.Name != nil {
		// none when they cannot be verified
		shims, _ = e.verifiedSocketShims(*slot.Name)
	}
	for _, pid := range shims {
		doc.SocketShims = append(doc.SocketShims, statusShim{PID: pid})
	}
	for _, x := range doc.Problems {
		e.errorf("problem: %s", x)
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
	e.printAccounts(&doc)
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
	if len(shims) > 0 {
		e.printf("socket shims (do not block): %d (%s)", len(shims), pidList(shims))
	}
	return 0
}

// printAccounts lists the homes by who is signed in, each with all its names.
func (e *Env) printAccounts(doc *statusDoc) {
	byName := map[string]*statusAccount{}
	for i := range doc.Accounts {
		byName[doc.Accounts[i].Name] = &doc.Accounts[i]
	}
	shown := map[string]bool{}
	list := func(title string, pick func(*ma.Home) bool) {
		for i := range doc.Homes {
			h := &doc.Homes[i]
			if shown[h.Name] || !pick(h) {
				continue
			}
			shown[h.Name] = true
			if title != "" {
				e.printf("%s", title)
				title = ""
			}
			mark := " "
			if doc.Slot.Name != nil && slices.Contains(h.Aliases, *doc.Slot.Name) {
				mark = "*"
			}
			line := " " + mark + " " + calledBy(h.Name, h.Aliases)
			if len(h.Aliases) == 0 {
				line += "  has no name, give it one with `ccma alias add " + h.Name + " <name>`"
			}
			if h.State != ma.StateOK {
				line += "  " + stateText(h.State)
			} else if a := byName[h.Name]; a != nil {
				line += a.text()
			}
			if h.Login != nil && h.ExpectedLogin != nil && *h.Login != *h.ExpectedLogin {
				line += "  NOT the login it is meant for (" + shortLogin(h.ExpectedLogin) + ")"
			}
			e.printf("%s", line)
		}
	}
	e.printf("accounts:")
	for _, l := range doc.Logins {
		login := ma.Login{AccountUUID: l.AccountUUID, OrganizationUUID: l.OrganizationUUID}
		title := fmt.Sprintf(" %s  %s  (%s)", str(l.Email, "?"), str(l.Org, "-"), shortLogin(&login))
		list(title, func(h *ma.Home) bool { return h.State == ma.StateOK && h.Login != nil && *h.Login == login })
	}
	list(" not signed in", func(h *ma.Home) bool { return h.State == ma.StateOK && h.Login == nil })
	list(" other", func(*ma.Home) bool { return true })
}

func stateText(state string) string {
	switch state {
	case ma.StateGone:
		return "gone, nothing is there"
	case ma.StateUnreadable:
		return "cannot be read now"
	}
	return state
}

func (a *statusAccount) text() string {
	line := "  available"
	if !a.Available {
		line = "  limited until " + *a.AvailableAt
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
	return line
}

// unlisted says which directory cannot be listed, for an error of ma.Homes.
func (e *Env) unlisted(err error) string {
	var le *ma.Error
	if errors.As(err, &le) && le.Path != "" {
		return e.tilde(le.Path) + " cannot be listed"
	}
	return err.Error()
}

// homesOf are the homes that are known when not all can be listed. Who they are meant for is not.
func homesOf(d *ma.Detected) []ma.Home {
	out := []ma.Home{}
	id := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	for _, a := range d.Accounts {
		if a.Kind != ma.KindCustom {
			out = append(out, ma.Home{ID: id(a.Home), Kind: a.Kind, Name: cmp.Or(a.Name, a.Home), ConfigDir: a.ConfigDir, Aliases: a.Aliases, Login: a.Login, State: ma.StateOK})
		}
	}
	for _, a := range d.Unavailable {
		if a.Kind != ma.KindCustom {
			out = append(out, ma.Home{ID: id(a.Home), Kind: a.Kind, Name: a.Name, ConfigDir: a.ConfigDir, Aliases: []string{a.Name}, State: a.State})
		}
	}
	return out
}

// logins groups the accounts with a name by who is signed in. An account behind several links counts
// once, and one without a login is left out.
func (e *Env) logins(accounts []ma.DetectedAccount) []statusLogin {
	in := e.Inputs()
	out, at := []statusLogin{}, map[ma.Login]int{}
	for _, a := range accounts {
		if a.Login == nil || a.Name == "" {
			continue
		}
		i, ok := at[*a.Login]
		if !ok {
			i = len(out)
			at[*a.Login] = i
			l := statusLogin{AccountUUID: a.Login.AccountUUID, OrganizationUUID: a.Login.OrganizationUUID}
			if id, err := ma.IdentityFor(in, a); err == nil && id != nil {
				l.Email, l.Org = id.EmailAddress, id.OrganizationName
			}
			out = append(out, l)
		}
		out[i].Names = append(out[i].Names, a.Name)
	}
	return out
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
