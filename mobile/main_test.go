package odmobile

import (
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/testhome"
)

// The history is opened once and kept, so it must not be in the folder of one test.
func TestMain(m *testing.M) { testhome.Run(m, func() { historyStore() }) }
