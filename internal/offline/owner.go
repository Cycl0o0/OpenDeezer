package offline

import (
	"crypto/hmac"
	"os"
	"path/filepath"
	"strings"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

const lastOwnerFile = "offline-owner.txt"

// Remember is called under the login lifecycle lock. A cold offline launch
// has no verified account ID, so never guess from cache order or profile alone.
func Remember(c *deezer.Client) error {
	key := session.OwnerOf(c).Key()
	tag := c.OfflineBinding(key)
	if tag == "" {
		return config.WriteFile(lastOwnerFile, "")
	}
	return config.WriteFile(lastOwnerFile, key+" "+tag)
}

func LastOwner(c *deezer.Client) string {
	dir, err := config.Dir()
	if err != nil || c == nil || c.LoggedIn() {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, lastOwnerFile))
	if err != nil {
		return ""
	}
	key, tag, ok := strings.Cut(strings.TrimSpace(string(b)), " ")
	if !ok || tag == "" || !hmac.Equal([]byte(tag), []byte(c.OfflineBinding(key))) {
		return ""
	}
	return key
}
