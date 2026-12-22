//go:build linux

package rootd

import (
	"context"
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
)

// ucredAuthInfo carries the kernel peer identity (SO_PEERCRED) of one UDS
// connection into peer.Peer.AuthInfo.
type ucredAuthInfo struct {
	credentials.CommonAuthInfo
	Uid int
	Gid int
}

// AuthType implements credentials.AuthInfo.
func (ucredAuthInfo) AuthType() string { return "vesper-ucred" }

// ucredCreds is rootd's server-side transport credentials: the plain UDS
// transport of credentials/insecure plus a ServerHandshake that extracts the
// kernel peer identity. ServerHandshake receives the accepted net.Conn — the
// public hook that ties an RPC context back to SO_PEERCRED (grpc's peer.Peer
// no longer carries Conn). The identity comes from the kernel, never from
// the wire.
type ucredCreds struct{}

// ClientHandshake implements credentials.TransportCredentials (server only
// in practice; rootd never dials out).
func (ucredCreds) ClientHandshake(_ context.Context, _ string, conn net.Conn) (net.Conn, credentials.AuthInfo, error) {
	return conn, nil, nil
}

// ServerHandshake implements credentials.TransportCredentials.
func (ucredCreds) ServerHandshake(conn net.Conn) (net.Conn, credentials.AuthInfo, error) {
	if uc, ok := peerCredOf(conn); ok {
		return conn, ucredAuthInfo{Uid: int(uc.Uid), Gid: int(uc.Gid)}, nil
	}
	return conn, nil, nil
}

// Info implements credentials.TransportCredentials.
func (ucredCreds) Info() credentials.ProtocolInfo {
	return credentials.ProtocolInfo{SecurityProtocol: "vesper-ucred"}
}

// Clone implements credentials.TransportCredentials.
func (ucredCreds) Clone() credentials.TransportCredentials { return ucredCreds{} }

// OverrideServerName implements credentials.TransportCredentials.
func (ucredCreds) OverrideServerName(string) error { return nil }

// PeerUID extracts the kernel-provided peer uid/gid from the RPC context
// (SO_PEERCRED via ucredCreds.ServerHandshake).
func PeerUID(p *peer.Peer) (string, error) {
	if ai, ok := p.AuthInfo.(ucredAuthInfo); ok {
		return fmt.Sprintf("%d:%d", ai.Uid, ai.Gid), nil
	}
	return "", fmt.Errorf("rootd: no ucred available")
}

// peerCredOf reads SO_PEERCRED from an accepted UDS connection.
func peerCredOf(conn net.Conn) (*unix.Ucred, bool) {
	nc, ok := conn.(*net.UnixConn)
	if !ok {
		return nil, false
	}
	raw, err := nc.SyscallConn()
	if err != nil {
		return nil, false
	}
	var uc *unix.Ucred
	var connErr error
	controlErr := raw.Control(func(fd uintptr) {
		uc, connErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	})
	if controlErr != nil || connErr != nil || uc == nil {
		return nil, false
	}
	return uc, true
}

// CurrentUID is the uid:gid of the running rootd (root = 0:0).
func CurrentUID() string {
	return fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
}
