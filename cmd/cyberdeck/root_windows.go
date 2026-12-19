//go:build windows

package main

func checkRoot(allowRoot bool) error {
	_ = allowRoot
	return nil
}
