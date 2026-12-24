//go:build !darwin || !cgo

package account

import "errors"

type nativeKeychain struct{}

func (nativeKeychain) get(string) (string, error) {
	return "", errors.New("Account credentials require a macOS build with Keychain support.")
}
func (nativeKeychain) add(string, string) error {
	return errors.New("Account credentials require a macOS build with Keychain support.")
}
func (nativeKeychain) delete(string) error {
	return errors.New("Account credentials require a macOS build with Keychain support.")
}
