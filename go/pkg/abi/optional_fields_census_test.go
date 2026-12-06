// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Cognitio s.r.l.

package abi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/aggrega-ai/aggrega-abi/go/pkg/abi"
)

// An optional field of a request the host sends a guest has two shapes on the
// wire, present and omitted, and a guest reads both. A test that builds the
// request by hand tends to build the one shape production builds, so the other
// branch of the guest's reader runs only when a real caller first produces it.
//
// This census removes the choice of shape from the test author. For every
// request type, it fills every field, then for each optional field (a field
// tagged omitempty, or a pointer) it derives the two fixtures itself: the filled
// request (the field present) and the same request with only that field cleared
// (the field omitted). Each fixture is held to the wire on both codecs: the JSON
// carries the field's key exactly when the field is present, the binary form
// carries the field exactly when it is present (read back through the decoder),
// and each form's bytes read back and re-encode to the same bytes. Optional
// fields of nested objects are walked the same way, one fixture pair per field.
//
// The request types are the structs of the generated files whose names end in
// Input or Request. The census reads that set from the sources, as the vector
// corpus census does, and the table below must name exactly that set, so a new
// request type fails here until it is added.

// wireCodec is the encoding surface every generated request type carries.
type wireCodec interface {
	json.Marshaler
	EncodeCBOR() ([]byte, error)
}

// wireDecoder is the decoding surface of a pointer to a request type.
type wireDecoder interface {
	json.Unmarshaler
	DecodeCBOR([]byte) error
}

// wireRequest is one request type, held through its reflect type and the
// codec calls the census needs.
type wireRequest struct {
	name string
	typ  reflect.Type
}

func request[T any, PT interface {
	*T
	wireDecoder
}](name string) wireRequest {
	var zero T
	if _, ok := any(zero).(wireCodec); !ok {
		panic(name + " does not carry the generated encoders")
	}
	return wireRequest{name: name, typ: reflect.TypeFor[T]()}
}

// wireRequests names every host-to-guest request type of the generated files.
var wireRequests = []wireRequest{
	request[abi.CLIRunInput]("CLIRunInput"),
	request[abi.PolicyInput]("PolicyInput"),
	request[abi.RenderPolicyInput]("RenderPolicyInput"),
	request[abi.LinterInput]("LinterInput"),
	request[abi.MutatorInput]("MutatorInput"),
	request[abi.FRPStepInput]("FRPStepInput"),
	request[abi.AnnotationTransformInput]("AnnotationTransformInput"),
	request[abi.ParseInput]("ParseInput"),
	request[abi.ImportInput]("ImportInput"),
	request[abi.RenderNodeInput]("RenderNodeInput"),
	request[abi.SourcePackRequest]("SourcePackRequest"),
	request[abi.SourceFileRequest]("SourceFileRequest"),
	request[abi.AssembleBoundaryInput]("AssembleBoundaryInput"),
	request[abi.CarveInput]("CarveInput"),
	request[abi.ReassembleInput]("ReassembleInput"),
	request[abi.NameBoundInput]("NameBoundInput"),
	request[abi.RenderedNameInput]("RenderedNameInput"),
	request[abi.LinkPublishInput]("LinkPublishInput"),
	request[abi.LinkResolveInput]("LinkResolveInput"),
}

// generatedRequestNames reads the request struct names from the generated sources.
func generatedRequestNames(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*_gen.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("found no generated sources to read the request types from (err %v)", err)
	}
	var names []string
	fset := token.NewFileSet()
	for _, f := range files {
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				if _, isStruct := ts.Type.(*ast.StructType); !isStruct {
					continue
				}
				if strings.HasSuffix(ts.Name.Name, "Input") || strings.HasSuffix(ts.Name.Name, "Request") {
					names = append(names, ts.Name.Name)
				}
			}
		}
	}
	slices.Sort(names)
	if len(names) == 0 {
		t.Fatal("found no request struct in the generated sources, so the census reads nothing")
	}
	return names
}

