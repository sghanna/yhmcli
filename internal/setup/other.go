//go:build !darwin || !cgo

package setup

import "errors"

func display(*session) error { return errors.New("guided setup requires macOS with Keychain support") }
