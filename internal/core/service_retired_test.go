package core

import (
	"strings"
	"testing"
)

// withRetiredFake swaps the registry for one retired pair, message/oldchat,
// whose migration moves the service to a uma adapter and reports one missing
// option and one missing binding.
func withRetiredFake(t *testing.T) {
	t.Helper()
	saved := serviceMigrations
	t.Cleanup(func() { serviceMigrations = saved })
	serviceMigrations = map[string]ServiceMigration{}
	RegisterServiceMigration("message", "oldchat", func(svc *ServiceConfig) (*ServiceConfig, []string) {
		moveServiceToUma(svc, UmaAdapterTelegram)
		delete(svc.Options, "legacy")
		svc.Env["MOVED"] = "kept"
		return svc, []string{"bot_username", "TELEGRAM_WEBHOOK_SECRET_TOKEN (at least 16 bytes)"}
	})
}

func retiredFixture() *ServiceConfig {
	return &ServiceConfig{
		ID: "chat", Type: "message", Adapter: "OldChat", Profile: "p",
		Env:     map[string]string{"TELEGRAM_BOT_TOKEN": "secret:BOT"},
		Options: map[string]string{"default_action": "p=a", "legacy": "x"},
	}
}

func TestValidateServiceConfig_RetiredAdapterIsOneIssue(t *testing.T) {
	withRetiredFake(t)
	// Everything else about the service is invalid too (no id, no profile):
	// a retired adapter reports only that it was retired.
	svc := &ServiceConfig{Type: "message", Adapter: "oldchat"}
	result := ValidateServiceConfig(svc)
	if result.Valid || len(result.Issues) != 1 {
		t.Fatalf("result = %+v, want invalid with exactly one issue", result)
	}
	issue := result.Issues[0]
	for _, want := range []string{"message/oldchat", "retired", "aps migrate services", "--dry-run"} {
		if !strings.Contains(issue, want) {
			t.Errorf("issue %q lacks %q", issue, want)
		}
	}
}

func TestValidateServiceConfig_ChecksTheRegistryNotAList(t *testing.T) {
	withRetiredFake(t)
	svc := &ServiceConfig{ID: "s", Type: "message", Adapter: "other", Profile: "p"}
	if result := ValidateServiceConfig(svc); strings.Contains(strings.Join(result.Issues, "\n"), "retired") {
		t.Fatalf("unregistered adapter reported as retired: %v", result.Issues)
	}
	RegisterServiceMigration("message", "other", func(s *ServiceConfig) (*ServiceConfig, []string) { return s, nil })
	if result := ValidateServiceConfig(svc); result.Valid || len(result.Issues) != 1 || !strings.Contains(result.Issues[0], "retired") {
		t.Fatalf("a newly registered pair is not retired: %+v", result)
	}
}

func TestPlanServiceMigration(t *testing.T) {
	withRetiredFake(t)
	svc := retiredFixture()
	plan, ok := PlanServiceMigration(svc)
	if !ok {
		t.Fatal("no plan for a retired service")
	}
	if plan.ID != "chat" || plan.From != "message/oldchat" || plan.UmaAdapter != UmaAdapterTelegram {
		t.Errorf("plan = %+v", plan)
	}
	if plan.Service.Adapter != AdapterUma || plan.Service.Env["MOVED"] != "kept" || plan.Service.Env["TELEGRAM_BOT_TOKEN"] != "secret:BOT" {
		t.Errorf("migrated service = %+v", plan.Service)
	}
	if len(plan.Missing) != 2 {
		t.Errorf("missing = %v", plan.Missing)
	}
	// The service passed in is untouched, maps included.
	if svc.Adapter != "OldChat" || svc.Options["legacy"] != "x" || svc.Env["MOVED"] != "" {
		t.Errorf("the planned service was changed: %+v", svc)
	}
	if _, ok := PlanServiceMigration(&ServiceConfig{Type: "message", Adapter: "uma"}); ok {
		t.Error("a uma service has a plan")
	}
}

func TestRetiredServiceAddRefusal(t *testing.T) {
	withRetiredFake(t)
	msg, ok := RetiredServiceAddRefusal(&ServiceConfig{Type: "message", Adapter: "oldchat"})
	if !ok {
		t.Fatal("a retired adapter is not refused")
	}
	for _, want := range []string{"message/oldchat", "aps migrate services", "--uma-adapter", UmaAdapterTelegram} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal %q lacks %q", msg, want)
		}
	}
	if _, ok := RetiredServiceAddRefusal(&ServiceConfig{Type: "message", Adapter: "uma"}); ok {
		t.Error("a uma service is refused")
	}
}

func TestRetiredServiceNoticeNamesNoConfiguration(t *testing.T) {
	notice := RetiredServiceNotice()
	if !strings.Contains(notice, "aps migrate services") {
		t.Errorf("notice %q does not name the command", notice)
	}
	for _, leak := range []string{"message/", "telegram", "slack", "teams"} {
		if strings.Contains(strings.ToLower(notice), leak) {
			t.Errorf("notice %q names configuration %q", notice, leak)
		}
	}
}

// Every provider retired for uma is covered by the generic handling: one
// validation issue naming the command, and an add refusal.
func TestRetiredServiceAdapters_AllRealPairsAreHandled(t *testing.T) {
	want := []string{"message/discord", "message/slack", "message/teams", "message/telegram", "ticket/email"}
	for _, pair := range want {
		typ, adapter, _ := strings.Cut(pair, "/")
		svc := &ServiceConfig{ID: "s", Type: typ, Adapter: adapter, Profile: "p"}
		result := ValidateServiceConfig(svc)
		if result.Valid || len(result.Issues) != 1 || !strings.Contains(result.Issues[0], pair+" was retired") {
			t.Errorf("%s: validation = %+v", pair, result)
		}
		if refusal, ok := RetiredServiceAddRefusal(svc); !ok || !strings.Contains(refusal, MigrateServicesCommand) {
			t.Errorf("%s: add refusal = %q, %v", pair, refusal, ok)
		}
	}
	got := RetiredServiceAdapters()
	for _, pair := range want {
		found := false
		for _, g := range got {
			found = found || g == pair
		}
		if !found {
			t.Errorf("RetiredServiceAdapters() = %v, lacks %s", got, pair)
		}
	}
}
