//go:build darwin && cgo

package account

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#cgo CFLAGS: -Wno-deprecated-declarations
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
*/
import "C"
import (
	"errors"
	"unicode/utf8"
	"unsafe"
)

type nativeKeychain struct{}

func (nativeKeychain) get(email string) (string, error) {
	s, a := C.CString(service), C.CString(email)
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(a))
	var length C.UInt32
	var data unsafe.Pointer
	code := C.SecKeychainFindGenericPassword(C.CFTypeRef(0), C.UInt32(len(service)), s, C.UInt32(len(email)), a, &length, &data, nil)
	if e := status(int32(code)); e != nil {
		return "", e
	}
	defer C.SecKeychainItemFreeContent(nil, data)
	raw := C.GoBytes(data, C.int(length))
	defer clear(raw)
	if !utf8.Valid(raw) {
		return "", errors.New("Saved Keychain credential has invalid encoding. Log out and log in again.")
	}
	return string(raw), nil
}
func (nativeKeychain) add(email, secret string) error {
	s, a, p := C.CString(service), C.CString(email), C.CBytes([]byte(secret))
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(a))
	defer C.free(p)
	defer clear(unsafe.Slice((*byte)(p), len(secret)))
	return status(int32(C.SecKeychainAddGenericPassword(C.SecKeychainRef(0), C.UInt32(len(service)), s, C.UInt32(len(email)), a, C.UInt32(len(secret)), p, nil)))
}
func (nativeKeychain) delete(email string) error {
	s, a := C.CString(service), C.CString(email)
	defer C.free(unsafe.Pointer(s))
	defer C.free(unsafe.Pointer(a))
	var item C.SecKeychainItemRef
	code := C.SecKeychainFindGenericPassword(C.CFTypeRef(0), C.UInt32(len(service)), s, C.UInt32(len(email)), a, nil, nil, &item)
	if code == -25300 {
		return nil
	}
	if e := status(int32(code)); e != nil {
		return e
	}
	defer C.CFRelease(C.CFTypeRef(item))
	return status(int32(C.SecKeychainItemDelete(item)))
}
