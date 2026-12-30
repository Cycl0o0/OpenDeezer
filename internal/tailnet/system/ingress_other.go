//go:build !linux || android

package system

// Other platforms can use a manually confirmed HTTPS controller origin.
func installed() (*daemon, error) { return nil, ErrUnsupported }
