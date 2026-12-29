package mumbled

import (
	"testing"

	"go.uber.org/goleak"
)

// TestMain fails the package's tests when goroutines still run at their end.
func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}
