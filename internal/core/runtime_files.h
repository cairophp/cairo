#ifndef CAIRO_RUNTIME_FILES_H
#define CAIRO_RUNTIME_FILES_H

// Cairo's own PHP files, which the engine writes into one directory as it
// starts (phpfiles.go). Every PHP thread of a server runs the first of
// them, the runtime file, which loads the others.

// Runs the runtime file in the PHP request that the calling thread has
// started, without making the file's directory the thread's working
// directory. Returns 0 when it ended well, and another number otherwise.
int cairo_runtime_run(const char *file);

#endif
