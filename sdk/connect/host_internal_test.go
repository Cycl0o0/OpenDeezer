package connect

import "testing"

// A host that does not advertise is controllable but answers no search.
func TestHostWithoutAdvertising(t *testing.T) {
	h := NewHost(
		HostConfig{Control: Config{Addr: "127.0.0.1:0"}, Name: "Quiet", Client: "test", NoAdvertise: true},
		func() State { return State{State: "stopped"} }, nil, Commands{}, nil)
	if err := h.Start(); err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if h.resp != nil {
		t.Fatal("the device advertises")
	}
	if _, err := NewRemoteClient(h.Addr(), "", "").Status(); err != nil {
		t.Fatal(err)
	}
}
