package core

import "testing"

func TestServiceMigrationRegistry(t *testing.T) {
	saved := serviceMigrations
	t.Cleanup(func() { serviceMigrations = saved })
	serviceMigrations = map[string]ServiceMigration{}

	if _, ok := ServiceMigrationFor(&ServiceConfig{Type: "message", Adapter: "x"}); ok {
		t.Fatal("unregistered pair has a migration")
	}
	m := func(svc *ServiceConfig) (*ServiceConfig, []string) { return svc, nil }
	RegisterServiceMigration("Message", " X ", m)
	if _, ok := ServiceMigrationFor(&ServiceConfig{Type: "message", Adapter: "x"}); !ok {
		t.Fatal("registered pair not found (type and adapter are case and space insensitive)")
	}
	if _, ok := ServiceMigrationFor(nil); ok {
		t.Fatal("nil service has a migration")
	}
	if got := RetiredServiceAdapters(); len(got) != 1 || got[0] != "message/x" {
		t.Fatalf("RetiredServiceAdapters() = %v", got)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate registration did not panic")
		}
	}()
	RegisterServiceMigration("message", "x", m)
}
