package actions

import (
	"os"
	"testing"

	"github.com/paradoxe35/encre/internal/testhome"
)

// Keys sealed by these tests go in a temporary home, never the user's.
func TestMain(m *testing.M) {
	restore := testhome.Isolate()
	code := m.Run()
	restore()
	os.Exit(code)
}