// optionalField is one optional field, addressed by the field-index path from
// the request root and by its wire key path.
type optionalField struct {
	index []int
	keys  []string
	label string
}

func jsonKey(f reflect.StructField) (string, bool) {
	tag := f.Tag.Get("json")
	name, opts, _ := strings.Cut(tag, ",")
	if name == "-" || !f.IsExported() {
		return "", false
	}
	if name == "" {
		name = f.Name
	}
	_ = opts
	return name, true
}

func isOptionalField(f reflect.StructField) bool {
	_, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
	return slices.Contains(strings.Split(opts, ","), "omitempty") || f.Type.Kind() == reflect.Pointer
}

// walkOptionalFields lists the optional fields of typ and of the structs
// reachable through its fields.
func walkOptionalFields(typ reflect.Type, index []int, keys []string, label string, depth int) []optionalField {
	var out []optionalField
	for i := range typ.NumField() {
		f := typ.Field(i)
		key, ok := jsonKey(f)
		if !ok {
			continue
		}
		idx := append(slices.Clone(index), i)
		ks := append(slices.Clone(keys), key)
		lbl := label + "." + f.Name
		if isOptionalField(f) {
			out = append(out, optionalField{index: idx, keys: ks, label: lbl})
		}
		inner := f.Type
		for inner.Kind() == reflect.Pointer || inner.Kind() == reflect.Slice {
			inner = inner.Elem()
		}
		if inner.Kind() == reflect.Struct && depth < 8 && inner.PkgPath() == typ.PkgPath() && !hasOwnJSON(inner) {
			out = append(out, walkOptionalFields(inner, idx, ks, lbl, depth+1)...)
		}
	}
	return out
}

// hasOwnJSON reports a type whose wire form is written by hand rather than by
// its fields, which the census holds as a whole instead of walking into.
func hasOwnJSON(t reflect.Type) bool {
	return t.Implements(reflect.TypeFor[json.Marshaler]()) && t.Name() != "" && strings.HasPrefix(t.Name(), "OrderedMap")
}

// fill populates every settable field of v with a non-zero value, reporting a
// kind it has no sample for.
func fill(v reflect.Value, depth int) error {
	t := v.Type()
	switch {
	case t == reflect.TypeFor[json.RawMessage]():
		v.Set(reflect.ValueOf(json.RawMessage(`{"k":1}`)))
		return nil
	case strings.HasPrefix(t.Name(), "OrderedMap["):
		set := v.Addr().MethodByName("Set")
		elem := reflect.New(set.Type().In(1)).Elem()
		if err := fill(elem, depth+1); err != nil {
			return err
		}
		set.Call([]reflect.Value{reflect.ValueOf("k"), elem})
		return nil
	}
	switch t.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1.5)
	case reflect.Interface:
		v.Set(reflect.ValueOf("x"))
	case reflect.Pointer:
		v.Set(reflect.New(t.Elem()))
		return fill(v.Elem(), depth+1)
	case reflect.Slice:
		if depth > 14 {
			return nil
		}
		s := reflect.MakeSlice(t, 1, 1)
		if err := fill(s.Index(0), depth+1); err != nil {
			return err
		}
		v.Set(s)
	case reflect.Map:
		m := reflect.MakeMap(t)
		k := reflect.New(t.Key()).Elem()
		if err := fill(k, depth+1); err != nil {
			return err
		}
		e := reflect.New(t.Elem()).Elem()
		if err := fill(e, depth+1); err != nil {
			return err
		}
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Struct:
		for i := range t.NumField() {
			if !t.Field(i).IsExported() {
				continue
			}
			if depth > 14 {
				continue
			}
			if err := fill(v.Field(i), depth+1); err != nil {
				return fmt.Errorf("%s: %w", t.Field(i).Name, err)
			}
		}
	default:
		return fmt.Errorf("no sample for kind %s (%s)", t.Kind(), t)
	}
	return nil
}

