package sapi

// A PDO transaction ends with the request that began it, and a rollback is
// not ended by the end of its request (pdo_transactions.c, which
// pdo_pgsql_defaults.c puts in front of PDO's beginTransaction() and
// rollBack(); php/transactions.php).
func init() {
	registerPHP("transactions.php", `Cairo\Internal\Transactions`)
}
