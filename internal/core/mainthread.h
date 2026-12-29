#ifndef CAIRO_MAINTHREAD_H
#define CAIRO_MAINTHREAD_H

#include <stdbool.h>

#include <php.h>

// The PHP functions of a program's thread and of its code (maincode.h), once
// as PHP starts.
int cairo_main_startup(void);

// The process runs a program (`cairo run`): before cairo_boot_start(). Its
// thread has what a script has: the arguments, STDIN, pcntl, the name "cli".
void cairo_program_set(int argc, char **argv, char *binary);
char *cairo_program_binary(void);   // PHP_BINARY
// How many arguments the program has, 0 where the process runs none.
int cairo_program(char ***argv);
// The process is a script's or a program's, which PHP code knows as "cli".
bool cairo_terminal(void);
// This is PHP's command line (`cairo php`) and not a program or a server.
bool cairo_command_line(void);
// This thread is the program's.
bool cairo_main_runs(void);

// The program's file begins in the fiber that runs, or it has ended, however
// it did.
void cairo_main_file(bool begins);

// The runtime file has ended on this thread. Where the program's thread also
// answers the requests, those in flight are answered now.
void cairo_main_ended(void);

// Runs the program's file: in cli.c, with what a script's file has.
PHP_FUNCTION(cairo_main_script);

#endif
