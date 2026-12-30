#ifndef CAIRO_EXTENSION_H
#define CAIRO_EXTENSION_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

struct _zend_fiber_context;
struct _zend_function_entry;
struct _zend_string;
struct _zval_struct;

// An extension that serves a thread's requests in C, without Cairo's
// runtime PHP, as PHP's own SAPIs do (PHP-FPM's): the thread takes its next
// call before PHP starts a request for it, PHP fills the superglobals from
// what these callbacks give it, and they take the output and the headers
// (cserve.h). Every member is set, and is called on the PHP thread, for
// the PHP request of the call.
typedef struct cairo_cserver {
	// Before PHP starts the request, as PHP-FPM fills SG(request_info),
	// which PHP's startup reads: call id, its event in internal/wire's
	// format (len bytes, which stay until end). The thread's memory manager
	// is between two PHP requests: what this allocates with emalloc() is
	// freed as the request ends, with the request's own.
	void (*begin)(int64_t id, const char *event, size_t len);
	void (*serve)(void);   // runs the request and answers its call
	// The request has run its last PHP code and its memory is still there
	// (the SAPI's deactivate): PHP code runs until then, a session's save
	// handler and a stream wrapper's close after the modules shut down.
	void (*closed)(void);
	void (*end)(void);     // the PHP request has ended: forget what pointed into it
	char *(*read_cookies)(void);
	void (*register_variables)(struct _zval_struct *track_vars);   // $_SERVER
	size_t (*read_post)(char *buf, size_t len);
	size_t (*write)(const char *str, size_t len);   // what the script wrote and no buffer holds
	void (*flush)(void);
	int (*send_headers)(void *headers);   // a sapi_headers_struct (an untagged struct); a SAPI_HEADER_* result
} cairo_cserver;

// What PHP keeps once for the thread and is the running request's own (the
// last error of a call): fiber_local.c moves it at a switch between fibers
// of two requests, as it moves a registered static, and a request starts
// with none. The extension owns each state it hands out until it gets it
// back (give, drop) or frees it as the PHP request shuts down: in its
// request_shutdown, after which the requests are left with none.
//
// with_fibers is for a state that a function of PHP's is in the middle of
// while its fiber waits (session_start(), for the lock of the session): it
// does not end with its request, but with the last fiber of it, and is in
// place whenever one of them runs.
//
// holds_code is for the one state that says which functions, classes and
// global variables there are (code_state.c): it is put in place before the
// others and taken after them, because they find what is theirs in it, and
// the thread's own loop runs without it.
typedef struct cairo_request_keeps {
	bool (*empty)(void);          // the thread holds nothing of it
	void *(*take)(void);          // the thread's, which is left with none; NULL: no memory, and it was cleared
	void (*give)(void *state);    // back to the thread, in place of what it holds
	void (*drop)(void *state);    // one that no request takes back
	void (*sweep)(void);          // a request has ended, and no switch is under way: frees what drop() could not. May be NULL
	bool with_fibers;             // a state ends with the last fiber of its request
	bool holds_code;
} cairo_request_keeps;

// The C side of an extension: what the SAPI module (cairo.c) does on its
// behalf, so that the module names no extension. An extension defines one
// and its Go file adds it from init() with RegisterC. Every member may be
// NULL.
typedef struct cairo_extension {
	void (*startup)(void);      // module startup: once, before any PHP thread exists
	void (*request_end)(void);  // on a PHP thread, once one of its PHP requests has ended: its last one, or in classic mode each
	void (*request_shutdown)(void);   // on a PHP thread, as one of its PHP requests shuts down, while its memory is still there
	void (*stacks_freed)(void); // on a PHP thread, as one of its PHP requests shuts down, before the above: see below
	void (*interrupt)(int tid); // on PHP thread tid, once the engine interrupted it: see below
	void (*turn)(struct _zend_fiber_context *to);   // on a PHP thread, as its loop gives fiber `to` its turn: see below
	bool (*output)(const char *str, size_t len);   // what a server's PHP wrote and no buffer holds: true when taken
	void (*flush)(void);        // a server's PHP called flush()
	const struct _zend_function_entry *functions;   // PHP functions it adds
	const cairo_cserver *cserver;   // at most one extension has one
	const cairo_request_keeps *request_keeps;   // what each request keeps of the thread's, see above
} cairo_extension;

