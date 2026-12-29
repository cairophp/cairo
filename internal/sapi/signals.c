// Signals for the scripts of `cairo php` and `cairo run`: PHP's own pcntl says
// what a signal does, and Go is who receives it.
//
// A signal for the process lands on any of its threads, most often one of
// Go's, where PHP has nobody to record it for: PHP's handler passes it on
// to Go's, whose default ends the process, and the script's handler never
// runs. So for a signal that the script handles (pcntl_signal()) the system
// calls cairo_signal_handler(), which gives the signal to Go wherever it
// landed. Go's os/signal queues it, and signals.go brings it to the script's
// thread with cairo_signal_deliver():
//
//   - Under the scheduler a signal is handled inside a fiber. It is marked
//     pending, the thread is interrupted, and kicked out of a system call it
//     may be in (an interrupted sleep() returns early, as under PHP). The
//     fiber that runs, at its next safe point, or else the fiber that
//     Cairo\Internal\Signals keeps for it, hands the signal to PHP's
//     handler, and pcntl runs the script's on the way out.
//   - With no scheduler the kick itself goes to PHP's handler, as if the
//     system had chosen that thread.
//
// A kick says in its siginfo that it is one, so no signal of somebody
// else's is taken for it, nor it for a signal: each signal runs its handler
// once.
//
// pcntl is left out of a server: a handler there would take the signals that
// stop it. What forks or waits for a signal with its thread is left out of
// both: a fork copies one thread of a process that has many, Go's among
// them, and no signal arrives on its own on a thread that waits for one.

#include <errno.h>
#include <pthread.h>
#include <sched.h>
#include <signal.h>
#include <stdatomic.h>
#include <stdint.h>
#include <string.h>
#include <sys/syscall.h>
#include <time.h>
#include <unistd.h>

#include <php.h>
#include <SAPI.h>

#include "signals.h"
#include "nonblock.h"
#include "_cgo_export.h"
#include "own.h"

#define SIGNALS 64   // the signals of Linux: one bit each
#define BIT(signo) (UINT64_C(1) << ((signo) - 1))

typedef void (*handler)(int, siginfo_t *, void *);

static handler go_handlers[SIGNALS + 1];    // Go's handler of each signal
static handler php_handlers[SIGNALS + 1];   // PHP's, of each signal the script handles
static _Atomic pid_t script_thread;
static _Atomic uint64_t pending;   // signals Go received, for the script's thread to hand to PHP
static atomic_bool scheduled;      // the script's fibers handle its signals
static char kick_mark;             // a kick has its address in its siginfo
static zif_handler pcntl_signal_original;
static zend_result (*pcntl_request_end)(SHUTDOWN_FUNC_ARGS);   // pcntl's own

// A signal that was sent while the script handled it never does what it does
// without a handler, as under PHP, however late a thread takes it or Go
// brings it: the script's end and a handler that it takes off leave it
// nobody's. cairo_signal_handler() is called for such signals alone, and Go
// ends the process for one that it no longer listens for: so a signal that is
// not in `listened` any more goes no further, and Go stops listening once no
// thread is in between (end_listening()).
static _Atomic uint64_t listened;
static atomic_int handling;   // threads that give Go a signal

// A kick must find cairo_signal_handler() in its place: the signal's default,
// which PHP puts there when the script gives a signal back and when it ends,
// ends the process, and the script can have handled the signal before the
// kick for it is sent. So none is sent while kicks_held is not 0. And while
// PHP changes a handler, one that is not there does not mean that the script
// has none: a signal that Go brings then waits for the change.
static pthread_mutex_t kicks = PTHREAD_MUTEX_INITIALIZER;
static int kicks_held;   // under kicks

// PHP's handler notes signo for pcntl, with what a signal has that a thread
// sent to itself.
static void hand_to_php(int signo, void *context)
{
	siginfo_t info;
	memset(&info, 0, sizeof(info));
	info.si_signo = signo;
	info.si_code = SI_TKILL;
	info.si_pid = getpid();
	info.si_uid = getuid();
	nb_script_signals++;
	php_handlers[signo](signo, &info, context);
}

// Go's kick, on the script's thread. Where a fiber was faster and has handled
// the signal, the kick is late: the wait it ended is made again (nb_again()).
static void kicked(int signo, void *context)
{
	if (!(atomic_load(&pending) & BIT(signo)) || tsrm_get_ls_cache() == NULL) {
		return;
	}
	if (atomic_load(&scheduled)) {
		// A fiber handles the signal, and before the code after the wait runs.
		nb_script_signals++;
		zend_atomic_bool_store_ex(&EG(vm_interrupt), true);
	} else {
		atomic_fetch_and(&pending, ~BIT(signo));
		hand_to_php(signo, context);
	}
}

