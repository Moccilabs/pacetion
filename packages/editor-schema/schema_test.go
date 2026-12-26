package editorschema

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/google/uuid"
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
	if Version() != 3 {
		t.Errorf("version %d: raise it in index.ts too", Version())
	}
}

func TestEmbedsAreFoundWhereverTheyAre(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("samples/accepted/embeds.json")
	if err != nil {
		t.Fatal(err)
	}
	var blocks []any
	if err := json.Unmarshal(source, &blocks); err != nil {
		t.Fatal(err)
	}
	found := EmbedsOf(blocks)
	id := func(n int) uuid.UUID { return uuid.MustParse(fmt.Sprintf("0199c1f0-0000-7000-8000-%012d", n)) }
	want := Embeds{Mentions: []Mention{{ID: id(1), UserID: id(2)}}, Items: []uuid.UUID{id(3)}, Files: []uuid.UUID{id(4)}}
	if !reflect.DeepEqual(found, want) {
		t.Errorf("found %v, want %v", found, want)
	}
}
