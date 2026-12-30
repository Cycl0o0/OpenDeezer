//go:build ios && cgo

package config

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <string.h>

static int excludeListen(const char *path) {
    CFURLRef file = CFURLCreateFromFileSystemRepresentation(NULL, (const UInt8 *)path, strlen(path), false);
    if (!file) return 0;
    Boolean ok = CFURLSetResourcePropertyForKey(file, kCFURLIsExcludedFromBackupKey, kCFBooleanTrue, NULL);
    CFRelease(file);
    return ok;
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

func protectListeningFile(path string) error {
	file := C.CString(path)
	defer C.free(unsafe.Pointer(file))
	if C.excludeListen(file) == 0 {
		return errors.New("could not exclude listening data from backup")
	}
	return nil
}
