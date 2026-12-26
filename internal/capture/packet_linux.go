//go:build linux

package capture

import (
	"errors"
	"net"
	"syscall"
	"time"
)

const ethPAll = 0x0003

var ErrTimeout = errors.New("packet read timeout")

type Source struct {
	fd int
}

func htons(v uint16) uint16 {
	return (v<<8)&0xFF00 | v>>8
}

func Open(ifaceName string, readTimeout time.Duration) (*Source, error) {
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return nil, err
	}
	proto := htons(ethPAll)
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW, int(proto))
	if err != nil {
		return nil, err
	}
	sa := &syscall.SockaddrLinklayer{
		Protocol: proto,
		Ifindex:  iface.Index,
	}
	if err := syscall.Bind(fd, sa); err != nil {
		_ = syscall.Close(fd)
		return nil, err
	}
	if readTimeout > 0 {
		tv := syscall.NsecToTimeval(readTimeout.Nanoseconds())
		if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv); err != nil {
			_ = syscall.Close(fd)
			return nil, err
		}
	}
	return &Source{fd: fd}, nil
}

func (s *Source) ReadPacket(buf []byte) (int, error) {
	n, _, err := syscall.Recvfrom(s.fd, buf, 0)
	if err != nil {
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EINTR) {
			return 0, ErrTimeout
		}
		return 0, err
	}
	return n, nil
}

func (s *Source) Close() error {
	return syscall.Close(s.fd)
}
