//go:build linux

package rasterm

import "path/filepath"

// writeKittyShm writes data to a new POSIX shared memory object under /dev/shm
// and returns its POSIX name (with a leading slash) and a cleanup function.
func writeKittyShm(data []byte) (string, func(), error) {
	path, cleanup, err := writeKittyFile("/dev/shm", data)
	if err != nil {
		return "", nil, err
	}
	return "/" + filepath.Base(path), cleanup, nil
}
