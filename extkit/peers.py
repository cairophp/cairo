"""Slow links for the extension-level kit.

  python peers.py 11311=memcached:11211 6479=redis:6379 ...

Each LISTEN=HOST:PORT is a TCP proxy that passes what the client sends at
once and holds back what the server sends by DELAY seconds (a latency, so a
reply in several pieces is not held back several times).
"""
import asyncio
import sys
import time

DELAY = 0.3


async def forward(reader, writer):
    try:
        while data := await reader.read(65536):
            writer.write(data)
            await writer.drain()
    except (ConnectionError, OSError):
        pass
    finally:
        writer.close()


async def hold_back(reader, writer):
    due = asyncio.Queue()

    async def write():
        while True:
            at, data = await due.get()
            if data is None:
                break
            await asyncio.sleep(max(0.0, at - time.monotonic()))
            try:
                writer.write(data)
                await writer.drain()
            except (ConnectionError, OSError):
                break
        writer.close()

    task = asyncio.ensure_future(write())
    try:
        while data := await reader.read(65536):
            due.put_nowait((time.monotonic() + DELAY, data))
    except (ConnectionError, OSError):
        pass
    due.put_nowait((0.0, None))
    await task


def proxy(host, port):
    async def handle(reader, writer):
        try:
            r2, w2 = await asyncio.open_connection(host, port)
        except OSError:
            writer.close()
            return
        await asyncio.gather(forward(reader, w2), hold_back(r2, writer))
    return handle


async def main():
    servers = []
    for arg in sys.argv[1:]:
        listen, _, target = arg.partition("=")
        host, _, port = target.rpartition(":")
        servers.append(await asyncio.start_server(proxy(host, int(port)), "0.0.0.0", int(listen)))
    await asyncio.gather(*(s.serve_forever() for s in servers))


asyncio.run(main())