// hasKeyPath reports whether the decoded JSON document carries the key path,
// stepping through the first element of a list on the way.
func hasKeyPath(doc any, keys []string) bool {
	for _, k := range keys {
		for {
			arr, ok := doc.([]any)
			if !ok {
				break
			}
			if len(arr) == 0 {
				return false
			}
			doc = arr[0]
		}
		obj, ok := doc.(map[string]any)
		if !ok {
			return false
		}
		doc, ok = obj[k]
		if !ok {
			return false
		}
	}
	return true
}

// wireProblems holds one request value to the two-shape contract for one
// optional field and returns what disagrees. newBlank returns a fresh pointer
// to a zero request of the same type; present is the filled request.
func wireProblems(present reflect.Value, newBlank func() reflect.Value, f optionalField) []string {
	var problems []string
	omitted := reflect.New(present.Type()).Elem()
	omitted.Set(present)
	// Clear the field on a copy: walk the path through addressable elements.
	cur := omitted
	for n, i := range f.index {
		for cur.Kind() == reflect.Pointer || cur.Kind() == reflect.Slice {
			if cur.Kind() == reflect.Pointer {
				cp := reflect.New(cur.Type().Elem())
				cp.Elem().Set(cur.Elem())
				cur.Set(cp)
				cur = cur.Elem()
			} else {
				cp := reflect.MakeSlice(cur.Type(), cur.Len(), cur.Len())
				reflect.Copy(cp, cur)
				cur.Set(cp)
				cur = cur.Index(0)
			}
		}
		cur = cur.Field(i)
		if n == len(f.index)-1 {
			cur.Set(reflect.Zero(cur.Type()))
		}
	}

	for _, shape := range []struct {
		name    string
		v       reflect.Value
		wantKey bool
	}{{"present", present, true}, {"omitted", omitted, false}} {
		codec := shape.v.Interface().(wireCodec)
		jb, err := codec.MarshalJSON()
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s shape does not marshal: %v", f.label, shape.name, err))
			continue
		}
		var doc any
		if err := json.Unmarshal(jb, &doc); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s shape's JSON is not JSON: %v", f.label, shape.name, err))
			continue
		}
		if got := hasKeyPath(doc, f.keys); got != shape.wantKey {
			problems = append(problems, fmt.Sprintf("%s: %s shape carries the key %s = %v on the JSON wire, want %v",
				f.label, shape.name, strings.Join(f.keys, "."), got, shape.wantKey))
		}
		cb, err := codec.EncodeCBOR()
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s shape does not encode: %v", f.label, shape.name, err))
			continue
		}
		// Each form reads back, and the value read back writes the same bytes.
		fromJSON := newBlank()
		if err := fromJSON.Interface().(wireDecoder).UnmarshalJSON(jb); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s shape's JSON does not read back: %v", f.label, shape.name, err))
			continue
		}
		if again, _ := fromJSON.Elem().Interface().(wireCodec).MarshalJSON(); !bytes.Equal(again, jb) {
			problems = append(problems, fmt.Sprintf("%s: %s shape's JSON rewrites differently after reading back:\n  %s\n  %s", f.label, shape.name, jb, again))
		}
		fromCBOR := newBlank()
		if err := fromCBOR.Interface().(wireDecoder).DecodeCBOR(cb); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s shape's binary form does not read back: %v", f.label, shape.name, err))
			continue
		}
		if again, _ := fromCBOR.Elem().Interface().(wireCodec).EncodeCBOR(); !bytes.Equal(again, cb) {
			problems = append(problems, fmt.Sprintf("%s: %s shape's binary form rewrites differently after reading back", f.label, shape.name))
		}
		// The binary form carries the field exactly when the JSON of the value
		// read back from it does.
		viaCBOR, _ := fromCBOR.Elem().Interface().(wireCodec).MarshalJSON()
		var cdoc any
		_ = json.Unmarshal(viaCBOR, &cdoc)
		if got := hasKeyPath(cdoc, f.keys); got != shape.wantKey {
			problems = append(problems, fmt.Sprintf("%s: %s shape carries the key %s = %v on the binary wire, want %v",
				f.label, shape.name, strings.Join(f.keys, "."), got, shape.wantKey))
		}
	}
	return problems
}

