package probe

// A message whose padding is not cleared, for test/msghdr_test.go: a library
// that sets the fields of its struct msghdr one by one leaves the padding of
// musl's as it was, and libc's functions, which the binary's stand in front
// of, take care of that.

/*
#define _GNU_SOURCE
#include <errno.h>
#include <string.h>
#include <sys/socket.h>
#include <unistd.h>

// Sends a byte and a descriptor over a socket pair and receives them, with
// every byte of the structs set before their fields are. 0, or the errno.
static int cairo_unset_padding(void)
{
	int pair[2], failed = 0;
	if (socketpair(AF_UNIX, SOCK_STREAM, 0, pair) != 0) {
		return errno;
	}
	union { struct cmsghdr header; char bytes[CMSG_SPACE(sizeof(int))]; } out, in;
	char byte = 'x', got = 0;
	struct iovec iov = {&byte, 1}, into = {&got, 1};
	struct msghdr m;
	memset(&m, 0xff, sizeof(m));
	memset(&out, 0xff, sizeof(out));
	m.msg_name = NULL;
	m.msg_namelen = 0;
	m.msg_iov = &iov;
	m.msg_iovlen = 1;
	m.msg_control = &out;
	m.msg_controllen = sizeof(out);
	m.msg_flags = 0;
	struct cmsghdr *c = CMSG_FIRSTHDR(&m);
	c->cmsg_level = SOL_SOCKET;
	c->cmsg_type = SCM_RIGHTS;
	c->cmsg_len = CMSG_LEN(sizeof(int));
	memcpy(CMSG_DATA(c), &pair[0], sizeof(int));
	if (sendmsg(pair[0], &m, 0) != 1) {
		failed = errno;
	}
	if (failed == 0) {
		memset(&m, 0xff, sizeof(m));
		m.msg_name = NULL;
		m.msg_namelen = 0;
		m.msg_iov = &into;
		m.msg_iovlen = 1;
		m.msg_control = &in;
		m.msg_controllen = sizeof(in);
		m.msg_flags = 0;
		if (recvmsg(pair[1], &m, 0) != 1) {
			failed = errno;
		} else if (got != byte || (c = CMSG_FIRSTHDR(&m)) == NULL || c->cmsg_type != SCM_RIGHTS) {
			failed = EBADMSG;
		} else {
			int fd;
			memcpy(&fd, CMSG_DATA(c), sizeof(fd));
			close(fd);
		}
	}
	close(pair[0]);
	close(pair[1]);
	return failed;
}
*/
import "C"

import (
	"syscall"

	"github.com/cairophp/cairo"
)

func init() {
	cairo.QuickFunc("probe.unset_padding", func(struct{}) (string, error) {
		if e := C.cairo_unset_padding(); e != 0 {
			return syscall.Errno(e).Error(), nil
		}
		return "sent and received", nil
	})
}
