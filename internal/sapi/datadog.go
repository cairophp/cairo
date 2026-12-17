package sapi

// Datadog's tracer in fiber and isolated mode (php/datadog.php): a trace
// for each request and its tasks, made with the tracer's own hooks where
// the extension is loaded.
func init() {
	registerPHP("datadog.php")
}
