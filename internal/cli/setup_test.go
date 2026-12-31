package cli

import (
	"strings"
	"testing"
)

func TestSetupSafety(t *testing.T) {
	clean(t)
	for _, tc := range []struct{ args, reason string }{
		{"--no-input", "interactive"}, {"--no-write --force", "--no-write"},
		{"--backend apple-mail --account demo@example.org", "read-only"},
		{"--disable-commands auth.login", "allowed set"},
		{"--disable-commands auth.setup", "allowed set"},
		{"--enable-commands-exact auth.login", "allowed set"},
		{"--no-send", "interactive"},
	} {
		args := append([]string{"auth", "setup"}, strings.Fields(tc.args)...)
		if out := run(t, 1, args...); !strings.Contains(out, tc.reason) {
			t.Fatal(out)
		}
	}
	t.Setenv("YHMCLI_DISABLE_COMMANDS", "auth.login")
	run(t, 1, "auth", "setup", "--force", "--dry-run")
}
