package odmobile

import (
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
)

func TestRecentSearchesFollowTheProfile(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	setClient := func(c *deezer.Client) {
		mu.Lock()
		client = c
		mu.Unlock()
	}
	old := curClient()
	t.Cleanup(func() { setClient(old) })

	const none = `{"searches":[]}`
	setClient(nil)
	if !AddRecentSearch("adele") || RecentSearches() != none {
		t.Errorf("logged out: %s", RecentSearches())
	}
	c := fakeMobileClient(t, "500")
	setClient(c)
	AddRecentSearch("adele")
	if err := c.SwitchProfile("5001"); err != nil {
		t.Fatal(err)
	}
	if got := RecentSearches(); got != none {
		t.Errorf("the other profile sees %s", got)
	}
	AddRecentSearch("cartoons")
	if !ClearRecentSearches() || RecentSearches() != none {
		t.Errorf("after clearing: %s", RecentSearches())
	}
	if err := c.SwitchProfile("500"); err != nil {
		t.Fatal(err)
	}
	if got := RecentSearches(); got != `{"searches":["adele"]}` {
		t.Errorf("the first profile sees %s", got)
	}
}
