package rasterm

import (
	"fmt"
	"os"
)

// kittyTempPattern is the pattern for a Kitty temporary transfer file. The
// Kitty graphics protocol requires the file name to contain
// "tty-graphics-protocol" so the terminal deletes it after reading.
const kittyTempPattern = "tty-graphics-protocol-*"

// isLocalTransfer reports whether transfer uses a local file or shared memory
// medium instead of inline chunks.
func isLocalTransfer(transfer KittyTransfer) bool {
	return transfer == KittyTransferFile || transfer == KittyTransferSharedMemory
}

// writeKittyPayload writes data to the medium for transfer, and returns the
// payload bytes to send in the Kitty escape sequence and a cleanup function
// that removes the backing file or object if writing to the terminal fails.
func writeKittyPayload(transfer KittyTransfer, data []byte) (byte, []byte, func(), error) {
	switch transfer {
	case KittyTransferFile:
		name, cleanup, err := writeKittyTemp(data)
		if err != nil {
			return 0, nil, nil, err
		}
		return 't', []byte(name), cleanup, nil
	case KittyTransferSharedMemory:
		code, name, cleanup, err := writeKittyShm(data)
		if err != nil {
			return 0, nil, nil, err
		}
		return code, []byte(name), cleanup, nil
	default:
		return 0, data, nil, nil
	}
}

// writeKittyTemp writes data to a new temporary file and returns its path and
// a cleanup function that removes it.
func writeKittyTemp(data []byte) (string, func(), error) {
	return writeKittyFile("", data)
}

// writeKittyFile writes data to a new file in dir with [kittyTempPattern].
func writeKittyFile(dir string, data []byte) (string, func(), error) {
	f, err := os.CreateTemp(dir, kittyTempPattern)
	if err != nil {
		return "", nil, fmt.Errorf("creating kitty transfer file: %w", err)
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", nil, fmt.Errorf("writing kitty transfer file %s: %w", name, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", nil, fmt.Errorf("closing kitty transfer file %s: %w", name, err)
	}
	return name, func() { _ = os.Remove(name) }, nil
}
