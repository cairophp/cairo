package test

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// phpredis keeps its connection in a PHP stream, whose reads suspend the
// fiber: a client that the tasks of a request share was read by one task
// while another had sent its command, and each got the other's reply. A
// loaded phpredis is listed with no line of the app, one fiber at a time
// on each connection: six tasks that share a client each get their own two
// answers, the thread serves other requests meanwhile, and tasks with a
// client each are inside the extension together.
//
// testdata/redis-ext stands in for phpredis, which the tests' PHP is built
// without: an extension of its name with a client on a stream.
func TestSharedPhpredisClientTakesTurnsWithNoLine(t *testing.T) {
	env := testExtension(t, "redis")
	standIn := exec.Command(cairoBin, "php", "-r", `exit(class_exists("RedisStandIn") ? 0 : 1);`)
	standIn.Env = append(os.Environ(), env...)
	if err := standIn.Run(); err != nil {
		t.Skip("the PHP of the binary under test has phpredis itself, which the stand-in cannot be loaded beside")
	}
	s := serveOnOneThread(t, "testdata/redis-ext/server.php", env...)
	const each = `[["re:a1","re:a2"],["re:b1","re:b2"],["re:c1","re:c2"],["re:d1","re:d2"],["re:e1","re:e2"],["re:f1","re:f2"]]`

	if body := s.whileWaiting(t, "/shared?addr="+linesAfter(t, 50*time.Millisecond)); body != each {
		t.Errorf("six tasks on one client: %s\n%s", body, s.logs.String())
	}

	start := time.Now()
	body, err := s.fetch("/shared?own=1&addr=" + linesAfter(t, 200*time.Millisecond))
	if err != nil {
		t.Fatalf("%v\n%s", err, s.logs.String())
	}
	if took := time.Since(start); body != each || took > time.Second {
		t.Errorf("six tasks with a client each, two answers of 0.2s: %s in %s", body, took.Round(time.Millisecond))
	}
}