static bool is_kick(const siginfo_t *info)
{
	return info->si_code == SI_QUEUE && info->si_value.sival_ptr == &kick_mark;
}

static void cairo_signal_handler(int signo, siginfo_t *info, void *context)
{
	int saved = errno;
	if (is_kick(info)) {
		kicked(signo, context);
	} else {
		atomic_fetch_add(&handling, 1);
		if (atomic_load(&listened) & BIT(signo)) {
			go_handlers[signo](signo, info, context);
		}
		atomic_fetch_sub(&handling, 1);
	}
	errno = saved;
}

// Called on the script's thread before Go stops to listen for signals.
static void end_listening(uint64_t signals)
{
	atomic_fetch_and(&listened, ~signals);
	while (atomic_load(&handling) != 0) {
		sched_yield();
	}
}

// The handler the system calls for signo, or NULL when it calls none.
static handler cairo_signal_installed(int signo)
{
	struct sigaction sa;
	if (sigaction(signo, NULL, &sa) != 0 || !(sa.sa_flags & SA_SIGINFO)
		|| sa.sa_handler == SIG_DFL || sa.sa_handler == SIG_IGN) {
		return NULL;
	}
	return sa.sa_sigaction;
}

// Ends the system call that the script's thread may be in. The kick is the
// signal itself, so a call ends or goes on as the script's handler has it
// (pcntl_signal()'s $restart_syscalls). Under kicks.
static void kick(int signo)
{
	if (kicks_held != 0 || cairo_signal_installed(signo) != cairo_signal_handler) {
		return;
	}
	siginfo_t info;
	memset(&info, 0, sizeof(info));
	info.si_signo = signo;
	info.si_code = SI_QUEUE;
	info.si_pid = getpid();
	info.si_uid = getuid();
	info.si_value.sival_ptr = &kick_mark;
	syscall(SYS_rt_tgsigqueueinfo, info.si_pid, atomic_load(&script_thread), signo, &info);
}

// Takes a kick off the thread that waits there because the script's handler is
// running, which pcntl lets no signal into. Any other signal waits on.
static void drop_kick(int signo)
{
	static const struct timespec now;
	sigset_t one;
	siginfo_t info;
	sigemptyset(&one);
	sigaddset(&one, signo);
	if (sigtimedwait(&one, &info, &now) == signo && !is_kick(&info)) {
		syscall(SYS_rt_tgsigqueueinfo, getpid(), syscall(SYS_gettid), signo, &info);
	}
}

// Called on the script's thread before PHP may take the handler of signo away.
// When it returns, what was sent before has found that handler, and no kick
// comes any more: a thread that lets signals in takes those that wait for it
// or for its process first, also one that another thread was to take.
static void hold_kicks(int signo)
{
	pthread_mutex_lock(&kicks);
	kicks_held++;
	pthread_mutex_unlock(&kicks);
	sigset_t all, before;
	sigfillset(&all);
	pthread_sigmask(SIG_SETMASK, &all, &before);
	pthread_sigmask(SIG_SETMASK, &before, NULL);
	if (sigismember(&before, signo) == 1) {
		drop_kick(signo);
	}
}

int cairo_signal_deliver(int signo)
{
	if (signo < 1 || signo > SIGNALS) {
		return 0;
	}
	pthread_mutex_lock(&kicks);
	bool over = atomic_load(&script_thread) == 0;
	bool takes = over || kicks_held != 0 || cairo_signal_installed(signo) == cairo_signal_handler;
	if (takes && !over) {
		atomic_fetch_or(&pending, BIT(signo));
		cairo_vm_interrupt(0);
		kick(signo);
	}
	pthread_mutex_unlock(&kicks);
	return takes;
}

// Hands PHP what is pending, on the script's thread. No other signal comes in
// between, as none does in a handler that the system calls: PHP's handlers
// share their lists. A signal that the script handles no longer is nobody's.
static void cairo_signals_raise_pending(void)
{
	uint64_t signals = atomic_exchange(&pending, 0);
	sigset_t all, before;
	sigfillset(&all);
	for (int signo = 1; signals != 0; signo++, signals >>= 1) {
		if (!(signals & 1)) {
			continue;
		}
		if (cairo_signal_installed(signo) != cairo_signal_handler) {
			continue;
		}
		pthread_sigmask(SIG_SETMASK, &all, &before);
		hand_to_php(signo, NULL);
		pthread_sigmask(SIG_SETMASK, &before, NULL);
	}
}

// Whether the code that runs may be interrupted by a handler:
// Cairo\Internal\Signals::interruptible($file).
static bool cairo_signals_interruptible(void)
{
	zend_string *file = zend_get_executed_filename_ex();
	OWN_ARGS(args, 1);
	if (file != NULL) {
		val_set_str_shared(arg(args, 0), file);
	} else {
		ZVAL_NULL(arg(args, 0));
	}
	OWN_VAL(ret);
	return own_call("Cairo\\Internal\\Signals::interruptible", args, &ret) && Z_TYPE_P(val_of(&ret)) == IS_TRUE;
}

