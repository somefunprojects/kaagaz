//go:build !(darwin && !ios && (giosurface_display || giosurface_hidden))

package giosurface

import (
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func TestMain(m *testing.M) {
	testgit.ClearInherited()
	os.Exit(m.Run())
}
