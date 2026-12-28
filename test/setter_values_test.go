package test

import "testing"

// A setting that is no number of seconds, no share or no size of memory is
// refused where the app names it, with an error that says so, and not by
// what reads the declaration later.
func TestSettersRefuseWhatIsNoNumber(t *testing.T) {
	for call, want := range map[string]string{
		"detectBlocking(NAN)":               "detectBlocking must be a number of seconds, 0 or more",
		"detectBlocking(INF)":               "detectBlocking must be a number of seconds, 0 or more",
		"slowRequests(NAN)":                 "slowRequests must be a number of seconds, 0 or more",
		"heavyRoutes(INF)":                  "heavyRoutes must be a number of seconds, 0 or more",
		"tracing(sample: NAN)":              "tracing: sample must be between 0 and 1",
		`maxMemory("9999999999G")`:          "the memory size '9999999999G' is more than a number of bytes can be",
		`nonBlocking(["redis\n"])`:          `nonBlocking(): not an extension name: 'redis` + "\n'",
		"detectBlocking(0.5)":               "taken",
		`maxMemory("256M")->tracing("web")`: "taken",
	} {
		got := runCLI(t, cliRun{args: []string{"php", "-r",
			`try { (new Cairo\App())->` + call + `; echo "taken"; } catch (InvalidArgumentException $e) { echo $e->getMessage(); }`}})
		if got.stdout != want {
			t.Errorf("%s: %q, want %q\n%s", call, got.stdout, want, got.stderr)
		}
	}
}
