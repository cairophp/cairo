#ifndef CAIRO_PDO_PERSISTENT_H
#define CAIRO_PDO_PERSISTENT_H

#include <php.h>

#include "extension.h"

// Makes a PDO with make, PDO's own constructor or PDO::connect(), called
// with the arguments of the call: a persistent connection only while no
// other PDO holds or connects it, and otherwise one of its own
// (pdo_persistent.c).
void cairo_pdo_open(zif_handler make, INTERNAL_FUNCTION_PARAMETERS);

// Forgets the connects under way when a PHP request ends. pdo.go adds it to
// the SAPI module.
extern const cairo_extension cairo_pdo_persistent;

#endif