// The thread's interrupt, inside whatever fiber is running. Inside Cairo's
// own code the signal stays pending and Go asks again: an interrupt that
// this one asked for would come before the code has moved on.
static void cairo_signals_interrupt(int tid)
{
	(void)tid;
	if (atomic_load(&pending) != 0 && atomic_load(&scheduled) && cairo_signals_interruptible()) {
		cairo_signals_raise_pending();
	}
}

// The end of hold_kicks(). With no scheduler a kick is all that brings a
// signal, so one that came meanwhile is handed over here.
static void let_kicks(void)
{
	pthread_mutex_lock(&kicks);
	kicks_held--;
	pthread_mutex_unlock(&kicks);
	if (!atomic_load(&scheduled) && atomic_load(&pending) != 0) {
		cairo_signals_raise_pending();
	}
}

int cairo_signals_ask_again(int with_kick)
{
	uint64_t signals = atomic_load(&pending);
	if (signals == 0 || !atomic_load(&scheduled)) {
		return 0;
	}
	cairo_vm_interrupt(0);
	int signo = __builtin_ctzll(signals) + 1;
	if (with_kick) {
		pthread_mutex_lock(&kicks);
		kick(signo);
		pthread_mutex_unlock(&kicks);
	}
	return 1;
}

// Puts cairo_signal_handler() in front of the handler PHP just installed for
// signo. Returns whether Go now receives the signal for the script.
static bool cairo_signal_interpose(int signo)
{
	struct sigaction sa;
	if (go_handlers[signo] == NULL || sigaction(signo, NULL, &sa) != 0 || !(sa.sa_flags & SA_SIGINFO)
		|| sa.sa_handler == SIG_DFL || sa.sa_handler == SIG_IGN) {
		return false;
	}
	if (sa.sa_sigaction == cairo_signal_handler) {
		return true;
	}
	php_handlers[signo] = sa.sa_sigaction;
	sa.sa_sigaction = cairo_signal_handler;
	return sigaction(signo, &sa, NULL) == 0;
}

// A signal that the script gave back (SIG_DFL) is Go's again on every thread:
// PHP leaves a handler of its own there for some signals, and on a thread that
// runs PHP that one ends the process, with a program's requests in flight.
static void cairo_signal_give_back(int signo)
{
	handler php = cairo_signal_installed(signo);
	if (php == NULL || go_handlers[signo] == NULL || php == go_handlers[signo]) {
		return;
	}
	struct sigaction sa;
	memset(&sa, 0, sizeof(sa));
	sa.sa_sigaction = go_handlers[signo];
	sa.sa_flags = SA_SIGINFO | SA_ONSTACK | SA_RESTART;
	sigfillset(&sa.sa_mask);
	sigaction(signo, &sa, NULL);
}

// Under the scheduler the script's first handler starts the fiber that
// handles signals while no other fiber runs.
static void cairo_signals_start_fiber(void)
{
	if (atomic_load(&scheduled) || cairo_thread_id() < 0 || EG(active_fiber) == NULL) {
		return;
	}
	OWN_VAL(ret);
	own_call_no_args("Cairo\\Internal\\Signals::watch", &ret);
}

