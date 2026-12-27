package test

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

// serverName asks url with the Host header host and returns what PHP has
// as $_SERVER['SERVER_NAME'] and $_SERVER['HTTP_HOST'] there.
func serverName(t *testing.T, url, host string) (name, sent string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var got struct{ Name, Host string }
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("status %d: %s: %v", resp.StatusCode, body, err)
	}
	return got.Name, got.Host
}

// SERVER_NAME is the Host header without its port. The colons of an IPv6
// address are no port's: it keeps its brackets, as the header has it.
func TestServerNameOfAnIPv6Host(t *testing.T) {
	hosts := map[string]string{
		"example.com":        "example.com",
		"example.com:8080":   "example.com",
		"[2001:db8::1]":      "[2001:db8::1]",
		"[2001:db8::1]:8080": "[2001:db8::1]",
		"[::1]:80":           "[::1]",
		"127.0.0.1:8080":     "127.0.0.1",
	}
	check := func(t *testing.T, url string) {
		t.Helper()
		for host, want := range hosts {
			if name, sent := serverName(t, url, host); name != want || sent != host {
				t.Errorf("Host %q: SERVER_NAME is %q and HTTP_HOST %q, want %q and the header", host, name, sent, want)
			}
		}
	}
	eachClassic(t, 1, func(t *testing.T, base string) { check(t, base+"/host.php") })
	t.Run("isolated", func(t *testing.T) {
		s := serveOnOneThread(t, "../examples/isolated/server.php")
		check(t, "http://"+s.addr+"/host")
	})
}