// alwaysSentFields are optional fields whose generated writer sends the key
// even when the field is empty, so a guest never receives the omitted shape
// from the host. Each is a struct value, which has no absent state of its own:
// the writer treats it as always present while the type tags it omitempty. The
// census keeps each entry only while the divergence remains; an entry that no
// longer diverges fails, so the list cannot outlive its cause.
var alwaysSentFields = map[string]string{
	"LinterInput.Policies": "an empty struct value is written as an empty object rather than omitted; " +
		"the encoding of an empty optional struct is undecided across the codecs",
}

// requestProblems runs the census over one request type.
func requestProblems(typ reflect.Type) (problems []string, fields int) {
	filled := reflect.New(typ).Elem()
	if err := fill(filled, 0); err != nil {
		return []string{fmt.Sprintf("%s: cannot build the filled fixture: %v", typ.Name(), err)}, 0
	}
	newBlank := func() reflect.Value { return reflect.New(typ) }
	for _, f := range walkOptionalFields(typ, nil, nil, typ.Name(), 0) {
		fields++
		found := wireProblems(filled, newBlank, f)
		if _, listed := alwaysSentFields[f.label]; listed {
			if len(found) == 0 {
				problems = append(problems, f.label+" is listed as always sent but now has both shapes; remove it from alwaysSentFields")
			}
			continue
		}
		problems = append(problems, found...)
	}
	return problems, fields
}

// TestEveryOptionalWireFieldHasAnOmittedAndAPresentFixture holds every optional
// field of every host-to-guest request type to its two wire shapes, as the file
// comment describes. The request set is read from the generated sources and the
// table must name exactly it.
func TestEveryOptionalWireFieldHasAnOmittedAndAPresentFixture(t *testing.T) {
	t.Parallel()

	var named []string
	for _, r := range wireRequests {
		named = append(named, r.name)
	}
	slices.Sort(named)
	if got := generatedRequestNames(t); !slices.Equal(got, named) {
		t.Fatalf("the census table and the generated request structs disagree:\n table:     %v\n generated: %v", named, got)
	}

	total := 0
	for _, r := range wireRequests {
		problems, fields := requestProblems(r.typ)
		total += fields
		for _, p := range problems {
			t.Error(p)
		}
	}
	if total == 0 {
		t.Fatal("found no optional field on any request type, so the census certifies nothing")
	}
	t.Logf("%d optional fields held to both shapes on both wires", total)
}

// alwaysSent is a request whose JSON writer sends its optional field whether or
// not it is set: the divergence the census exists to find.
type alwaysSent struct {
	Name string `json:"name"`
	Opt  string `json:"opt,omitempty"`
}

func (a alwaysSent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Name string `json:"name"`
		Opt  string `json:"opt"`
	}{a.Name, a.Opt})
}
func (a *alwaysSent) UnmarshalJSON(b []byte) error {
	type plain alwaysSent
	return json.Unmarshal(b, (*plain)(a))
}
func (a alwaysSent) EncodeCBOR() ([]byte, error) { return a.MarshalJSON() }
func (a *alwaysSent) DecodeCBOR(b []byte) error  { return a.UnmarshalJSON(b) }

// TestOptionalWireCensusReportsAFieldProductionAlwaysSends proves the census on
// a planted request that sends its optional field even when it is unset.
func TestOptionalWireCensusReportsAFieldProductionAlwaysSends(t *testing.T) {
	t.Parallel()
	problems, fields := requestProblems(reflect.TypeFor[alwaysSent]())
	if fields != 1 {
		t.Fatalf("the planted request has one optional field, the census found %d", fields)
	}
	if len(problems) == 0 {
		t.Fatal("the census reported nothing for a request that sends its optional field when it is unset")
	}
	if !strings.Contains(problems[0], "omitted shape carries the key opt = true") {
		t.Errorf("the census named the wrong condition: %s", problems[0])
	}
}