// What an extension keeps on the stack of a fiber for the length of a wait
// (a struct that a list of the thread leads to) is gone with that stack. A
// fiber that leaves its wait takes its struct off the list, but one that
// still waits as the PHP request shuts down never runs again, and after a
// fatal error that is every fiber that waited: the module frees their stacks
// and calls stacks_freed, where the extension forgets what was on them.
// Before anything else of the shutdown, because code runs until the request
// has ended (an object's free handler, a stream's close, a session's save
// handler) and would follow such a list into a stack that is freed:
// request_end comes after all of it, and request_shutdown after that of the
// extensions added before, which may free an object.

// turn is called where a thread's loop goes on to a fiber: as PHP's main
// context switches to one, and as a fiber that begins to wait switches
// straight to the next ready one (fibers.c), which no switch from the main
// context tells of. Before the switch, so it must not fail, and it runs no
// PHP code. Four extensions at most have one.

// Adds an extension; returns -1 when the table is full. Extensions start in
// the order they were added and must not rely on one another. Only before
// the engine boots: nothing guards the table.
int cairo_extension_add(const cairo_extension *ext);

// The allocator's freed memory, given back to the system:
// cairo_alloc_trim() and cairo_alloc_trims(), for internal/sapi/alloctrim.go.
#include "alloc_trim.h"

// How an extension gets the attention of a request thread that is running
// PHP: its Go code calls Engine.InterruptThread() with the thread's id, and
// at its next safe point (a loop back-edge or a call) that thread runs the
// interrupt of every extension, inside whatever fiber is running and with no
// exception pending. An extension tells its own interrupts from the others'
// by what it kept for the thread: tid is 0 or more and below
// CAIRO_MAX_THREADS.
#define CAIRO_MAX_THREADS 4096

// What Engine.InterruptThread() does, for C code: thread tid runs the
// interrupts at its next safe point. From any thread; a thread that runs no
// PHP is left alone.
void cairo_vm_interrupt(int tid);

// The id of the calling PHP thread, or -1 on a thread that runs no requests
// or offload jobs (the declare phase). The engine looks up what a thread
// asks for in the thread's own tables, so C passes this with every such
// call.
int cairo_thread_id(void);

// Answers call id, which the calling PHP thread took: meta is what the
// call's server makes of the answer (n bytes), body an HTTP response's body
// (bn bytes), neither longer than INT_MAX. Both are copied, and Go gets
// them without this thread running Go code (outbox.h). Returns -1 when
// one is longer or there is no memory for the copy.
int cairo_answer(int64_t id, const char *meta, size_t n, const char *body, size_t bn);

// The same with a string of PHP's as the body. A large one is not copied:
// Go reads the string itself and gives it back (lend.h). The caller keeps
// its own count of the string, and nobody writes into a string that has two.
struct _zend_string;
int cairo_answer_str(int64_t id, const char *meta, size_t n, struct _zend_string *body);

// Call id's PHP is over on the calling thread, with what ran after its
// answer. In isolated and classic mode the thread is given its next request
// only now (nothing in fiber mode). A cairo_cserver calls it once the PHP of
// a request it served has ended; a second call for the same id does nothing.
void cairo_request_over(int64_t id);

// Whether the running code is in a fiber that the scheduler runs, which a
// wait can park. Not on the thread's own stack (a classic request), and not
// in a fiber that the app made itself (new Fiber): the scheduler would
// resume it in the place of the code that did.
bool cairo_fiber_parks(void);

