//go:build linux

package rasterm

import (
	"errors"
	"path/filepath"
	"syscall"
)

// writeKittyShm writes data to a new POSIX shared memory object under /dev/shm
// and returns its name and a cleanup function. If /dev/shm is full, it
// returns errKittyShmFull.
func writeKittyShm(data []byte) (string, func(), error) {
	path, cleanup, err := writeKittyFile("/dev/shm", data)
	if err != nil {
		if errors.Is(err, syscall.ENOSPC) {
			return "", nil, errKittyShmFull
		}
		return "", nil, err
	}
	return "/" + filepath.Base(path), cleanup, nil
}
