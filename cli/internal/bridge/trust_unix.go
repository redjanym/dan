//go:build unix

package bridge

import (
	"os"
	"syscall"
)

// checkSocket reports an error unless path is a Unix socket owned by the
// current user.
//
// Replies from the socket are fed to the agent as if the human had typed
// them, and everything the agent reports is written to it. The default
// location is private to the user, but $DAN_SOCKET or --socket can point to a
// shared directory such as /tmp, where anyone could leave a socket of their
// own and wait for dan to connect.
func checkSocket(path string) error {
	return checkSocketOwner(path, uint32(os.Geteuid()))
}

func checkSocketOwner(path string, uid uint32) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return untrusted(path, "is not a socket")
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid != uid {
		return untrusted(path, "belongs to another user")
	}
	return nil
}
