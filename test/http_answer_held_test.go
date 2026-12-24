package test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// heldAnswerApp answers with three cookies whose list the headers hold by
// reference. The first is an object, and what turns it into a string writes
// that same list: it adds values until PHP has moved the list and then makes
// lists of the size it had ("more"), it replaces a value ("changed"), or it
// removes one ("fewer").
const heldAnswerApp = `<?php
use Cairo\Http\Request;
use Cairo\Http\Response;

final class Writes
{
    /** @var list<mixed> */
    private array $list;

    /** @var list<list<string>> */
    private array $kept = [];

    /** @param list<mixed> $list */
    public function __construct(array &$list, private string $how)
    {
        $this->list = &$list;
    }

    public function __toString(): string
    {
        if ($this->how === 'changed') {
            $this->list[1] = 'changed=1';
        } elseif ($this->how === 'fewer') {
            unset($this->list[2]);
        } else {
            for ($i = 0; $i < 64; $i++) {
                $this->list[] = "later$i=1";
            }
            for ($i = 0; $i < 4; $i++) {
                $this->kept[] = [$this->how, 'other=2', 'other=3'];
            }
        }
        return 'first=1';
    }
}

$app = new Cairo\App();
$http = $app->http(getenv('CAIRO_HTTP'));
$http->get('/{how}', function (Request $req): Response {
    $cookies = [];
    $cookies = [new Writes($cookies, $req->param('how')), 'second=2', 'third=3'];
    return new Response(200, ['Set-Cookie' => &$cookies], "ok\n");
});
return $app;
`

// An answer has the values that a header's list had when Cairo began to
// write it for Go. A value that is an object is turned into a string by code
// of the app, and what that code writes into the same list meanwhile is not
// the answer's: the list that is being written stays where it is.
func TestAnAnswersHeadersAreThoseItBeganWith(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.php"), []byte(heldAnswerApp), 0o644); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr()
	startIn(t, dir, addr, nil, "server.php", "--threads", "1")
	const want = "first=1, second=2, third=3"
	for _, how := range []string{"more", "changed", "fewer"} {
		// Twice: the second answer is written in memory that the first one left.
		for range 2 {
			resp, err := http.Get("http://" + addr + "/" + how)
			if err != nil {
				t.Fatalf("%s: %v", how, err)
			}
			resp.Body.Close()
			if got := strings.Join(resp.Header.Values("Set-Cookie"), ", "); resp.StatusCode != http.StatusOK || got != want {
				t.Errorf("%s: %d with the cookies %q, want %q", how, resp.StatusCode, got, want)
			}
		}
	}
}
