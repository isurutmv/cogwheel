package integration

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/isurutmv/cogwheel/internal/ormgen"
)

var update = flag.Bool("update", false, "rewrite generated model files")

// TestGenerated keeps models/*_gen.go in sync with the generator.
func TestGenerated(t *testing.T) {
	if *update {
		if _, err := ormgen.Generate("models"); err != nil {
			t.Fatal(err)
		}
	}
	files, err := ormgen.Render("models")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join("models", name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("models/%s is stale; run: go test -run TestGenerated -update", name)
		}
	}
}
