//go:build !unix

package mps

// diskFree is unknown on this platform: downloads are not checked.
func diskFree(string) (int64, error) { return -1, nil }
