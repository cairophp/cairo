#ifndef CAIRO_PDO_TRANSACTIONS_H
#define CAIRO_PDO_TRANSACTIONS_H

#include <php.h>

#include "extension.h"

// PDO::beginTransaction(), PDO::commit() and PDO::rollBack(), each called
// with PDO's own handler and the arguments of the call (pdo_pgsql_defaults.c
// wraps them): a transaction ends with the request that began it, and a
// rollback is not ended by the end of its request (pdo_transactions.c).
void cairo_pdo_begin(zif_handler begin, INTERNAL_FUNCTION_PARAMETERS);
void cairo_pdo_commit(zif_handler commit, INTERNAL_FUNCTION_PARAMETERS);
void cairo_pdo_rollback(zif_handler rollback, INTERNAL_FUNCTION_PARAMETERS);

// Forgets the thread's PHP functions when a PHP request ends.
// pdo_transactions.go adds it to the SAPI module.
extern const cairo_extension cairo_pdo_transactions;

#endif
