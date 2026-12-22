package cli

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestStatusGroupsNamesByLogin(t *testing.T) {
	f := useFixture(t) // work is active, so default is a link to it
	login := func(name, org string) {
		f.write(".claude-"+name+"/.claude.json", `{"oauthAccount":{"emailAddress":"p@example.com","accountUuid":"uuid-personal","organizationUuid":"`+org+`"}}`)
	}
	login("second", "org-personal")             // the same login as personal
	login("third", "org-other")                 // the same person in another organization
	f.write(".claude-empty/.claude.json", "{}") // nobody signed in
	if code := f.run("status", "--json"); code != 0 {
		t.Fatal(f.errb.String())
	}
	var doc struct{ Logins []statusLogin }
	must(t, json.Unmarshal(f.out.Bytes(), &doc))
	got := map[string][]string{}
	for _, l := range doc.Logins {
		got[l.AccountUUID+"."+l.OrganizationUUID] = l.Names
	}
	want := map[string][]string{
		"uuid-work.org-work":         {"work"},
		"uuid-personal.org-personal": {"personal", "second"},
		"uuid-personal.org-other":    {"third"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	f.run("status")
	contains(t, f.out.String(), "(uuid-per.org-pers)\n   personal  available\n   second  available\n", " * work", "not signed in\n   empty")
}
