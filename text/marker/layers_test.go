package marker

import (
	"fmt"
	"testing"
)

func TestNewLayer(t *testing.T) {
	a, err := NewLayer("test-a")
	if err != nil || a < firstNamed || a > lastNamed {
		t.Fatalf("NewLayer: %d %v", a, err)
	}
	if again, _ := NewLayer("test-a"); again != a {
		t.Fatalf("same name, different layers: %d %d", a, again)
	}
	if b, _ := NewLayer("test-b"); b == a {
		t.Fatal("two names share a layer")
	}
	var err2 error
	for i := 0; err2 == nil; i++ {
		_, err2 = NewLayer(fmt.Sprint("fill-", i))
	}
	if again, err := NewLayer("test-a"); err != nil || again != a {
		t.Fatalf("a registered name after exhaustion: %d %v", again, err)
	}
}
