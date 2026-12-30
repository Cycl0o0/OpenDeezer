package podcasts

import (
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"testing"
)

func TestEpisodeResumeAcrossPlaybackSessions(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	a, b := Store{file: "first.json"}, Store{file: "second.json"}
	first := a.Begin("71")
	late := first.Checkpoint(80000)
	if err := first.End(32000, false); err != nil {
		t.Fatal(err)
	}
	replay := a.Begin("71")
	if replay.Resume(90000) != 32000 || b.Begin("71").Resume(90000) != 0 || a.Begin("72").Resume(90000) != 0 {
		t.Fatal("resume crossed profile or episode")
	}
	if err := late(); err != nil {
		t.Fatal(err)
	}
	if err := replay.End(90000, true); err != nil {
		t.Fatal(err)
	}
	if a.Begin("71").Resume(90000) != 0 {
		t.Fatal("completed replay did not start at zero")
	}
	if err := a.Begin("71").End(0, false); err != nil {
		t.Fatal(err)
	}
	lib, err := a.Read()
	if err != nil || !lib.Episodes["71"].Played {
		t.Fatal(lib, err)
	}

	rewind := a.Begin("71")
	pending := rewind.Checkpoint(0)
	if err := rewind.End(0, false); err != nil {
		t.Fatal(err)
	}
	if err := pending(); err != nil {
		t.Fatal(err)
	}
	lib, err = a.Read()
	if err != nil || len(lib.Episodes) != 0 {
		t.Fatal("rewind kept played marker", lib, err)
	}
}

func TestFinalProgressVersion(t *testing.T) {
	config.SetBaseDir(t.TempDir())
	t.Cleanup(func() { config.SetBaseDir("") })
	store := Store{file: "listener.json"}
	version := FinalProgressVersion()
	play := store.Begin("71")
	if err := play.Checkpoint(15000)(); err != nil {
		t.Fatal(err)
	}
	// A replacement can appear on the desktop before its network resolution
	// completes. Only retiring the old source publishes its final bookmark.
	before, err := store.Read()
	if err != nil || before.Episodes["71"].PositionMS != 15000 || FinalProgressVersion() != version {
		t.Fatal("periodic save signaled a final position", before, err)
	}
	if err := play.End(21800, false); err != nil {
		t.Fatal(err)
	}
	after, err := store.Read()
	if err != nil || after.Episodes["71"].PositionMS != 21800 || FinalProgressVersion() != version+1 {
		t.Fatal("replacement did not publish its committed position", after, err)
	}
	if err := play.End(22000, true); err != nil {
		t.Fatal(err)
	}
	if err := store.Begin("71").End(0, false); err != nil {
		t.Fatal(err)
	}
	if err := store.Begin("71").End(1<<41, false); err == nil {
		t.Fatal("expected invalid position to fail")
	}
	if FinalProgressVersion() != version+1 {
		t.Fatal("duplicate, failed or inaudible stop signaled a write")
	}
	if err := store.Begin("71").End(27000, true); err != nil {
		t.Fatal(err)
	}
	if FinalProgressVersion() != version+2 {
		t.Fatal("clean ending did not publish a change")
	}
}
