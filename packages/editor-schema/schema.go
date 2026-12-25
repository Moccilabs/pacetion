// Package editorschema embeds the blocks that a formatted text can have (AD-14), so that the
// server refuses what the editor does not know. The web app reads the same schema.
package editorschema

import (
	"bytes"
	_ "embed"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed schema.json
var source []byte

type compiled struct {
	schema  *jsonschema.Schema
	version int
}

var load = sync.OnceValue(func() compiled {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(source))
	if err != nil {
		panic(err) // the file is part of the binary
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("schema.json", doc); err != nil {
		panic(err)
	}
	version, err := doc.(map[string]any)["x-schema-version"].(interface{ Int64() (int64, error) }).Int64()
	if err != nil {
		panic(err)
	}
	return compiled{schema: compiler.MustCompile("schema.json"), version: int(version)}
})

// Version is the number of the schema. It rises when blocks are added.
func Version() int { return load().version }

// Validate returns an error when blocks are not what the editor writes. It takes decoded JSON.
func Validate(blocks any) error { return load().schema.Validate(blocks) }