// PHP's own pcntl_signal(), and what Cairo does with the handler it left.
// Returns whether Go receives the signal for the script from now on.
static bool cairo_signal_install(int signo, bool handles, bool handled, INTERNAL_FUNCTION_PARAMETERS)
{
	hold_kicks(signo);
	zend_try {
		pcntl_signal_original(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	} zend_catch {
		let_kicks();
		zend_bailout();
	} zend_end_try();
	bool listens = handles && (Z_TYPE_P(return_value) == IS_TRUE ? cairo_signal_interpose(signo) : handled);
	if (!listens) {
		cairo_signal_give_back(signo);   // SIG_DFL, SIG_IGN, or no handler after all
		end_listening(BIT(signo));
		goSignalStop(signo);
	}
	let_kicks();
	return listens;
}

// pcntl_signal(), which stays PHP's: around it Go begins or ends to listen
// for the signal. The signals are the script's, whose thread is the first: one
// that answers a program's requests is replaced, and has none.
static ZEND_NAMED_FUNCTION(cairo_pcntl_signal)
{
	if (cairo_thread_id() > 0) {
		zend_throw_error(NULL, "pcntl_signal() is for the program: call it in the file that `cairo run` runs, not where a request is answered");
		return;
	}
	int signo = 0;
	bool handles = false;
	if (ZEND_NUM_ARGS() >= 2) {
		zval *signal = ZEND_CALL_ARG(execute_data, 1);
		zend_long n = Z_TYPE_P(signal) == IS_LONG || Z_TYPE_P(signal) == IS_STRING ? zval_get_long(signal) : 0;
		signo = n >= 1 && n <= SIGNALS ? (int)n : 0;
		handles = Z_TYPE_P(ZEND_CALL_ARG(execute_data, 2)) != IS_LONG;
	}
	bool handled = signo != 0 && cairo_signal_installed(signo) == cairo_signal_handler;
	if (signo != 0 && handles) {
		// Go listens before PHP's handler is there: no signal falls between the two.
		atomic_store(&script_thread, (pid_t)syscall(SYS_gettid));
		goSignalListen(signo);
		atomic_fetch_or(&listened, BIT(signo));   // not before: a late handler would hand Go what it does not take yet
		if (go_handlers[signo] == NULL) {
			// A signal the process ignored when it started: Go took it just now.
			handler go = cairo_signal_installed(signo);
			go_handlers[signo] = go != cairo_signal_handler ? go : NULL;
		}
	}
	if (signo == 0) {
		pcntl_signal_original(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	} else if (cairo_signal_install(signo, handles, handled, INTERNAL_FUNCTION_PARAM_PASSTHRU)
		&& Z_TYPE_P(return_value) == IS_TRUE) {
		cairo_signals_start_fiber();
	}   // or refused: the handler from before stays
}

// pcntl's end of a PHP request, which gives every signal of the script back.
static zend_result cairo_pcntl_request_end(SHUTDOWN_FUNC_ARGS)
{
	if ((pid_t)syscall(SYS_gettid) != atomic_load(&script_thread)) {
		return pcntl_request_end(SHUTDOWN_FUNC_ARGS_PASSTHRU);
	}
	hold_kicks(0);   // for good: the script is over
	atomic_store(&script_thread, 0);
	zend_result ended = pcntl_request_end(SHUTDOWN_FUNC_ARGS_PASSTHRU);
	end_listening(UINT64_MAX);
	goSignalsEnd();
	return ended;
}

// cairo_signals_watch(bool $on): void says whether the fiber of
// Cairo\Internal\Signals lives.
PHP_FUNCTION(cairo_signals_watch)
{
	bool on;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_BOOL(on)
	ZEND_PARSE_PARAMETERS_END();
	atomic_store(&scheduled, on);
}

// cairo_signals_raise(): void hands PHP the signals that Go received: the
// script's handlers run in the calling fiber, on the way out.
PHP_FUNCTION(cairo_signals_raise)
{
	ZEND_PARSE_PARAMETERS_NONE();
	cairo_signals_raise_pending();
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_signals_watch, 0, 0, 1)
	ZEND_ARG_INFO(0, on)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_signals_raise, 0, 0, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry cairo_signals_functions[] = {
	PHP_FE(cairo_signals_watch, arginfo_cairo_signals_watch)
	PHP_FE(cairo_signals_raise, arginfo_cairo_signals_raise)
	PHP_FE_END
};

static void cairo_signals_remove(const char *function)
{
	zend_hash_str_del(CG(function_table), function, strlen(function));
}

// Module startup: Go's handlers are still the ones installed, and no thread
// has copied the function table.
static void cairo_signals_startup(void)
{
	zend_module_entry *pcntl = zend_hash_str_find_ptr(&module_registry, ZEND_STRL("pcntl"));
	if (pcntl == NULL) {
		return;   // a PHP built without it
	}
	if (!cairo_terminal()) {
		for (const zend_function_entry *fe = pcntl->functions; fe != NULL && fe->fname != NULL; fe++) {
			cairo_signals_remove(fe->fname);
		}
		return;
	}
	static const char *const left_out[] = {
		"pcntl_fork", "pcntl_rfork", "pcntl_forkx", "pcntl_sigwaitinfo", "pcntl_sigtimedwait",
	};
	for (size_t i = 0; i < sizeof(left_out) / sizeof(left_out[0]); i++) {
		cairo_signals_remove(left_out[i]);
	}
	for (int signo = 1; signo <= SIGNALS; signo++) {
		go_handlers[signo] = cairo_signal_installed(signo);
	}
	zend_function *fn = zend_hash_str_find_ptr(CG(function_table), ZEND_STRL("pcntl_signal"));
	if (fn != NULL && fn->type == ZEND_INTERNAL_FUNCTION) {
		pcntl_signal_original = fn->internal_function.handler;
		fn->internal_function.handler = cairo_pcntl_signal;
	}
	if (pcntl->request_shutdown_func != NULL) {
		pcntl_request_end = pcntl->request_shutdown_func;
		pcntl->request_shutdown_func = cairo_pcntl_request_end;
	}
}

const cairo_extension cairo_signals = {
	.startup = cairo_signals_startup,
	.interrupt = cairo_signals_interrupt,
	.functions = cairo_signals_functions,
};
