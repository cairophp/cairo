package main

import "testing"

// --admin-socket takes the words that cairo.yml's admin.socket takes for no
// admin API (config.Off), in any case; a path is a path.
func TestAdminSocketFlagOffWords(t *testing.T) {
	p := project{}
	for _, word := range []string{"off", "Off", "OFF", "no", "No", "NO", "false", "False", "FALSE", "0"} {
		if got := p.adminSocket(word, "server.php"); got != "" {
			t.Errorf("--admin-socket %s: %q, want none", word, got)
		}
	}
	if got := p.adminSocket("/run/a.sock", "server.php"); got != "/run/a.sock" {
		t.Errorf("--admin-socket /run/a.sock: %q", got)
	}
}
