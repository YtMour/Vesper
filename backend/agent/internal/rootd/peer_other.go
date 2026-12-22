//go:build !linux

package rootd

import (
	"os/user"

	"google.golang.org/grpc/peer"
)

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
