//go:build linux

package rasterm

import (
	"errors"
	"path/filepath"
	"syscall"
)

// writeKittyShm writes data to a new POSIX shared memory object under /dev/shm
// and returns its transfer code, POSIX name (with a leading slash) and a
// cleanup function. If /dev/shm has no space left, as in containers with a
// small tmpfs mount, it falls back to a temporary file.
func writeKittyShm(data []byte) (byte, string, func(), error) {
	path, cleanup, err := writeKittyFile("/dev/shm", data)
	if err != nil {
		if errors.Is(err, syscall.ENOSPC) {
			name, tempCleanup, tempErr := writeKittyTemp(data)
			if tempErr != nil {
				return 0, "", nil, tempErr
			}
			return 't', name, tempCleanup, nil
		}
		return 0, "", nil, err
	}
	return 's', "/" + filepath.Base(path), cleanup, nil
}
