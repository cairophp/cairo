package main

import (
	"os"
	"syscall"
)

// restartProcess replaces this process with a new one of the same command,
// after the servers and PHP have stopped. It keeps the process id, so
// whatever started the server (a shell, systemd, a container) still has it.
// Until the new process listens, connections are refused. env (NAME=value)
// is added to the environment of the new one.
func restartProcess(env ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(exe, os.Args, append(os.Environ(), env...))
}
