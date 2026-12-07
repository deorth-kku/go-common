package clog

import (
	"context"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"maps"
	"os"
	"strconv"

	cstructs "github.com/deorth-kku/go-common/datatypes/structs"
	citer "github.com/deorth-kku/go-common/iter"
)

func SetRaw(f io.Writer, lv slog.Level, format Format, opts ...SlogOption) {
	slog.SetDefault(GetLogger(f, lv, format.NewHandler, opts...))
}

func Set(file string, level string, format string, opts ...SlogOption) (err error) {
	var f *os.File
	if file == "" {
		f = os.Stderr
	} else {
		f, err = os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0666)
		if err != nil {
			return
		}
	}
	var lv slog.Level
	err = lv.UnmarshalText([]byte(level))
	if err != nil {
		return
	}
	fm, err := ParseFormat(format)
	if err != nil {
		return
	}
	SetRaw(f, lv, fm, opts...)
	return
}

type SlogOption interface {
	SetOption(opts *slog.HandlerOptions)
}

type replaceAttr = func(groups []string, attr slog.Attr) slog.Attr

func JoinReplaceAttr(a replaceAttr, b replaceAttr) replaceAttr {
	if a == nil && b == nil {
		return nil
	}
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	return func(groups []string, attr slog.Attr) slog.Attr {
		attr = a(groups, attr)
		attr = b(groups, attr)
		return attr
	}
}

type SlogAddSource struct{}

func (SlogAddSource) SetOption(opts *slog.HandlerOptions) {
	opts.AddSource = true
}

type SlogAddSourceFunc struct {
	Func func() bool
}

func (s SlogAddSourceFunc) removeSource(groups []string, attr slog.Attr) slog.Attr {
	if len(groups) == 0 && attr.Key == slog.SourceKey && !s.Func() {
		return slog.Attr{}
	}
	return attr
}

func (s SlogAddSourceFunc) SetOption(opts *slog.HandlerOptions) {
	opts.AddSource = true
	opts.ReplaceAttr = JoinReplaceAttr(opts.ReplaceAttr, s.removeSource)
}

type SlogHideTime struct{}

func remove_time(groups []string, attr slog.Attr) slog.Attr {
	if len(groups) == 0 && attr.Key == slog.TimeKey {
		return slog.Attr{}
	}
	return attr
}

func (SlogHideTime) SetOption(opts *slog.HandlerOptions) {
	opts.ReplaceAttr = JoinReplaceAttr(opts.ReplaceAttr, remove_time)
}

type SlogQuoteAttr struct {
	Key    string
	Prefix string
	Suffix string
}

func (s SlogQuoteAttr) quote_attr(groups []string, attr slog.Attr) slog.Attr {
	if len(groups) == 0 && attr.Key == s.Key {
		return slog.String(s.Key, s.Prefix+attr.Value.String()+s.Suffix)
	}
	return attr
}

func (s SlogQuoteAttr) SetOption(opts *slog.HandlerOptions) {
	opts.ReplaceAttr = JoinReplaceAttr(opts.ReplaceAttr, s.quote_attr)
}

type SlogMap struct{}

func convert_map(_ []string, attr slog.Attr) slog.Attr {
	m, ok := attr.Value.Any().(map[string]any)
	if ok {
		attr.Value = slog.AnyValue(ToMapValuer(m))
	}
	return attr
}

func (SlogMap) SetOption(opts *slog.HandlerOptions) {
	opts.ReplaceAttr = JoinReplaceAttr(opts.ReplaceAttr, convert_map)
}

func (SlogMap) SetHander(_ io.Writer, _ *slog.HandlerOptions) slog.Handler {
	return nil
}

// SlogIter converts iter.Seq2[string, any] attributes into log groups
// lazily. The wrapped iterator must be reusable (LogValue may run it more
// than once); one-shot iterators should be collected into a map by the
// caller first.
type SlogIter struct{}

func convert_iter(_ []string, attr slog.Attr) slog.Attr {
	switch it := attr.Value.Any().(type) {
	case iter.Seq2[string, any]:
		attr.Value = slog.AnyValue(ToIter2Valuer(it))
	case citer.Seq2[string, any]:
		attr.Value = slog.AnyValue(ToIter2Valuer(it))
	}
	return attr
}

func (SlogIter) SetOption(opts *slog.HandlerOptions) {
	opts.ReplaceAttr = JoinReplaceAttr(opts.ReplaceAttr, convert_iter)
}

type SlogStruct[T any] struct{}

func (SlogStruct[T]) convert_struct(_ []string, attr slog.Attr) slog.Attr {
	a := attr.Value.Any()
	if _, ok := a.(T); ok {
		attr.Value = slog.AnyValue(ToStructValuer(a))
	}
	return attr
}

