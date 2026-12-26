package editorschema

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// E02-REQ-27. The web app checks the same samples in web/src/editor-schema.test.ts.
func TestSamples(t *testing.T) {
	t.Parallel()
	for folder, accepted := range map[string]bool{"accepted": true, "refused": false} {
		files, err := filepath.Glob("samples/" + folder + "/*.json")
		if err != nil || len(files) < 4 {
			t.Fatalf("%d samples in %s: %v", len(files), folder, err)
		}
		for _, file := range files {
			f, err := os.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			sample, err := jsonschema.UnmarshalJSON(f)
			if err != nil {
				t.Fatal(err)
			}
			_ = f.Close()
			if err := Validate(sample); (err == nil) != accepted {
				t.Errorf("%s: accepted = %v (%v)", file, err == nil, err)
			}
		}
	}
	if Version() != 2 {
		t.Errorf("version %d: raise it in index.ts too", Version())
	}
}
