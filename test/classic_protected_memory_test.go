package test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// With opcache.protect_memory on, the strings every thread shares (the
// empty one, those of one character) are in memory that nobody may write.
// A classic request whose CGI variables have such values is served like
// any other: laying them over the environment counted a reference in them,
// which ended the process there.
func TestClassicEnvWithProtectedMemory(t *testing.T) {
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("opcache.enable = 1\nopcache.protect_memory = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, way := range classicWays {
		t.Run(way.name, func(t *testing.T) {
			base := way.start(t, 1, "CAIRO_PHP_INI="+ini)
			for _, value := range []string{"1", "on", "1"} {
				req, err := http.NewRequest(http.MethodGet, base+"/cgi_env.php", nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("X-Classic", value)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatalf("X-Classic %q: %v", value, err)
				}
				body, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if want := `"header":"` + value + `","listed":"` + value + `"`; !strings.Contains(string(body), want) {
					t.Fatalf("X-Classic %q: %s, want %s in it", value, body, want)
				}
			}
		})
	}
}
