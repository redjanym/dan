//go:build !unix

package bridge

import "os"

// checkSocket only checks that the path exists: socket ownership can't be
// read here.
func checkSocket(path string) error {
	_, err := os.Stat(path)
	return err
}
