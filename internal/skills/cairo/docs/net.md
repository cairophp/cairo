# Cairo\Net

Sockets and DNS from Go's `net` package, for protocols without a PHP client.
In a fiber only the fiber waits, and the request's deadline interrupts a
blocked read, write or accept.

```php
use Cairo\Net;

$conn = Net\dial('tcp', 'redis:6379', ['timeout' => 2]);   // also tls, unix, udp
$conn->setTimeout(5)->write("PING\r\n");
$conn->readLine("\r\n");          // "+PONG\r\n"; also read(), readExactly()

$server = Net\listen('tcp', '127.0.0.1:0');               // or 'tls' with cert/key
Cairo\async(function () use ($server) {
    $peer = $server->accept();
    while (($line = $peer->readLine()) !== null) {
        $peer->write($line);
    }
});

$udp = Net\listenPacket('udp', '0.0.0.0:0');
$udp->writeTo('ping', '10.0.0.5:9999');
[$data, $from] = $udp->readFrom(timeout: 1);

$dns = new Net\Resolver('1.1.1.1:53');                     // or the system resolver
$dns->lookupMX('example.com');   // also lookupHost/IPv4/IPv6/Addr/CNAME/TXT/NS/SRV
```

`tls` dials take the options of PHP's `ssl` stream context that Go follows,
with PHP's meaning ([the table](tls.md#the-contexts-ssl-options)):
`verify_peer`, `verify_peer_name`, `allow_self_signed`, `verify_depth`,
`peer_name`, `peer_fingerprint`, `cafile`, `capath`, `local_cert`, `local_pk`,
`passphrase`, `SNI_enabled`, `SNI_server_name`, `min_proto_version`,
`max_proto_version` and `alpn_protocols`. Any other option throws. Where
neither `cafile` nor `capath` is given, php.ini's `openssl.cafile` and
`openssl.capath` are taken, as for a stream (from 0.21). A file name among
them is read as a stream's is ([the same
section](tls.md#the-contexts-ssl-options)): a relative one from the working
directory, and `local_cert` and `local_pk` from inside `open_basedir`. The
`cert` and the `key` of `listen('tls', ...)` are read by the same two rules
(from 0.21). Failures throw `Cairo\Net\NetException` with a `kind` (`dial`,
`tls`, `timeout`, `closed`, `eof`, `not_found`, ...); `TimeoutException` for
timeouts.

A read takes 16 MiB at most (`read()`, `readExactly()`, `readLine()`,
`readFrom()`), and a longer one throws. The bytes of a read are Go's memory
until PHP has them, which `memory_limit` does not count, and the length is
often one that the peer announced: read a longer message in pieces.

A read of no bytes returns `''` at once: the body of a message whose length
is 0.

A connection's own timeout (`setTimeout()`) ends a read or a write with a
`TimeoutException`, and the connection stays open. What a read had taken by
then is the next read's, so a `readLine()` that timed out in the middle of a
line can be called again. (In releases up to 0.20.0 those bytes are lost,
and a read of no bytes waits for some.) The request's deadline,
or a `Context::withTimeout()` around the call, ends it with the context's
exception and closes the connection: the answer to what was asked would
still arrive, and the next read would take it for its own. A datagram
socket and a listener stay open.

Several tasks may wait in one listener's `accept()`, one socket's
`readFrom()` or one connection's reads. They take turns, and each has its
own time limit.

`writeTo()` takes a host and a port, or the path of a `unixgram` socket, and
its timeout covers the lookup of a name. `readFrom()` on a `unixgram` socket
returns `''` as the sender of a datagram that came from a socket with no
name.
