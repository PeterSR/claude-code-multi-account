package cli

import (
	"testing"
	"time"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

func TestRecordsLimitFromPublishedUsage(t *testing.T) {
	f := limitsFixture(t)
	f.write(".claude-personal/.claude.json", `{"oauthAccount":{"accountUuid":"u","organizationUuid":"o"}}`)
	used, reset := 100.0, "2026-12-21T14:00:00Z"
	_, err := ma.PublishUsage(f.e.Inputs(), ma.Login{AccountUUID: "u", OrganizationUUID: "o"}, ma.UsageReport{
		Source: "some-monitor", FetchedAt: epoch.Format(time.RFC3339),
		Windows: map[string]ma.UsageWindow{"five_hour": {Utilization: &used, ResetsAt: &reset}},
	})
	must(t, err)
	f.e.recordFromUsage("personal")
	if got := f.e.limitedUntil("personal", ""); got != epoch.Add(2*time.Hour) {
		t.Fatalf("limited until %v: %s", got, f.errb.String())
	}
}