// Whether the fiber that runs could give way to the others of its thread
// right here, without having asked to wait: a fiber that a wait can park
// (cairo_fiber_parks()), with nothing on its stack but PHP code that PHP
// code called (giveway.c has what is in the way otherwise, and why). For
// the interrupt of an extension. On CAIRO_GIVES_WAY, *file is the file of
// the PHP code that runs, or NULL: Cairo's own files are for the caller to
// leave alone (Runtime::$files), and Waits::giveWay() in PHP is what parks
// the fiber. Two answers are for a fiber that can a few opcodes on, at the
// next place PHP is interrupted, and they differ in who may ask for that
// interrupt. CAIRO_GIVES_WAY_AFTER_CALL: an internal function has just
// returned and its frame is still the last (PHP 8.4 and newer). PHP called
// the interrupt from the opcode that made the call and goes on with it, so
// an interrupt that is asked for right here (EG(vm_interrupt)) is taken
// after the code has moved on. CAIRO_GIVES_WAY_SOON: an argument is about to
// be stored (before PHP 8.4 also: a call has returned and another follows).
// PHP goes on from this interrupt through the handler of the opcode that is
// next, and where that is code the JIT compiled, a trace that leaves at its
// first guard, PHP looks at the flag again before the opcode has run: an
// interrupt asked for from inside this one is then taken at the same opcode
// for ever. Ask from another thread, later. CAIRO_GIVES_WAY_AFTER_RETURN:
// nothing is in the way but C code that called the PHP code which runs (a
// __get(), a comparison of usort()), and the fiber can once that call has
// returned, which no interrupt tells of. An interrupt that is asked for
// right here is taken at PHP's next place for one, which may be this one
// again (as for CAIRO_GIVES_WAY_SOON): ask a bounded number of times.
enum { CAIRO_KEEPS_ON, CAIRO_GIVES_WAY, CAIRO_GIVES_WAY_SOON, CAIRO_GIVES_WAY_AFTER_CALL, CAIRO_GIVES_WAY_AFTER_RETURN };
int cairo_fiber_may_give_way(struct _zend_string **file);

// The fiber that runs keeps its turn until it waits: it is not made to give
// way before (cairo_fiber_may_give_way()). For what begins something on a
// thing that the thread's requests share and ends it in a later call, with
// nothing to tell the two apart but that no other fiber ran between them: a
// question on a persistent stream and the read of its answer.
void cairo_fiber_keeps_turn(void);

// For how long the calling PHP thread has run the fiber it is in, in
// nanoseconds: since it left its loop, or went on to that fiber from
// another that was ready with it.
int64_t cairo_fiber_ran(void);

// What Engine.EachBusyThread() tells of a thread, for C code: since when
// PHP thread tid runs the fiber it is in, in nanoseconds of CLOCK_MONOTONIC,
// and 0 while it is in its loop or is no thread. From any thread.
int64_t cairo_thread_runs_since(int tid);

// Whether the fiber that PHP thread tid runs was made to give way
// (Waits::giveWay()) and went on: it has computed for a slice before this
// turn and has not waited since. From any thread.
bool cairo_thread_went_on(int tid);

// Code that no wait can park (cairo_fiber_parks()) waits with the whole
// thread in PHP's own functions: the tick of CLOCK_MONOTONIC, in
// nanoseconds, at which the deadline of its request passes, so that a hook
// can end such a wait there. The request is the one on the thread's own
// stack, or the one whose fiber resumed the fiber that the app made, or the
// running fiber's own where PHP lets it switch to no other (its collector
// runs a destructor, before PHP 8.4). 0 when there is none, or it has no
// deadline.
int64_t cairo_stack_deadline(void);

// Gives the request that runs outside any fiber its deadline, a tick of
// CLOCK_MONOTONIC in nanoseconds (0: none), for a request served in C: the
// hooks end its waits there, and the hard stop stops it there. Reset as
// the PHP request ends.
void cairo_stack_set_deadline(int64_t tick);

// Whether the calling thread has come to its loop, in this PHP request or an
// earlier one: the app's requests and jobs run on it from then on. What is
// settled once for the rest of a thread's life (how its requests are served,
// that a reload started it, that they share the thread) is settled before,
// by Cairo's PHP code and as server.php runs, and the PHP functions that
// settle it change nothing afterwards: a request changes nothing for the
// thread's next ones with them.
bool cairo_loop_reached(void);

