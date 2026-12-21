package platform

import (
	"path/filepath"
	"testing"
)

func TestPortalTokenIsScopedToTheRequestedMonitor(t *testing.T) {
	paths := ForTest(t.TempDir())
	if got := paths.PortalTokenFor(""); got != paths.PortalToken {
		t.Fatalf("empty monitor token = %q, want shared %q", got, paths.PortalToken)
	}
	one := paths.PortalTokenFor("DP-1")
	two := paths.PortalTokenFor("HDMI-A-1")
	if one == paths.PortalToken || two == paths.PortalToken {
		t.Fatal("a monitor reused the shared portal token")
	}
	if one == two {
		t.Fatal("two monitors shared one portal token")
	}
	if filepath.Dir(one) != filepath.Dir(paths.PortalToken) {
		t.Fatalf("monitor token folder = %q, want %q", filepath.Dir(one), filepath.Dir(paths.PortalToken))
	}
	if got, want := filepath.Base(one), "portal-DP-1.token"; got != want {
		t.Fatalf("DP-1 token name = %q, want %q", got, want)
	}
	if got, want := filepath.Base(paths.PortalTokenFor("DP/1")), "portal-DP_1.token"; got != want {
		t.Fatalf("sanitized token name = %q, want %q", got, want)
	}
}
