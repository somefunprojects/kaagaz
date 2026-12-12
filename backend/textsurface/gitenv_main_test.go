package textsurface_test

import (
	"os"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/testgit"
)

func TestMain(m *testing.M) {
	testgit.ClearInherited()
	os.Exit(m.Run())
}
