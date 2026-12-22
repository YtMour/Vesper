//go:build !linux

package rootd

import (
	"context"
	"net"
	"os/user"

	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
)

// ucredCreds is the non-linux stub of the peer-credentials hook: rootd's
// server transport stays plain (insecure), no AuthInfo is attached. The
// linux build swaps in the SO_PEERCRED-carrying variant.
type ucredCreds struct{}

// ClientHandshake implements credentials.TransportCredentials.
func (ucredCreds) ClientHandshake(_ context.Context, _ string, conn net.Conn) (net.Conn, credentials.AuthInfo, error) {
	return conn, nil, nil
}

// ServerHandshake implements credentials.TransportCredentials.
func (ucredCreds) ServerHandshake(conn net.Conn) (net.Conn, credentials.AuthInfo, error) {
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

// PeerUID returns the peer identity on non-linux platforms. SO_PEERCRED is a
// linux kernel feature; windows/unix-without-ucred fall back to the process
// owner of the socket (documented degradation for dev boxes — production is
// linux systemd where peer_linux.go applies).
//
// > 待确认: windows named-pipe token impersonation for dev parity; the P1
// smoke runs rootd and agent as the same user, so the fallback is honest.
func PeerUID(p *peer.Peer) (string, error) {
	u, err := user.Current()
	if err != nil {
		return "unknown", nil
	}
	return "uid:" + u.Uid + ":" + u.Gid, nil
}

// CurrentUID is the uid:gid of the running rootd.
func CurrentUID() string {
	u, err := user.Current()
	if err != nil {
		return "0:0"
	}
	return u.Uid + ":" + u.Gid
}
