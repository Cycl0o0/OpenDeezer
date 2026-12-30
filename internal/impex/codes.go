package impex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Error is a stable code a screen can show. Error() is the code, not a
// gateway message.
type Error struct{ Code string }

func (e *Error) Error() string {
	if e == nil || e.Code == "" {
		return "failed"
	}
	return e.Code
}

// CodeOf returns the stable code for err. A nil error is empty. Anything
// that is not an Error, including a canceled resolve, is "failed" except
// context.Canceled, which is "canceled". A transport message never becomes
// the code.
func CodeOf(err error) string {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) && e.Code != "" {
		return e.Code
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	return "failed"
}

// ErrorJSON is {"error":"<code>"} for a binding to hand to a screen.
func ErrorJSON(code string) string {
	if code == "" {
		code = "failed"
	}
	b, _ := json.Marshal(map[string]string{"error": code})
	return string(b)
}

// GenJSON is {"gen":n} for the preview that just started.
func GenJSON(gen int64) string {
	return fmt.Sprintf(`{"gen":%d}`, gen)
}

// OkCountJSON is the result of a file export that wrote n tracks.
func OkCountJSON(n int) string {
	b, _ := json.Marshal(map[string]any{"ok": true, "count": n})
	return string(b)
}
