// Package spec holds the server declaration that server.php builds during the
// declare phase. PHP sends it to Go as JSON. This package reads the core's
// part and keeps each extension's part as PHP sent it: only the extension
// knows what its part holds.
package spec

import (
	"encoding/json"
	"fmt"
)

// Spec is everything server.php declared.
type Spec struct {
	Threads        int `json:"threads"`
	OffloadThreads int `json:"offload_threads"`
	// MaxInFlight caps the requests each PHP request thread holds at once
	// (0: no cap). Requests over it wait in Go until one finishes.
	MaxInFlight int `json:"max_in_flight"`
	// MaxRunning: isolated mode, at most this many request threads run a
	// request at a time (0: all of them). A thread that sleeps with its
	// request gives its place to one that waits.
	MaxRunning int `json:"max_running"`
	// NewestFirstAfter: once the request that has waited longest for a PHP
	// thread (isolated mode) or for a place of MaxInFlight has waited this
	// many seconds, the newest one goes first (0: always the oldest).
	NewestFirstAfter float64 `json:"newest_first_after"`
	// MaxQueueWait: a request that has waited this many seconds there is
	// refused instead of run (0: it waits for as long as its context lasts).
	MaxQueueWait float64 `json:"max_queue_wait"`
	// MaxTotalMemory: fiber mode, requests wait once the PHP threads have
	// this many bytes together (0: never; nil: a share of what the process
	// may have).
	MaxTotalMemory *int64 `json:"max_total_memory"`
	// Isolated is App::concurrency('isolated'): each request thread runs one
	// request at a time.
	Isolated bool `json:"isolated"`
	// Classic is App::concurrency('classic'): isolated, and each request has
	// a PHP request of its own.
	Classic bool `json:"classic"`
	// ScriptsOnly: classic, and every route of every server is scripts().
	// A request thread then runs no PHP of the app around a script: an
	// extension serves each one in C, as PHP-FPM does.
	ScriptsOnly bool `json:"scripts_only"`
	// Entry: the request threads call the entry function (core.Options.Entry)
	// in place of running the server file. The app's declaration was made
	// by that function, and nothing of the server file runs before a request.
	Entry bool `json:"entry"`
	// Alone has the program's own thread (`cairo run`) answer its servers'
	// requests, as the one request thread: they share its variables.
	Alone bool `json:"alone"`
	// Extensions is what each extension declared, under its name ("http",
	// "grpc", "timing", "blocking"). An extension reads its own with Section.
	Extensions map[string]json.RawMessage `json:"extensions"`
}

// maxWait bounds the waits of the queue, in seconds: a day, far below what a
// time.Duration holds.
const maxWait = 86400

// Parse decodes a spec sent by PHP and validates the core's part of it.
func Parse(b []byte) (*Spec, error) {
	var s Spec
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("decode server spec: %w", err)
	}
	return &s, s.Validate()
}

// Validate checks the core's part of the spec before anything is served.
func (s *Spec) Validate() error {
	if s.Threads < 0 || s.OffloadThreads < 0 || s.MaxInFlight < 0 || s.MaxRunning < 0 {
		return fmt.Errorf("threads must be 'auto' or a positive number")
	}
	if s.MaxTotalMemory != nil && *s.MaxTotalMemory < 0 {
		return fmt.Errorf("max_total_memory must be 0 or more bytes")
	}
	for _, wait := range []float64{s.NewestFirstAfter, s.MaxQueueWait} {
		if !(wait >= 0 && wait <= maxWait) { // not NaN either
			return fmt.Errorf("a queue wait must be between 0 and %d seconds", maxWait)
		}
	}
	return nil
}

// Section decodes into v what the extension called name declared. When it
// declared nothing, v stays as it is.
func (s *Spec) Section(name string, v any) error {
	raw, ok := s.Extensions[name]
	if !ok {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("decode server spec: %w", err)
	}
	return nil
}
