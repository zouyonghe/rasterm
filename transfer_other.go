//go:build !linux

package rasterm

// writeKittyShm reports that POSIX shared memory transfer is not supported on
// this operating system.
func writeKittyShm([]byte) (byte, string, func(), error) {
	return 0, "", nil, ErrKittySharedMemoryNotSupported
}
