// Package metrics exposes the process counters an operator needs to tell a healthy gateway from a
// silently failing one. The endpoint is separate from the API listener and reads expvar directly.
package metrics

import (
	"expvar"
	"net/http"
	"sync/atomic"
)

type Counter struct{ value atomic.Int64 }

func NewCounter(name string) *Counter {
	counter := &Counter{}
	expvar.Publish(name, expvar.Func(func() any { return counter.value.Load() }))
	return counter
}

func (counter *Counter) Inc() { counter.value.Add(1) }

func (counter *Counter) Add(delta int64) { counter.value.Add(delta) }

var (
	Calls            = NewCounter("safeagent_calls_total")
	Blocked          = NewCounter("safeagent_blocked_total")
	GateDecisions    = NewCounter("safeagent_gate_decisions_total")
	AuditFailures    = NewCounter("safeagent_audit_failures_total")
	UpstreamAttempts = NewCounter("safeagent_upstream_attempts_total")
)

func Handler() http.Handler { return expvar.Handler() }
