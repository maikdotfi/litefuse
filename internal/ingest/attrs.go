package ingest

import (
	"encoding/hex"
	"strconv"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
)

// anyToValue converts an OTLP AnyValue to a plain Go value (string, int64,
// float64, bool, []any, map[string]any) for JSON marshalling / display.
func anyToValue(v *commonpb.AnyValue) any {
	if v == nil {
		return nil
	}
	switch v.Value.(type) {
	case *commonpb.AnyValue_StringValue:
		return v.GetStringValue()
	case *commonpb.AnyValue_BoolValue:
		return v.GetBoolValue()
	case *commonpb.AnyValue_IntValue:
		return v.GetIntValue()
	case *commonpb.AnyValue_DoubleValue:
		return v.GetDoubleValue()
	case *commonpb.AnyValue_ArrayValue:
		arr := v.GetArrayValue().GetValues()
		out := make([]any, 0, len(arr))
		for _, e := range arr {
			out = append(out, anyToValue(e))
		}
		return out
	case *commonpb.AnyValue_KvlistValue:
		kvs := v.GetKvlistValue().GetValues()
		out := make(map[string]any, len(kvs))
		for _, kv := range kvs {
			out[kv.Key] = anyToValue(kv.Value)
		}
		return out
	case *commonpb.AnyValue_BytesValue:
		return hex.EncodeToString(v.GetBytesValue())
	default:
		return nil
	}
}

// attrs is a flattened, typed view of a span's attributes. Order is not
// preserved; callers look up by key.
type attrs map[string]any

// flatten builds an attrs map from OTLP KeyValues. Later keys win on collision.
func flatten(kvs []*commonpb.KeyValue) attrs {
	a := make(attrs, len(kvs))
	for _, kv := range kvs {
		if kv == nil {
			continue
		}
		a[kv.Key] = anyToValue(kv.Value)
	}
	return a
}

// str returns the attribute as a string ("" if absent). Numbers and bools are
// stringified so callers can treat heterogeneously-typed attrs uniformly.
func (a attrs) str(key string) string {
	v, ok := a[key]
	if !ok {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	default:
		return ""
	}
}

// firstStr returns the first non-empty string among the given keys.
func (a attrs) firstStr(keys ...string) string {
	for _, k := range keys {
		if s := a.str(k); s != "" {
			return s
		}
	}
	return ""
}

// int64 returns the attribute as an int64, with ok=false if absent/unparseable.
func (a attrs) int64(key string) (int64, bool) {
	v, ok := a[key]
	if !ok {
		return 0, false
	}
	switch t := v.(type) {
	case int64:
		return t, true
	case float64:
		return int64(t), true
	case string:
		n, err := strconv.ParseInt(t, 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

// float64 returns the attribute as a float64, with ok=false if absent.
func (a attrs) float64(key string) (float64, bool) {
	v, ok := a[key]
	if !ok {
		return 0, false
	}
	switch t := v.(type) {
	case float64:
		return t, true
	case int64:
		return float64(t), true
	case string:
		f, err := strconv.ParseFloat(t, 64)
		return f, err == nil
	default:
		return 0, false
	}
}

// hexID renders an OTel id (raw bytes) as lowercase hex.
func hexID(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return hex.EncodeToString(b)
}
