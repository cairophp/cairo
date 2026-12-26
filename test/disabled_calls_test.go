package test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// warnedOf returns what a server's log says of disable_functions: each
// function that it names and Cairo's own PHP code calls, with who calls it.
func warnedOf(t *testing.T, logs string) map[string]string {
	t.Helper()
	warned := map[string]string{}
	line := regexp.MustCompile(`(?m)^.*level=WARN msg="disable_functions names a function that Cairo's own PHP code calls.* function=(\S+) "called by"=(.+)$`)
	for _, m := range line.FindAllStringSubmatch(logs, -1) {
		by := m[2]
		if strings.HasPrefix(by, `"`) {
			var err error
			if by, err = strconv.Unquote(by); err != nil {
				t.Fatalf("%s: %v", m[0], err)
			}
		}
		warned[m[1]] = by
	}
	return warned
}

// PHP takes a function that disable_functions names away before any PHP code
// runs, Cairo's own included. A server says at its start which of them its
// own PHP code calls, and who calls each: PHP's error comes only with the
// request that first reaches such a line.
func TestAServerNamesTheDisabledFunctionsItsOwnPHPCalls(t *testing.T) {
	ini := func(t *testing.T, disabled string) string {
		t.Helper()
		file := filepath.Join(t.TempDir(), "php.ini")
		if err := os.WriteFile(file, []byte("disable_functions = "+disabled+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return file
	}
	const app = "testdata/disable-functions/server.php"
	strval := `Cairo\Grpc\Client, Cairo\Http\Request, Cairo\Http\Stream, Cairo\Http\Topic`

	t.Run("php.ini", func(t *testing.T) {
		// PHP takes a name as it is written: Json_Encode disables nothing.
		s := serveIn(t, "", freeAddr(), []string{app, "--php-ini", ini(t, "exec, strval,Json_Encode move_uploaded_file")})
		if count, err := s.fetch("/count"); err != nil || count != "1" {
			t.Fatalf("the server's first request: %q, %v\n%s", count, err, s.logs.String())
		}
		want := map[string]string{"strval": strval, "move_uploaded_file": `Cairo\Http\UploadedFile`}
		if got := warnedOf(t, s.logs.String()); !reflect.DeepEqual(got, want) {
			t.Errorf("the server named %q, want %q\n%s", got, want, s.logs.String())
		}
	})

	t.Run("cairo.yml", func(t *testing.T) {
		dir := t.TempDir()
		files := map[string]string{
			"server.php": "<?php\n$app = new Cairo\\App();\n$app->http(getenv('CAIRO_HTTP'))->get('/', fn () => Cairo\\Http\\Response::text('served'));\nreturn $app;\n",
			"cairo.yml":  "cairo: \"0.20\"\nini:\n  disable_functions: \"system,strval\"\n",
		}
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		s := serveIn(t, dir, freeAddr(), []string{"server.php"})
		if got, err := s.fetch("/"); err != nil || got != "served" {
			t.Fatalf("the server's first request: %q, %v\n%s", got, err, s.logs.String())
		}
		if got, want := warnedOf(t, s.logs.String()), map[string]string{"strval": strval}; !reflect.DeepEqual(got, want) {
			t.Errorf("the server named %q, want %q\n%s", got, want, s.logs.String())
		}
	})

	t.Run("none of the list that hardening has", func(t *testing.T) {
		s := hardenedApp(t, "fibers")
		if got := warnedOf(t, s.logs.String()); len(got) != 0 || strings.Contains(s.logs.String(), "disable_functions") {
			t.Errorf("the server named %q, want nothing said of the setting\n%s", got, s.logs.String())
		}
	})

	t.Run("before a start that fails for one", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, cairoBin, "serve", app, "--threads", "1", "--offload-threads", "1", "--php-ini", ini(t, "json_decode"))
		cmd.Env = append(os.Environ(), "CAIRO_HTTP="+freeAddr(), "TMPDIR="+t.TempDir())
		out, err := cmd.CombinedOutput()
		logs := string(out)
		if err == nil || ctx.Err() != nil {
			t.Fatalf("a server without json_decode(): %v, want a start that fails\n%s", err, logs)
		}
		said, failed := strings.Index(logs, "function=json_decode"), strings.Index(logs, "PHP Fatal error")
		if got := warnedOf(t, logs); len(got) != 1 || got["json_decode"] == "" || failed < 0 || said > failed {
			t.Errorf("the server named %q, want json_decode() and who calls it before PHP's error\n%s", got, logs)
		}
	})

	t.Run("not PHP's command line", func(t *testing.T) {
		got := runCLI(t, cliRun{args: []string{"php", "-c", ini(t, "strval"), "-r", `echo strlen("ab");`}})
		if got.status != 0 || got.stdout != "2" || got.stderr != "" {
			t.Errorf("status %d, stdout %q, stderr %q; want the script's output and nothing else", got.status, got.stdout, got.stderr)
		}
	})
}
