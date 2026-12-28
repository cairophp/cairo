package test

import (
	"encoding/json"
	"testing"
)

type numbersReport struct {
	Received int `json:"received"`
	Timeouts int `json:"timeouts"`
}

// receiveNumbers has the method receive count numbers on each of as many
// streams at once.
func receiveNumbers(t *testing.T, path string) (report numbersReport) {
	t.Helper()
	s := serveOnOneThread(t, "testdata/recv-timeout/server.php", "NUMBERS_GRPC="+freeAddr())
	body, err := s.fetch(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return report
}

// A recv() that its time limit ended took nothing: a message that arrived
// in that very moment was gone, and the method went on without a word.
func TestATimeoutOnAStreamTakesNoMessage(t *testing.T) {
	report := receiveNumbers(t, "/Impatient?streams=16&count=2000&burst=1")
	if report.Received != 32000 || report.Timeouts < 100 {
		t.Errorf("%d of 32000 messages were received, with %d timeouts", report.Received, report.Timeouts)
	}
}

// Two tasks that receive from one stream get every message between them:
// what Go had read ahead for the one was dropped when the other's came.
func TestTasksShareAStreamsMessages(t *testing.T) {
	if report := receiveNumbers(t, "/Shared?streams=16&count=500&burst=5"); report.Received != 8000 {
		t.Errorf("%d of 8000 messages were received", report.Received)
	}
}
