#ifndef CAIRO_CHANNEL_H
#define CAIRO_CHANNEL_H

// Cairo\Channel in C (channel.c): the values of a channel, the fibers that
// wait to receive from it and to send to it, and send() and recv()
// themselves, as the methods of Cairo\Internal\ChannelCore, which
// Cairo\Channel (channel.php) extends. A channel is used by the fibers of
// one PHP thread: nothing here is shared between threads.
//
// What is policy stays in PHP: select(), which waits on several channels
// with a timeout and registers its Cairo\Internal\Waiter with each of them
// here (addReceiver(), addSender(), remove()), a context's done() channel,
// and foreach. A fiber of a request that has to wait in send() or recv()
// parks from C under its context (cairo_park_fiber()); every other wait is
// select()'s, which C calls.

// At module startup: declares Cairo\Internal\ChannelCore.
void cairo_channel_startup(void);

// At request shutdown: frees the wait node that the thread kept for its
// next wait. A wait after that keeps one again, which the next call frees.
void cairo_channel_shutdown(void);

#endif