func (s SlogStruct[T]) SetOption(opts *slog.HandlerOptions) {
	opts.ReplaceAttr = JoinReplaceAttr(opts.ReplaceAttr, s.convert_struct)
}

type SlogSlice[T any] struct{}

func sliceconv[Slice ~[]E, E any](s Slice) citer.Seq2[string, any] {
	return func(yield citer.Yield2[string, any]) {
		for i, v := range s {
			if !yield(strconv.Itoa(i), v) {
				return
			}
		}
	}
}

func (SlogSlice[T]) convert_slice(_ []string, attr slog.Attr) slog.Attr {
	a := attr.Value.Any()
	if sli, ok := a.([]T); ok {
		attr.Value = slog.AnyValue(SliceValuer[T](sli))
	}
	return attr
}

func (s SlogSlice[T]) SetOption(opts *slog.HandlerOptions) {
	opts.ReplaceAttr = JoinReplaceAttr(opts.ReplaceAttr, s.convert_slice)
}

type AntsLogger struct {
	*slog.Logger // log to logger
	slog.Leveler // log to level (ants does write with level, you must specify herer)
}

func (al AntsLogger) Printf(format string, args ...any) {
	if al.Logger == nil {
		al.Logger = slog.Default()
	}
	if al.Leveler == nil {
		al.Leveler = slog.LevelInfo
	}
	al.Logger.Log(context.Background(), al.Leveler.Level(), fmt.Sprintf(format, args...))
}

// actually, ants only print log when worker panic, so this is not very useful
var AntsSlogger = AntsLogger{nil, slog.LevelDebug}

func Iter2Group[K ~string, V any](it citer.Seq2[K, V]) slog.Value {
	return Iter2GroupHint(it, 0)
}

func Iter2GroupHint[K ~string, V any](it citer.Seq2[K, V], hint int) slog.Value {
	values := make([]slog.Attr, 0, hint)
	for k, v := range it {
		switch tv := any(v).(type) {
		case map[string]any:
			values = append(values, slog.Any(string(k), ToMapValuer(tv)))
		case []any:
			values = append(values, slog.Any(string(k), ToSliceValuer(tv)))
		case citer.Seq2[string, any]:
			values = append(values, slog.Any(string(k), ToIter2Valuer(tv)))
		case iter.Seq2[string, any]:
			values = append(values, slog.Any(string(k), ToIter2Valuer(tv)))
		case citer.Ranger2[string, any]:
			values = append(values, slog.Any(string(k), ToIter2Valuer(tv.Range)))
		default:
			values = append(values, slog.Any(string(k), v))
		}
	}
	return slog.GroupValue(values...)
}

func Map2Group[K ~string, V any](m map[K]V) slog.Value {
	return Iter2GroupHint(maps.All(m), len(m))
}

type SliceValuer[T any] []T

func (v SliceValuer[T]) LogValue() slog.Value {
	return Iter2GroupHint(sliceconv(v), len(v))
}

type MapValuer[K ~string, V any] map[K]V

func (v MapValuer[K, V]) LogValue() slog.Value {
	return Map2Group(v)
}

// Iter2Valuer defers iteration until the value is logged, so the iterator
// MUST be reusable: LogValue may be called more than once (e.g. multiple
// handlers, WithAttrs), and a one-shot iterator would yield empty output
// after the first call. If your iterator can only be consumed once,
// collect it into a map first (e.g. maps.Clone or build a map[string]any)
// and pass the map instead.
type Iter2Valuer[K ~string, V any] iter.Seq2[K, V]

func (v Iter2Valuer[K, V]) LogValue() slog.Value {
	return Iter2Group(v)
}

type StructValuer[T any] struct {
	v T
}

func (s StructValuer[T]) LogValue() slog.Value {
	return ToMapValuer(cstructs.MustToMap(s.v)).LogValue()
}

var (
	_ slog.LogValuer = SliceValuer[any](nil)
	_ slog.LogValuer = MapValuer[string, any](nil)
	_ slog.LogValuer = Iter2Valuer[string, any](nil)
	_ slog.LogValuer = StructValuer[any]{}
)

func ToSliceValuer[S ~[]T, T any](v S) SliceValuer[T] {
	return SliceValuer[T](v)
}

func ToMapValuer[K ~string, V any](m map[K]V) MapValuer[K, V] {
	return MapValuer[K, V](m)
}

// ToIter2Valuer wraps it as a lazy LogValuer. it must be reusable:
// LogValue may be called multiple times, and a one-shot iterator would
// produce empty output after its first consumption. Collect into a map
// first if the iterator cannot be restarted.
func ToIter2Valuer[K ~string, V any](it iter.Seq2[K, V]) Iter2Valuer[K, V] {
	return Iter2Valuer[K, V](it)
}

func ToStructValuer[T any](v T) StructValuer[T] {
	return StructValuer[T]{v: v}
}
