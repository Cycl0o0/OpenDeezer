package recent

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/testhome"
)

func TestMain(m *testing.M) { testhome.Run(m) }

func add(t *testing.T, owner string, queries ...string) {
	t.Helper()
	for _, q := range queries {
		if err := Add(owner, q); err != nil {
			t.Fatal(err)
		}
	}
}

func inDir(t *testing.T, name string) string {
	t.Helper()
	dir, err := config.Dir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, name)
}

func TestSearches(t *testing.T) {
	add(t, "a-1", "adele", " Daft\n Punk ", "", "  ", "ADELE", strings.Repeat("x", maxLength+1), "daft punk", "zaz", "zaz")
	if got, want := Searches("a-1"), []string{"zaz", "daft punk", "ADELE"}; !reflect.DeepEqual(got, want) {
		t.Errorf("searches = %q, want %q", got, want)
	}
	fi, err := os.Stat(inDir(t, "searches-a-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("other accounts of this computer can read the file: %v", fi.Mode())
	}

	for i := range maxSearches + 5 {
		add(t, "a-1", fmt.Sprint("search ", i))
	}
	if got := Searches("a-1"); len(got) != maxSearches || got[0] != "search 24" {
		t.Errorf("after many: %d searches, the last %q", len(got), got[0])
	}
}

func TestSearchesStayWithTheirListener(t *testing.T) {
	add(t, "b-1", "parent")
	add(t, "b-2", "kid")
	add(t, "", "nobody")
	if got := Searches(""); len(got) != 0 {
		t.Errorf("searches of nobody: %q", got)
	}
	if err := Clear(""); err != nil {
		t.Error(err)
	}
	if err := Clear("b-1"); err != nil {
		t.Error(err)
	}
	if err := Clear("b-1"); err != nil {
		t.Errorf("clearing an empty list: %v", err)
	}
	if a, b := Searches("b-1"), Searches("b-2"); len(a) != 0 || !reflect.DeepEqual(b, []string{"kid"}) {
		t.Errorf("after one listener cleared theirs: %q and %q", a, b)
	}
	if _, err := os.Stat(inDir(t, "searches-b-1.json")); !os.IsNotExist(err) {
		t.Errorf("the cleared searches are still on disk: %v", err)
	}
}

func TestDamagedFileIsAnEmptyList(t *testing.T) {
	for _, damage := range []string{"", "{", "null", `{"a":1}`, `["a",`, `[1]`} {
		if err := config.WriteFile("searches-c-1.json", damage); err != nil {
			t.Fatal(err)
		}
		if got := Searches("c-1"); got == nil || len(got) != 0 {
			t.Errorf("%q reads as %#v", damage, got)
		}
		add(t, "c-1", "new")
		if got := Searches("c-1"); !reflect.DeepEqual(got, []string{"new"}) {
			t.Errorf("after %q a new search gives %q", damage, got)
		}
	}
}

func TestSearchesAddedAtOnce(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = Add("d-1", fmt.Sprint(i)) }()
	}
	wg.Wait()
	if got := Searches("d-1"); len(got) != 10 {
		t.Errorf("%d of 10 searches kept", len(got))
	}
}
