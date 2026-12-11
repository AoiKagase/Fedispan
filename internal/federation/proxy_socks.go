package federation

import (
	"io"
	"net"
	"net/netip"
	"strconv"
)

func (p *proxyTransport) socksConnect(conn net.Conn, target string) error {
	failure := func() error { return &ProxyError{Category: "negotiation"} }
	method := byte(0)
	if p.config.Username != "" {
		method = 2
	}
	if _, err := conn.Write([]byte{5, 1, method}); err != nil {
		return failure()
	}
	var reply [2]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return failure()
	}
	if reply[0] != 5 || reply[1] != method {
		return &ProxyError{Category: "authentication"}
	}
	if method == 2 {
		auth := []byte{1, byte(len(p.config.Username))}
		auth = append(auth, p.config.Username...)
		auth = append(auth, byte(len(p.config.Password)))
		auth = append(auth, p.config.Password...)
		if _, err := conn.Write(auth); err != nil {
			return failure()
		}
		if _, err := io.ReadFull(conn, reply[:]); err != nil {
			return failure()
		}
		if reply[0] != 1 || reply[1] != 0 {
			return &ProxyError{Category: "authentication"}
		}
	}
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		return failure()
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return failure()
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return failure()
	}
	request := []byte{5, 1, 0}
	if ip.Is4() {
		request = append(request, 1)
	} else {
		request = append(request, 4)
	}
	request = append(request, ip.AsSlice()...)
	request = append(request, byte(n>>8), byte(n))
	if _, err := conn.Write(request); err != nil {
		return failure()
	}
	var prefix [4]byte
	if _, err := io.ReadFull(conn, prefix[:]); err != nil {
		return &ProxyError{Category: "connect_response"}
	}
	if prefix[0] != 5 || prefix[2] != 0 {
		return failure()
	}
	if prefix[1] != 0 {
		if prefix[1] >= 3 && prefix[1] <= 6 {
			return ErrDestinationUnavailable
		}
		return &ProxyError{Category: "connect_response"}
	}
	var length int
	switch prefix[3] {
	case 1:
		length = 4
	case 4:
		length = 16
	case 3:
		var b [1]byte
		if _, err := io.ReadFull(conn, b[:]); err != nil || b[0] == 0 {
			return failure()
		}
		length = int(b[0])
	default:
		return failure()
	}
	if _, err := io.CopyN(io.Discard, conn, int64(length+2)); err != nil {
		return failure()
	}
	return nil
}
