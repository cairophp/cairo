#ifndef CAIRO_PGSQL_KEPT_H
#define CAIRO_PGSQL_KEPT_H

#include <stdbool.h>

// Statements that PostgreSQL keeps prepared for a connection that asked for
// it (pgsql_kept.c).
//
// Says whether conn, a PGconn that a PDO was just made on, keeps its
// statements. On the PHP thread that made the connection, for every pgsql
// connection: one that is found again (a persistent one) goes on as it
// asked this time.
void cairo_pgsql_keep(void *conn, bool on);

#endif
