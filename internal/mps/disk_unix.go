//go:build unix

package mps

import "syscall"

// diskFree returns the bytes available to the user on the filesystem that
// holds path, or -1 when they cannot be determined.
func diskFree(path string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return -1, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}
