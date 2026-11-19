package resourcebroker

import (
	"testing"

	"go.uber.org/goleak"
)

// The broker owns a worker goroutine; Start/Stop must leave nothing behind.
func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}
