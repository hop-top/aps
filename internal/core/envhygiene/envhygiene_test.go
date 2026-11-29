package envhygiene

import (
	"slices"
	"testing"
)

var parent = []string{
	"PATH=/bin", "HOME=/h", "LC_ALL=C", "FOO_API_KEY=x", "AWS_REGION=r",
	"AWS_SECRET=s", "APS_X=1", "junk",
}

func keys(env []string) []string { return Keys(Base(env, Config{})) }

func TestBaseDefaultDropsUnlisted(t *testing.T) {
	got := keys(parent)
	if slices.Contains(got, "FOO_API_KEY") || slices.Contains(got, "AWS_SECRET") {
		t.Fatalf("leaked: %v", got)
	}
	for _, k := range []string{"PATH", "HOME", "LC_ALL", "APS_X"} {
		if !slices.Contains(got, k) {
			t.Errorf("missing %s: %v", k, got)
		}
	}
}

func TestBasePassthrough(t *testing.T) {
	got := Keys(Base(parent, Config{Passthrough: []string{"FOO_API_KEY", "AWS_*"}}))
	for _, k := range []string{"FOO_API_KEY", "AWS_REGION", "AWS_SECRET"} {
		if !slices.Contains(got, k) {
			t.Errorf("missing %s", k)
		}
	}
}

func TestBaseInheritAll(t *testing.T) {
	got := Base(parent, Config{Inherit: "ALL"})
	if len(got) != len(parent) {
		t.Fatalf("got %v", got)
	}
}
