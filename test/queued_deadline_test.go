package test

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// A request whose deadline passes while it waits for its thread is a 504,
// also when the thread comes to it at that very moment: the thread's empty
// answer to it was read as PHP's, and the client got a 500.
func TestADeadlineThatPassesInTheQueueIsAGatewayTimeout(t *testing.T) {
	s := serveOnOneThread(t, "testdata/queued-deadline/server.php")
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 32}, Timeout: 20 * time.Second}
	defer client.CloseIdleConnections()
	var mu sync.Mutex
	answers := map[string]int{}
	end := time.Now().Add(3 * time.Second)
	var wg sync.WaitGroup
	for i := range 24 {
		path := "/fast"
		if i%4 == 0 {
			path = "/spin"
		}
		wg.Go(func() {
			for time.Now().Before(end) {
				resp, err := client.Get("http://" + s.addr + path)
				if err != nil {
					t.Error(err)
					return
				}
				body, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				mu.Lock()
				answers[resp.Status+" "+strings.ToLower(strings.TrimSpace(string(body)))]++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	for answer := range answers {
		if answer != "200 OK fast" && answer != "200 OK spun" && answer != "504 Gateway Timeout gateway timeout" {
			t.Errorf("answers: %v\n%s", answers, s.logs.String())
			break
		}
	}
	if answers["504 Gateway Timeout gateway timeout"] == 0 {
		t.Errorf("no deadline passed in the queue: %v", answers)
	}
}
