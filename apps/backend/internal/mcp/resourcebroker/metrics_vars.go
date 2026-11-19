// Package-level expvar counters for the MCP resource channel, following the
// convention used by internal/workflow/signalmetrics: one map per metric with
// "key=value" label strings, so a downstream Prometheus translation splits on
// the same delimiter.
package resourcebroker

import "expvar"

// resourceNotifyTotal counts one fan-out attempt per delivery surface. It is not
// a count of delivered frames: a surface with no subscribers still records one
// attempt, and per-session drops are reported by the drop counter.
var resourceNotifyTotal = expvar.NewMap("mcp_resource_notify_total")

// resourceDropTotal counts notifications that did not reach a subscriber,
// labelled by why:
//
//   - queue_full: the broker's bounded queue refused the event;
//   - subscriber_full: a subscribed session's channel was full or closed;
//   - worker_timeout: the delivery call did not complete (deadline or error).
var resourceDropTotal = expvar.NewMap("mcp_resource_drop_total")

func recordNotify(surface string) {
	resourceNotifyTotal.Add("surface="+surface, 1)
}

func recordDrop(reason string, count int) {
	if count <= 0 {
		return
	}
	resourceDropTotal.Add("reason="+reason, int64(count))
}
