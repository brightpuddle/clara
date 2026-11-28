package runner

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	strictTransitions = true
	os.Exit(m.Run())
}
