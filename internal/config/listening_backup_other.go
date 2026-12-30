//go:build !ios || !cgo

package config

func protectListeningFile(string) error { return nil }
