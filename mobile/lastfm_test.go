package odmobile

import "testing"

func TestLastFMApprovalMobileBindings(t *testing.T) {
	c := fakeMobileClient(t, "500")
	replacement := fakeMobileClient(t, "500")
	mu.Lock()
	old := client
	client = c
	mu.Unlock()
	t.Cleanup(func() { mu.Lock(); client = old; mu.Unlock() })
	listener := LibraryListener()
	listening.Bind(listener, false, listeningSample)
	t.Cleanup(listening.Close)
	if NewLastFMApproval("") != "" || NewLastFMApproval("wrong") != "" {
		t.Fatal("unbound admission")
	}
	id := NewLastFMApproval(listener)
	if id == "" {
		t.Fatal("no approval handle")
	}
	mu.Lock()
	client = replacement
	mu.Unlock()
	listening.Close()
	listening.Bind(listener, false, listeningSample)
	if FinishLastFM(id) != -1 || LastFMURL(id, "fake", "fake") != "" || DisconnectLastFM(id, "stale") {
		t.Fatal("old approval admitted on return")
	}
	id = NewLastFMApproval(listener)
	CancelLastFM(id)
	if FinishLastFM(id) != -1 || LastFMName(listener) != "" {
		t.Fatal("stale credential")
	}
}
