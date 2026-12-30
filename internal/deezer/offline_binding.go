package deezer

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// OfflineBinding authenticates the last local collection owner on a network
// failure. It is scoped to the login and the selected Family profile. Never
// send this value to a frontend or use it for an online operation.
func (c *Client) OfflineBinding(owner string) string {
	if c == nil || owner == "" {
		return ""
	}
	arl := c.current().arl
	if arl == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(arl))
	mac.Write([]byte("offline-collections-v1\x00" + c.ProfileID() + "\x00" + owner))
	return hex.EncodeToString(mac.Sum(nil))
}
