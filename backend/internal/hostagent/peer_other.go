//go:build !linux

package hostagent

import (
	"errors"
	"net"
)

// peerCredentials is unavailable outside Linux. The agent refuses to serve
// rather than falling back to an unauthenticated transport.
func peerCredentials(*net.UnixConn) (int, int, error) {
	return 0, 0, errors.New("SO_PEERCRED peer authentication is only implemented on Linux")
}
