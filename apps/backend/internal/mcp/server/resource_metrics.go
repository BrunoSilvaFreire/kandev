// Resource-channel refusal counters. The labels are a closed set (see
// subscription_interceptor.go), so a refusal reason can never grow an unbounded
// dimension.
package mcp

import "expvar"

// resourceSubscribeDeniedTotal counts task-resource subscribe refusals by rule.
var resourceSubscribeDeniedTotal = expvar.NewMap("mcp_resource_subscribe_denied_total")

func recordResourceSubscribeDenied(rule string) {
	resourceSubscribeDeniedTotal.Add("rule="+rule, 1)
}
