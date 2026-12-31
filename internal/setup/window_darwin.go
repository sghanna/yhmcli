//go:build darwin && cgo

package setup

/*
#cgo CFLAGS: -x objective-c -fobjc-arc -fblocks
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdint.h>
#include <stdlib.h>
int showSetup(uintptr_t handle, const char *html, const char *email);
void reportSetup(const char *result);
*/
import "C"

import (
	_ "embed"
	"errors"
	"runtime/cgo"
	"unsafe"
)

//go:embed guide.html
var guide string

func display(s *session) error {
	h := cgo.NewHandle(s)
	defer h.Delete()
	html, email := C.CString(guide), C.CString(s.pinned)
	defer C.free(unsafe.Pointer(html))
	defer C.free(unsafe.Pointer(email))
	if C.showSetup(C.uintptr_t(h), html, email) != 0 {
		return errors.New("could not start guided setup. Try auth login in Terminal")
	}
	return nil
}

//export connectYahoo
func connectYahoo(handle C.uintptr_t, email, secret *C.char) {
	s := cgo.Handle(handle).Value().(*session)
	address, code := C.GoString(email), C.GoString(secret)
	go func() {
		result := C.CString(s.connect(address, code))
		defer C.free(unsafe.Pointer(result))
		C.reportSetup(result)
	}()
}
