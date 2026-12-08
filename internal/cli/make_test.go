package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInsertAboveMarkerAddsImports(t *testing.T) {
	file := filepath.Join(t.TempDir(), "auth.go")
	src := `package providers

import (
	"github.com/isurutmv/cogwheel/foundation"

	"example.com/app/app/models"
)

func boot() {
	_ = models.Users
	// e.g. authz.Policy[*models.Post](policies.PostPolicy{})
	// cogwheel:policies
}
`
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	line := "authz.Policy[*models.Post](policies.PostPolicy{})"
	imports := []string{"github.com/isurutmv/cogwheel/authz", "example.com/app/app/models", "example.com/app/app/policies"}
	for range 2 { // the second run changes nothing
		ok, err := insertAboveMarker(file, "// cogwheel:policies", line, imports...)
		if !ok || err != nil {
			t.Fatalf("insert = %v %v", ok, err)
		}
	}
	out, _ := os.ReadFile(file)
	got := string(out)
	for _, want := range []string{"\t" + line + "\n\t// cogwheel:policies", `"github.com/isurutmv/cogwheel/authz"`, `"example.com/app/app/policies"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, `"example.com/app/app/models"`) != 1 || strings.Count(got, "\t"+line+"\n") != 1 {
		t.Errorf("duplicated lines:\n%s", got)
	}
	// Each import joins its group.
	if !strings.Contains(got, "\"github.com/isurutmv/cogwheel/authz\"\n\t\"github.com/isurutmv/cogwheel/foundation\"\n\n") ||
		!strings.Contains(got, "\"example.com/app/app/models\"\n\t\"example.com/app/app/policies\"\n)") {
		t.Errorf("imports in the wrong groups:\n%s", got)
	}

	if got := addImports("package x\n\nimport \"fmt\"\n\nfunc f() {}\n", []string{"strings"}); !strings.Contains(got, "import (\n\t\"fmt\"\n\t\"strings\"\n)") {
		t.Errorf("single import:\n%s", got)
	}
	if got := addImports("package x\n\nfunc f() {}\n", []string{"strings"}); !strings.Contains(got, "import (\n\t\"strings\"\n)") {
		t.Errorf("no imports:\n%s", got)
	}
}
