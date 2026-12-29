#ifndef CAIRO_RUNTIME_FILES_H
#define CAIRO_RUNTIME_FILES_H

#include <stdbool.h>

// Cairo's own PHP files, which the engine writes into one directory as it
// starts (phpfiles.go). Every PHP thread of a server runs the first of
// them, the runtime file, which loads the others.

// Says where the files are: dir, by its real path, as PHP names a file it
// loaded from there. Once, before PHP starts. False for a path that is too
// long to keep.
bool cairo_runtime_dir(const char *dir);

// Whether the PHP code that runs right now is in one of the files.
bool cairo_runtime_runs(void);

// At module startup: from now on PHP loads the files of that directory
// whatever open_basedir says, and every other file as before.
void cairo_runtime_files_startup(void);

// Runs the runtime file in the PHP request that the calling thread has
// started, without making the file's directory the thread's working
// directory. Returns 0 when it ended well, and another number otherwise.
int cairo_runtime_run(const char *file);

#endif
