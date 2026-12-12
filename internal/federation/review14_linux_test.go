package federation

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestReview14TCPFallback(t *testing.T) {
	blocked, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer blocked.Close()
	raw, err := blocked.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var listenErr error
	if err = raw.Control(func(fd uintptr) { listenErr = syscall.Listen(int(fd), 0) }); err != nil || listenErr != nil {
		t.Fatal(err, listenErr)
	}
	first, err := net.DialTimeout("tcp4", blocked.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	ready, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ready.Close()
	ips := []netip.Addr{netip.AddrFrom16([16]byte{0x30, 0, 0, 1}), netip.AddrFrom16([16]byte{0x30, 0, 0, 2})}
	start := time.Now()
	calls := 0
	c, err := dialDirect(t.Context(), "tcp", "peer.example:443", func(context.Context, string, string) ([]netip.Addr, error) { return ips, nil }, func(ctx context.Context, _, addr string) (net.Conn, error) {
		if addr != net.JoinHostPort(ips[calls].String(), "443") {
			t.Fatal("wrong address order")
		}
		calls++
		dest := ready.Addr()
		if calls == 1 {
			dest = blocked.Addr()
		}
		conn, e := new(net.Dialer).DialContext(ctx, "tcp4", dest.String())
		if calls == 1 && !errors.Is(e, os.ErrDeadlineExceeded) && !errors.Is(e, context.DeadlineExceeded) {
			if conn != nil {
				conn.Close()
			}
			t.Fatal("first TCP attempt did not time out")
		}
		return conn, e
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	elapsed := time.Since(start)
	if calls != 2 || elapsed < 2*time.Second || elapsed >= 5*time.Second {
		t.Fatal(calls, elapsed)
	}
	t.Log("TCP elapsed", elapsed)
}
