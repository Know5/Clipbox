package ocr

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	if RunWorker() {
		return
	}
	os.Exit(m.Run())
}
