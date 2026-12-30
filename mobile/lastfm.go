package odmobile

// NewLastFMApproval reserves one short-lived attempt for the LibraryListener
// that opened Settings. Call before scheduling LastFMURL. Empty means unavailable.
func NewLastFMApproval(listener string) string {
	if listener == "" || LibraryListener() != listener {
		return ""
	}
	return listening.NewLastFMApproval(listener)
}

// LastFMURL runs off the UI thread, once per attempt. Open the returned URL
// in the system browser only while the initiating view is still active.
// An empty result ends setup. Do not log, persist or share the URL or inputs.
func LastFMURL(id, key, secret string) string { return listening.LastFMURL(id, key, secret) }

// FinishLastFM runs off the UI thread on explicit confirmation after approval.
// 1 connected, 0 awaiting approval (may check again), -1 stale/busy,
// -2 failed, -3 belongs to a different listener or provider account.
// -4 local storage unavailable (retry this handle without contacting Last.fm).
// Refresh ListeningSetting(1) after completion. Never repeat a failed exchange.
func FinishLastFM(id string) int { return listening.FinishLastFM(id) }

// CancelLastFM revokes pending work on dismissal or a profile change. Opening
// the browser itself is not a dismissal. A committed session remains connected.
func CancelLastFM(id string) { listening.CancelLastFM(id) }

// LastFMName returns this listener's connected account name, never a secret.
func LastFMName(listener string) string { return listening.LastFMName(listener) }

// NewLastFMDisconnect reserves only local removal, including in private mode.
func NewLastFMDisconnect(listener string) string {
	if listener == "" || LibraryListener() != listener {
		return ""
	}
	return listening.NewLastFMDisconnect(listener)
}

// DisconnectLastFM is a local sign-out. Confirm loss of pending listens first.
// Pass a fresh NewLastFMDisconnect handle and the displayed LastFMName.
func DisconnectLastFM(id, name string) bool { return listening.DisconnectLastFM(id, name) }
