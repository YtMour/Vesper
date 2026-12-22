//go:build linux

package rootd

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
	"google.golang.org/grpc/peer"
)

// PeerUID extracts the kernel-provided peer uid/gid from the UDS connection
// (SO_PEERCRED). The identity comes from the kernel, never from the wire.
func PeerUID(p *peer.Peer) (string, error) {
	uc, ok := peerFromConn(p)
	if !ok {
		return "", fmt.Errorf("rootd: no ucred available")
	}
	return fmt.Sprintf("%d:%d", uc.Uid, uc.Gid), nil
}

func peerFromConn(p peer.Peer) (*unix.Ucred, bool) {
	nc, ok := p.Conn.(*net.UnixConn)
	if !ok {
		return nil, false
	}
	raw, err := nc.SyscallConn()
	if err != nil {
		return nil, false
	}
	var uc unix.Ucred
	var connErr error
	raw.Control(func(fd uintptr) {
		uc, connErr = unix.GetUcred(int(fd))
	})
	if connErr != nil {
		return nil, false
	}
	return &uc, true
}

// CurrentUID is the uid:gid of the running rootd (root = 0:0).
func CurrentUID() string {
	return fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
}
