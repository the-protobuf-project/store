package entity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tombstone is the retired nested module that once owned this directory, and
// tombstoneVersion its release that provides no packages (issue #92).
const (
	tombstone        = "github.com/the-protobuf-project/store/plugin/entity"
	tombstoneVersion = "v0.1.0"
)

// TestRootRequiresEntityTombstone holds the root module to requiring the
// empty plugin/entity release. Without it a consumer's build list can keep the
// old nested module's pseudo-version, which also provides pb/entitypbv1, and
// the import is ambiguous. go mod tidy must not drop the line either.
func TestRootRequiresEntityTombstone(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	want := tombstone + " " + tombstoneVersion
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "require"))
		if strings.HasPrefix(line, want) {
			return
		}
	}
	t.Fatalf("go.mod does not require %s; consumers can hit ambiguous imports of pb/entitypbv1", want)
}

// TestNoNestedEntityModule keeps plugin/entity in the root module: a go.mod
// here would take this package and pb/entitypbv1 out of it. The tombstone
// go.mod lives only on the side commit tagged plugin/entity/v0.1.0, and the
// root module must never grow the package that release provides, or importing
// it would be ambiguous in turn.
func TestNoNestedEntityModule(t *testing.T) {
	for _, path := range []string{"go.mod", "tombstone"} {
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("plugin/entity/%s exists; it belongs to the retired nested module (issue #92)", path)
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}
