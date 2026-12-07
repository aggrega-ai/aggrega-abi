// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Cognitio s.r.l.

package abi_test

import (
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/aggrega-ai/aggrega-abi/go/pkg/abi"
)

// A refused vector is canonical CBOR that every decoder of its shape must REFUSE:
// a document no encoder of the shape can write, malformed in exactly one way. It
// is the other half of what the vector pairs prove. A pair holds the decoders to
// what they must read; a refused vector holds them to what they must not, and the
// two cannot stand in for each other — a decoder that keeps one of two repeated
// keys reads every well-formed vector correctly.
//
// The order-preserving map's array form is the first fault these pin. A map
// entry is a two-element array of a text key and a value, and a key appears once.
// A decoder that met a repeated key and kept either value would be choosing
// silently which of the two the sender meant, so it refuses instead, naming the
// key; an entry of any other shape is refused as well. Every language's decoder is held to the
// same vectors, and the compiler's independent byte-parity oracle confirms, with a
// decoder this schema did not generate, that each vector is well-formed CBOR
// whose only fault is the one its name states.

// refusedSuffix is the file a refused vector is. It deliberately does not end in
// the vector pair's CBOR suffix, so no census of pairs counts it as half of one.
const refusedSuffix = ".refused-cbor.hex"

// refuseCBORGolden asserts that both decode entry points of a generated type
// refuse the refused vector at <name>.refused-cbor.hex with an error carrying
// want, and that neither panics. The vector's on-disk shape is held to the hex
// golden shape, so a refused vector cannot be read differently from a pair.
func refuseCBORGolden[T any, PT interface {
	*T
	DecodeCBOR([]byte) error
	DecodeCBORStrict([]byte) error
}](t *testing.T, name, want string) {
	t.Helper()

	data, err := hex.DecodeString(readGoldenHex(t, name+refusedSuffix))
	if err != nil {
		t.Fatalf("decode refused vector hex %s: %v", name, err)
	}
	for _, entry := range []struct {
		name   string
		decode func(PT, []byte) error
	}{
		{"DecodeCBOR", func(p PT, b []byte) error { return p.DecodeCBOR(b) }},
		{"DecodeCBORStrict", func(p PT, b []byte) error { return p.DecodeCBORStrict(b) }},
	} {
		var v T
		err := decodeWithoutPanic(func() error { return entry.decode(PT(&v), data) })
		if err == nil {
			t.Errorf("%s: %s accepted a vector every decoder must refuse, decoding it to %+v", name, entry.name, v)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %s refused it, but the error does not name the fault: got %q, want it to contain %q",
				name, entry.name, err, want)
		}
	}
}

// decodeWithoutPanic runs one decode and reports a panic as an error, so a
// decoder that crashes on malformed input fails the assertion that it refuses it
// rather than passing it.
func decodeWithoutPanic(decode func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("decode panicked rather than refusing: %v", r)
		}
	}()
	return decode()
}

// A payload that leaves out a key its shape requires is the second fault the
// refused vectors pin. Each is a committed vector pair's binary form with one
// required key removed and nothing else changed: the first key a socket's output
// requires, or the first a guest's input requires where the socket's output
// requires none, sampled once per generated codec, and one key removed a level
// down, inside the value a provider renders from. Every decoder of the shape
// refuses it, naming the key, at whatever level the key is missing. A decoder that
// defaulted the key instead would hand its reader an empty value it cannot tell
// from a real one.

// TestMissingRequiredKeyVectors holds each binding decoder, through both its
// decode entry points, to refusing a payload missing a required key, naming it.
func TestMissingRequiredKeyVectors(t *testing.T) {
	t.Parallel()

	t.Run("PolicyOutput", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.PolicyOutput](t, "MissingKeyPolicyOutput", `missing required field "results"`)
	})
	t.Run("ParseOutput", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.ParseOutput](t, "MissingKeyParseOutput", `missing required field "tree"`)
	})
	t.Run("MutatorOutput", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.MutatorOutput](t, "MissingKeyMutatorOutput", `missing required field "patches"`)
	})
	t.Run("LinterOutput", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.LinterOutput](t, "MissingKeyLinterOutput", `missing required field "findings"`)
	})
	t.Run("AnnotationTransformOutput", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.AnnotationTransformOutput](t, "MissingKeyAnnotationTransformOutput", `missing required field "injections"`)
	})
	t.Run("RenderNodeOutput", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.RenderNodeOutput](t, "MissingKeyRenderNodeOutput", `missing required field "files"`)
	})
	t.Run("ImportInput", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.ImportInput](t, "MissingKeyImportInput", `missing required field "format"`)
	})
	t.Run("FRPStepInput", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.FRPStepInput](t, "MissingKeyFRPStepInput", `missing required field "documents"`)
	})
	t.Run("PluginDescriptor", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.PluginDescriptor](t, "MissingKeyPluginDescriptor", `missing required field "abi_version"`)
	})
	t.Run("CLIRunInput", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.CLIRunInput](t, "MissingKeyCLIRunInput", `missing required field "command"`)
	})
	t.Run("IRGraph", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.IRGraph](t, "MissingKeyIRGraph", `missing required field "apiVersion"`)
	})
	t.Run("NestedInRenderNodeInput", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.RenderNodeInput](t, "MissingKeyRenderNodeInputNode", `missing required field "id"`)
	})
}

// TestRefusedVectors holds the order-preserving map's decoders to the vectors
// they must refuse: a repeated key, named in the refusal; an entry holding three
// items; and an entry whose key is not a text string.
func TestRefusedVectors(t *testing.T) {
	t.Parallel()

	t.Run("RepeatedKey", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.MutatorNode](t, "MapOrderMutatorNodeRepeatedKey", `duplicate key "a"`)
	})
	t.Run("EntryArity", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.MutatorNode](t, "MapOrderMutatorNodeEntryArity", "holds 3 items, want 2")
	})
	t.Run("EntryKeyNotText", func(t *testing.T) {
		t.Parallel()
		refuseCBORGolden[abi.MutatorNode](t, "MapOrderMutatorNodeEntryKeyNotText", "expected text string")
	})
}
