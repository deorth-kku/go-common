package clog

import (
	"bytes"
	"io"
	"iter"
	"log/slog"
	"testing"
)

// goldenStruct must have exactly one field: struct->map conversion goes
// through maps.All (random order) into a group, so only single-key maps
// produce deterministic bytes. Multi-key group ordering is covered by
// goldenIter, which yields attrs in a fixed order.
type goldenStruct struct {
	N int
}

// goldenIter yields attrs in a fixed order so group output is deterministic.
func goldenIter() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		yield("x", 1)
		yield("y", "two")
		yield("z", []any{true})
	}
}

// writeGolden writes one record with deterministic data only:
// slices and iterators keep order, maps keep at most one key.
func writeGolden(w io.Writer, f Format) {
	opts := []SlogOption{
		SlogHideTime{},
		SlogMap{},
		SlogIter{},
		SlogSlice[any]{},
		SlogSlice[int]{},
		SlogStruct[goldenStruct]{},
	}
	logger := GetLogger(w, slog.LevelDebug, f.NewHandler, opts...)
	logger.Info("golden",
		"slice", []any{"a", 1, true},
		"ints", []int{1, 2, 3},
		"map", map[string]any{"k": map[string]any{"n": 1}},
		"iter", goldenIter(),
		"struct", goldenStruct{N: 42},
	)
}

// golden constants are the exact log bytes for writeGolden, captured from
// the pre-lazy-convert implementation to guarantee no output regression.
const (
	goldenDefault = `INFO golden slice.0=a slice.1=1 slice.2=true ints.0=1 ints.1=2 ints.2=3 map.k.n=1 iter.x=1 iter.y=two iter.z.0=true struct.N=42
`
	goldenText = `level=INFO msg=golden slice.0=a slice.1=1 slice.2=true ints.0=1 ints.1=2 ints.2=3 map.k.n=1 iter.x=1 iter.y=two iter.z.0=true struct.N=42
`
	goldenJSON = `{"level":"INFO","msg":"golden","slice":{"0":"a","1":1,"2":true},"ints":{"0":1,"1":2,"2":3},"map":{"k":{"n":1}},"iter":{"x":1,"y":"two","z":{"0":true}},"struct":{"N":42}}
`
)

func TestGoldenLogBytes(t *testing.T) {
	tests := []string{goldenDefault, goldenText, goldenJSON}
	for i, tt := range tests {
		format := Format(i)
		t.Run(format.String(), func(t *testing.T) {
			var buf bytes.Buffer
			writeGolden(&buf, format)
			if !bytes.Equal(buf.Bytes(), []byte(tt)) {
				t.Errorf("log bytes mismatch\n got:\n%s\nwant:\n%s", buf.String(), tt)
			}
		})
	}
}
