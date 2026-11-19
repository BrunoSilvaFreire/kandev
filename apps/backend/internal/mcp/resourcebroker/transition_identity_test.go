package resourcebroker

import (
	"encoding/json"
	"testing"
)

// The coalescing key must survive every shape the event payload arrives in.
// Production publishes models.Task.WorkflowStepTransitionID as an int64; a JSON
// round-tripping bus (NATS) delivers it as a float64; older or test payloads may
// carry a string. Reading only one of those shapes is how a real move stopped
// coalescing while string fixtures still passed.
func TestTransitionIdentityAcceptsProducerAndBusShapes(t *testing.T) {
	cases := []struct {
		name  string
		value interface{}
		want  string
	}{
		{name: "int64 ledger id", value: int64(8123), want: "8123"},
		{name: "int", value: 8123, want: "8123"},
		{name: "int32", value: int32(8123), want: "8123"},
		{name: "uint64", value: uint64(8123), want: "8123"},
		{name: "float64 from JSON", value: float64(8123), want: "8123"},
		{name: "json.Number", value: json.Number("8123"), want: "8123"},
		{name: "string", value: " 8123 ", want: "8123"},
		{name: "zero int64", value: int64(0), want: ""},
		{name: "zero float64", value: float64(0), want: ""},
		{name: "empty string", value: "", want: ""},
		{name: "absent", value: nil, want: ""},
		{name: "fractional float", value: 1.5, want: ""},
		{name: "unexpected shape", value: struct{}{}, want: ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			data := map[string]interface{}{}
			if testCase.value != nil {
				data["step_transition_id"] = testCase.value
			}
			if got := transitionIdentity(data); got != testCase.want {
				t.Fatalf("transitionIdentity(%#v) = %q, want %q", testCase.value, got, testCase.want)
			}
		})
	}
}
