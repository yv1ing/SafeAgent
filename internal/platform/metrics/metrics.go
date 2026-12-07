// Package metrics exposes the process counters an operator needs to tell a healthy gateway from a
// silently failing one. The endpoint is separate from the API listener and reads expvar directly.
package metrics

import (
	"expvar"
	"net/http"
	"runtime"
	"sync/atomic"
)

// Counter is a monotonically increasing process counter.
type Counter struct{ value atomic.Int64 }

func NewCounter(name string) *Counter {
	counter := &Counter{}
	expvar.Publish(name, expvar.Func(func() any { return counter.value.Load() }))
	return counter
}

func (counter *Counter) Inc() { counter.value.Add(1) }

func (counter *Counter) Add(delta int64) { counter.value.Add(delta) }

// Gauge is a process value that moves in both directions, such as the number of calls in flight.
type Gauge struct{ value atomic.Int64 }

func NewGauge(name string) *Gauge {
	gauge := &Gauge{}
	expvar.Publish(name, expvar.Func(func() any { return gauge.value.Load() }))
	return gauge
}

func (gauge *Gauge) Inc() { gauge.value.Add(1) }

func (gauge *Gauge) Dec() { gauge.value.Add(-1) }

func (gauge *Gauge) Set(value int64) { gauge.value.Store(value) }

var (
	// Calls counts every call that entered the pipeline, including calls refused before a record.
	Calls            = NewCounter("safeagent_calls_total")
	Blocked          = NewCounter("safeagent_blocked_total")
	GateDecisions    = NewCounter("safeagent_gate_decisions_total")
	AuditFailures    = NewCounter("safeagent_audit_failures_total")
	UpstreamAttempts = NewCounter("safeagent_upstream_attempts_total")
	// Lineage counters describe the online attribution decisions and their cost.
	LineageAssignments     = NewCounter("safeagent_lineage_assignments_total")
	LineageResolved        = NewCounter("safeagent_lineage_resolved_total")
	LineageUnresolved      = NewCounter("safeagent_lineage_unresolved_total")
	LineageCorrections     = NewCounter("safeagent_lineage_corrections_total")
	LineageResolutionNanos = NewCounter("safeagent_lineage_resolution_nanoseconds_total")
	// InFlight is the number of calls currently inside the pipeline.
	InFlight = NewGauge("safeagent_in_flight")
)

func init() {
	expvar.Publish("safeagent_goroutines", expvar.Func(func() any { return runtime.NumGoroutine() }))
}

func Handler() http.Handler { return expvar.Handler() }
