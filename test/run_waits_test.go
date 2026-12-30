package test

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// What a script waits for with PHP's own functions, beside a task that
// ticks: the wait is the fiber's, and the task goes on.

func TestRunWaitsForChildren(t *testing.T) {
	want := `waitpid: [true,3]
waitpid with its usage: [true,4,true]
wait: [true,5]
a child that stops and goes on: [true,6]
a timeout leaves the child: ["timeout",true,7]
ten tasks: 10
[0,true]
[-1,"No child processes"]
`
	p := runProgram(t, "", []string{"testdata/run/waits/children.php"})
	status := p.end()
	if strings.HasSuffix(p.out.String(), "[true,8]\n") { // PHP 8.4 has pcntl_waitid()
		want += "[true,8]\n"
	}
	p.ended(status, 0, want)
}

func TestRunOpensNamedPipes(t *testing.T) {
	p := runProgram(t, "", []string{"testdata/run/waits/pipes.php"})
	p.ended(p.end(), 0, `read, the writer comes later: "hi\n"
read, the writer waits already: "hi\n"
the open is over before a byte came: [true,"late\n"]
write, the reader comes later: [5,"hello"]
SplFileObject: "line\n"
two tasks, a side each: "from a task"
a timeout, r: Cairo\Context\DeadlineExceeded
a timeout, w: Cairo\Context\DeadlineExceeded
["z",false,false]
`)
}

func TestRunCopiesStreams(t *testing.T) {
	p := runProgram(t, "", []string{"testdata/run/waits/copies.php"})
	p.ended(p.end(), 0, `copy() of a download: [true,"abc"]
a socket to a file: [true,true]
a child to a file: [4,"a\nb\n"]
a file to a slow child: [3000000,3000000]
a file to a slow socket: [3000000,3000000]
a child to a slow child: [3000000,3000000]
`)
}

func TestRunReadsStandardInput(t *testing.T) {
	const line = `"one, two\n"`
	ways := map[string]string{
		"fgets": line, "fread": line, "fgetc": `"o"`, "fscanf": `["one,"]`, "fgetcsv": `["one"," two"]`,
		"stream_get_line": `"one, two"`, "stream_get_contents": line, "file_get_contents": line,
		"file": "[" + line + "]", "SplFileObject": line, "current": line, "hash_file": `"7fc0b631"`,
	}
	for from, open := range map[string]func(*testing.T) (io.WriteCloser, *os.File){"a pipe": openPipe, "a terminal": openTerminal} {
		for way, want := range ways {
			t.Run(from+"/"+way, func(t *testing.T) {
				t.Parallel()
				typed, input := open(t)
				cmd := exec.Command(cairoBin, "run", "testdata/run/waits/input.php", way)
				var logs strings.Builder
				cmd.Stdin, cmd.Stderr = input, &logs
				stdout, err := cmd.StdoutPipe()
				if err == nil {
					err = cmd.Start()
				}
				if err != nil {
					t.Fatal(err)
				}
				_ = input.Close()
				// A read that holds every task leaves none to speak: the program is killed.
				giveUp := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
				defer giveUp.Stop()
				out := bufio.NewReader(stdout)
				spoke, _ := out.ReadString('\n')
				_, _ = io.WriteString(typed, "one, two\n")
				_ = typed.Close()
				rest, _ := io.ReadAll(out)
				if err := cmd.Wait(); err != nil || spoke != "the others run\n" || string(rest) != want+"\n" {
					t.Fatalf("%v, %q then %q, want %q\n%s", err, spoke, rest, want, logs.String())
				}
			})
		}
	}
}

func openPipe(t *testing.T) (io.WriteCloser, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	return w, r
}

// terminal is the side of a terminal that a person types at; its Close is
// the end of the input (Ctrl-D).
type terminal struct{ *os.File }

func (t terminal) Close() error {
	_, err := t.Write([]byte{4})
	return err
}

func openTerminal(t *testing.T) (io.WriteCloser, *os.File) {
	t.Helper()
	typed, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no terminals here: %v", err)
	}
	t.Cleanup(func() { _ = typed.Close() })
	number, err := unix.IoctlGetInt(int(typed.Fd()), unix.TIOCGPTN)
	if err == nil {
		err = unix.IoctlSetPointerInt(int(typed.Fd()), unix.TIOCSPTLCK, 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	input, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return terminal{typed}, input
}
