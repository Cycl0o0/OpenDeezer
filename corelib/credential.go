package main

import "C"

import (
	"sync/atomic"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	odlog "github.com/Cycl0o0/OpenDeezer/v4/internal/log"
)

// DZLoadARL returns the login to pass to DZInit: $DEEZER_ARL, else the one saved
// last by any of the apps, else "". The system may ask the user to unlock its secret
// store first, so do not call it on the thread that draws. Free it with DZFree.
//
//export DZLoadARL
func DZLoadARL() *C.char {
	arl, refused := config.FindARL()
	loginRefused.Store(refused)
	return C.CString(arl)
}

// loginRefused is what DZLoginRefused returns.
var loginRefused atomic.Bool

// DZLoginRefused tells why the last DZLoadARL returned "": 1 when the secret store did
// not say whether it has a login, because it stayed locked or failed, 0 when there is
// none.
//
//export DZLoginRefused
func DZLoginRefused() C.int {
	if loginRefused.Load() {
		return 1
	}
	return 0
}

// DZSaveARL keeps a login that worked for the next launch, in the system's secret
// store or else in a file only the current user can read. The system may ask the user
// first, as for DZLoadARL. Returns 1 unless saving failed.
//
//export DZSaveARL
func DZSaveARL(arl *C.char) C.int {
	if err := config.SaveARL(C.GoString(arl)); err != nil {
		odlog.Warn("save login: %v", err)
		return 0
	}
	return 1
}

// DZForgetARL deletes the saved login. Returns {left:["path"]}: the files that could
// not be deleted, or "Keychain" for the secret store. They sign the listener in again
// at the next launch.
//
//export DZForgetARL
func DZForgetARL() *C.char {
	left := config.ForgetARL()
	if left == nil {
		left = []string{}
	}
	return jsonStr(map[string]any{"left": left}, nil)
}
