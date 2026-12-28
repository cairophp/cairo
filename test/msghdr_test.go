package test

import "testing"

// The binary's sendmsg() and recvmsg() stand in front of libc's, also in a
// static binary, whose libc (musl) has padding in the message's struct where
// the kernel reads a length: a caller that never set it is served as libc
// serves it.
func TestAMessageWithUnsetPadding(t *testing.T) {
	needsNative(t)
	got := runCLI(t, cliRun{args: []string{"php", "-r", `echo Cairo\Native::call('probe.unset_padding');`}})
	if got.stdout != "sent and received" {
		t.Errorf("a byte and a descriptor over a socket pair: %q\n%s", got.stdout, got.stderr)
	}
}
