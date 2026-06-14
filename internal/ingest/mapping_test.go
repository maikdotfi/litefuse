package ingest

import (
	"testing"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

func kvStr(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}
func kvInt(k string, v int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}}
}
func kvDouble(k string, v float64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: v}}}
}

func TestMapRequest(t *testing.T) {
	traceID := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	rootID := []byte{1, 1, 1, 1, 1, 1, 1, 1}
	genID := []byte{2, 2, 2, 2, 2, 2, 2, 2}

	req := &coltracepb.ExportTraceServiceRequest{
		ResourceSpans: []*tracepb.ResourceSpans{{
			Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{kvStr("service.name", "demo")}},
			ScopeSpans: []*tracepb.ScopeSpans{{
				Spans: []*tracepb.Span{
					{
						TraceId: traceID, SpanId: rootID, Name: "chat-pipeline",
						StartTimeUnixNano: 1000, EndTimeUnixNano: 5000,
						Attributes: []*commonpb.KeyValue{
							kvStr("langfuse.user.id", "u-42"),
							kvStr("session.id", "s-7"),
							kvStr("langfuse.trace.tags", "prod,beta"),
						},
						Status: &tracepb.Status{Code: tracepb.Status_STATUS_CODE_OK},
					},
					{
						TraceId: traceID, SpanId: genID, ParentSpanId: rootID, Name: "openai.chat",
						StartTimeUnixNano: 2000, EndTimeUnixNano: 4000,
						Attributes: []*commonpb.KeyValue{
							kvStr("gen_ai.request.model", "gpt-4o"),
							kvDouble("gen_ai.request.temperature", 0.7),
							kvInt("gen_ai.usage.input_tokens", 100),
							kvInt("gen_ai.usage.output_tokens", 50),
							kvStr("gen_ai.prompt.0.role", "user"),
							kvStr("gen_ai.prompt.0.content", "hello"),
							kvStr("gen_ai.completion.0.role", "assistant"),
							kvStr("gen_ai.completion.0.content", "hi there"),
							kvStr("custom.thing", "keep-me"),
						},
						Status: &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: "boom"},
					},
				},
			}},
		}},
	}

	pricing := &Pricing{byName: map[string]Price{"gpt-4o": {InputPer1k: 5, OutputPer1k: 15}}}
	traces, obs := MapRequest(req, pricing)

	if len(traces) != 1 {
		t.Fatalf("want 1 trace, got %d", len(traces))
	}
	tr := traces[0]
	if tr.Name != "chat-pipeline" || tr.UserID != "u-42" || tr.SessionID != "s-7" {
		t.Errorf("trace identity wrong: %+v", tr)
	}
	if tr.StartTime != 1000 || !tr.EndTime.Valid || tr.EndTime.Int64 != 5000 {
		t.Errorf("trace times wrong: start=%d end=%v", tr.StartTime, tr.EndTime)
	}
	if tr.Tags != `["prod","beta"]` {
		t.Errorf("tags wrong: %q", tr.Tags)
	}

	if len(obs) != 2 {
		t.Fatalf("want 2 observations, got %d", len(obs))
	}
	for _, o := range obs {
		if o.Type == "generation" {
			if o.Model.String != "gpt-4o" {
				t.Errorf("model wrong: %q", o.Model.String)
			}
			if o.InputTokens.Int64 != 100 || o.OutputTokens.Int64 != 50 {
				t.Errorf("tokens wrong: %v %v", o.InputTokens, o.OutputTokens)
			}
			// cost = 100/1000*5 + 50/1000*15 = 0.5 + 0.75 = 1.25
			if !o.Cost.Valid || o.Cost.Float64 != 1.25 {
				t.Errorf("cost wrong: %v", o.Cost)
			}
			if o.Status.String != "error" || o.StatusMsg.String != "boom" {
				t.Errorf("status wrong: %v %v", o.Status, o.StatusMsg)
			}
			if o.Input.String != `[{"content":"hello","role":"user"}]` {
				t.Errorf("input wrong: %q", o.Input.String)
			}
			if o.Output.String != `[{"content":"hi there","role":"assistant"}]` {
				t.Errorf("output wrong: %q", o.Output.String)
			}
			if o.ModelParams.String != `{"temperature":0.7}` {
				t.Errorf("model_params wrong: %q", o.ModelParams.String)
			}
			if o.Metadata.String != `{"custom.thing":"keep-me"}` {
				t.Errorf("metadata wrong: %q", o.Metadata.String)
			}
		}
	}
}
