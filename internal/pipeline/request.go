package pipeline

import (
	"context"
	"net/http"

	"github.com/yv1ing/SafeAgent/internal/classify"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
	"github.com/yv1ing/SafeAgent/internal/platform/metrics"
)

// Request is one client call, already read off the wire by the HTTP layer.
type Request struct {
	Kind model.Format
	// Operation is the endpoint family the transport addressed: generation for the completion
	// routes, and the matching auxiliary operation for count_tokens, models, model, responses
	// lifecycle, embeddings and moderations. The transport sets it per route; an empty value means
	// generation.
	Operation   classify.Operation
	Header      http.Header
	QueryKey    string
	Body        []byte
	Model       string
	ForceStream bool
}

// Writer is the transport the pipeline streams into; the HTTP layer adapts a response writer to it.
type Writer interface {
	Header() http.Header
	WriteHeader(status int)
	Write(data []byte) (int, error)
	Flush()
}

// Serve runs one client call end to end and writes the protocol-shaped response or error. Every
// path writes something: an admitted call ends in settle, a refused one in writeError.
func (pipeline *Pipeline) Serve(ctx context.Context, input Request, writer Writer) {
	metrics.Calls.Inc()
	metrics.InFlight.Inc()
	defer metrics.InFlight.Dec()
	if input.Operation != "" && input.Operation != classify.Generation {
		pipeline.WriteError(writer, input.Kind, internal("unsupported_operation", "This endpoint does not serve the requested operation."))
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	state, refusal := pipeline.admit(ctx, input, writer)
	if state != nil {
		defer state.guardSettlement()
	}
	if refusal != nil {
		pipeline.refuse(state, input.Kind, writer, refusal)
		return
	}
	state.registerInflight(cancel)
	defer pipeline.inflight.remove(state.recorder.Call().ID)
	defer state.release()
	state.run()
}