// The directory of Cairo's own PHP files, the core's and the extensions'
// (RegisterPHP), with no slash at its end.
const char *cairo_runtime_files_dir(void);

// The one index that Cairo has among PHP's reserved pointers, which PHP has
// six of for the whole process and every tracer and profiler wants one of
// (fiber_data.h). The core uses it on fiber contexts; an extension may use
// it on what the core keeps nothing for: a function's reserved pointers
// (internal_function.reserved[]), which only one extension can, so name
// the user here. Set before any extension starts, never below 0.
int cairo_reserved_pointer(void);

// Whether the PHP request of the calling thread is the request's own, and
// ends with it (classic mode): what PHP keeps for a PHP request is then
// that request's, as under PHP-FPM. Everywhere else the PHP request is the
// thread's, and serves requests for as long as the thread lives.
bool cairo_request_is_php(void);
// This is PHP's command line (`cairo php`), and not a server or a program.
bool cairo_command_line(void);
// The code that runs is a program's (`cairo run`): its file, a task of it or
// what runs as it ends, and no request that its thread answers beside it.
bool cairo_program_runs(void);
// Either of a script or a program (`cairo run`), whose PHP goes by "cli".
bool cairo_terminal(void);

// From here on no object of the thread is told that it goes: a fatal error
// ended the code that an extension now drops the variables of, and PHP runs
// no destructor after one. Until cairo_objects_speak(), with no code of
// another request run in between.
void cairo_objects_silence(void);
void cairo_objects_speak(void);

// The task whose code runs on the calling PHP thread, a request's own or one
// that it started, by a number that the thread gives no other task, and the
// request it runs for (0: none). 0 for code of no task: server.php, a job of
// offload(), PHP between the fibers.
uint64_t cairo_running_task(int64_t *request);

// Runs change() with every state of the running request (cairo_request_keeps)
// taken out of PHP's globals, and puts them back after: for the state that
// holds the code, which goes in under the others.
void cairo_local_states_around(void (*change)(void *arg), void *arg);

// Whether the running request has other tasks than the one that runs.
bool cairo_request_has_tasks(void);

// Whether every request of the calling thread has the one value of the
// static property in slot: not one that is each request's own
// (Cairo\RequestLocal).
bool cairo_static_is_shared(const struct _zval_struct *slot);

// Whether the calling thread has worlds: a Cairo\World was made on it, and
// the statics of the app's classes have a value in each.
bool cairo_worlds_on(void);

// Throws Cairo\Context\DeadlineExceeded, as the hard stop at the deadline
// does.
void cairo_throw_deadline(void);

// Whether exit() ended what the running fiber ran last under cairo_guard()
// (guard.h): it returned null then, as a handler that returned nothing.
bool cairo_guard_exited(void);

// Whether the calling code is what is left of a request that was stopped at
// its deadline: its stack is being unwound, as exit() does it. Such code
// gets the time again that the request had to end by itself (cairo.c), so
// what the functions on that stack deferred can run, one function after the
// other (defer.c).
bool cairo_unwinding(void);

// Whether a fiber of the calling thread is in a wait on sockets
// (sockets.c). What closes a descriptor then asks Waits::closing() in PHP,
// which ends the wait on it and lets that fiber leave its call first.
int cairo_sockets_waited(void);

// Whether a fiber of the calling thread waits on descriptor fd: a second
// wait on it is refused, since one fiber waits on a descriptor at a time.
int cairo_socket_armed(int fd);

// For the SAPI module.
int cairo_extensions_startup(void);   // SUCCESS or FAILURE
void cairo_extensions_request_end(void);
void cairo_extensions_request_shutdown(void);
void cairo_extensions_stacks_freed(void);
void cairo_extensions_interrupt(int tid);
void cairo_extensions_turn(struct _zend_fiber_context *to);
bool cairo_extensions_output(const char *str, size_t len);   // false: no extension took it
void cairo_extensions_flush(void);
// The extensions' request states, up to max of them, in out; their number.
int cairo_extensions_request_keeps(const cairo_request_keeps **out, int max);
const cairo_cserver *cairo_extensions_cserver(void);

#endif
