// Package stream drives one canonical response stream from an upstream decoder to a client
// encoder. It owns the commit boundary, tool holds, redaction restoration, keepalive and the raw
// same-format fast path; policy and persistence enter through callbacks.
package stream

import (
	"bytes"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yv1ing/SafeAgent/internal/llm/codec"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

type Writer interface {
	Header() http.Header
	WriteHeader(status int)
	Write(data []byte) (int, error)
	Flush()
}

type Restorer interface {
	Push(text string) string
	Flush() string
}

type Restorers interface {
	Text() Restorer
	JSON() Restorer
}

// Gate judges one complete tool call. The call has not been released to the client yet; a non-nil
// failure drops the call and terminates the stream.
type Gate func(item model.Item) *model.Error

// ReviewInput is the leading streaming content held before the first byte is written.
type ReviewInput struct {
	Text      string
	Items     int
	ToolCalls int
}

// Review judges the leading window of a streaming response. A non-nil failure prevents the response
// from being committed, so the client receives a protocol error instead of a partial body.
type Review func(input ReviewInput) *model.Error

type Options struct {
	Encoder       codec.StreamEncoder
	Writer        Writer
	Journal       *model.Journal
	Restorers     Restorers
	Gate          Gate
	Review        Review
	ReviewBytes   int
	ReviewTimeout time.Duration
	ToolKinds     map[string]model.ToolKind
	Format        model.Format
	IncludeUsage  bool
	ResponseID    string
	ResponseModel string
	Raw           bool
	Keepalive     time.Duration
	HoldLimit     int
	OnFirstToken  func()
	// FailureEncoder builds a fresh encoder for a terminal error after StageComplete. The stream
	// encoder is already stopped at that point, so a new one is needed to replace staged success.
	FailureEncoder func() codec.StreamEncoder
}

type passthroughRestorers struct{}

func (passthroughRestorers) Text() Restorer { return passthroughRestorer{} }
func (passthroughRestorers) JSON() Restorer { return passthroughRestorer{} }

type passthroughRestorer struct{}

func (passthroughRestorer) Push(text string) string { return text }
func (passthroughRestorer) Flush() string           { return "" }

type partState struct {
	part     model.Part
	restorer Restorer
	build    bytes.Buffer
}

type itemState struct {
	item     model.Item
	wireKind model.ToolKind
	parts    map[int]*partState
	order    []int
	tool     bool
	judged   bool
}

type segment struct {
	held   bool
	items  map[int]bool
	frames bytes.Buffer
}

type Session struct {
	encoder        codec.StreamEncoder
	writer         Writer
	journal        *model.Journal
	restorers      Restorers
	gate           Gate
	review         Review
	reviewBytes    int
	reviewTimeout  time.Duration
	reviewText     strings.Builder
	reviewStarted  time.Time
	reviewed       bool
	toolItems      int
	toolKinds      map[string]model.ToolKind
	format         model.Format
	includeUsage   bool
	responseID     string
	responseModel  string
	raw            bool
	rawItems       int
	rawParts       int
	rawClosed      bool
	items          map[int]*itemState
	order          []int
	queue          []*segment
	queued         int
	holdLimit      int
	keepalive      time.Duration
	onFirstToken   func()
	failureEncoder func() codec.StreamEncoder
	buffer         bytes.Buffer
	bufferedItems  map[int]bool
	delivered      map[int]bool
	committed      bool
	terminalStaged bool
	staged         []byte
	stagedFailure  []byte
	stopped        atomic.Bool
	mu             sync.Mutex
	stopKeepalive  chan struct{}
	keepaliveOnce  sync.Once
}

func New(options Options) *Session {
	if options.Encoder == nil || options.Writer == nil {
		panic("stream: encoder and writer are required")
	}
	if options.Journal == nil {
		options.Journal = model.NewJournal()
	}
	if options.Restorers == nil {
		options.Restorers = passthroughRestorers{}
	}
	if options.ReviewBytes > 0 && options.Review != nil {
		if options.ReviewTimeout <= 0 {
			options.ReviewTimeout = 300 * time.Millisecond
		}
	} else {
		options.Review = nil
		options.ReviewBytes = 0
	}
	session := &Session{
		encoder: options.Encoder, writer: options.Writer, journal: options.Journal,
		restorers: options.Restorers, gate: options.Gate, review: options.Review,
		reviewBytes: options.ReviewBytes, reviewTimeout: options.ReviewTimeout,
		toolKinds: options.ToolKinds, format: options.Format, includeUsage: options.IncludeUsage,
		responseID: options.ResponseID, responseModel: options.ResponseModel, raw: options.Raw,
		items: map[int]*itemState{}, holdLimit: options.HoldLimit,
		bufferedItems: map[int]bool{}, delivered: map[int]bool{},
		keepalive: options.Keepalive, onFirstToken: options.OnFirstToken,
		failureEncoder: options.FailureEncoder,
		stopKeepalive:  make(chan struct{}),
	}
	if session.holdLimit <= 0 {
		session.holdLimit = 1 << 20
	}
	go session.keepaliveLoop()
	return session
}

func (session *Session) Committed() bool { return session.committed }

func (session *Session) Journal() *model.Journal { return session.journal }

func (session *Session) PruneUndelivered() {
	for index := range session.items {
		if !session.delivered[index] {
			session.journal.Remove(index)
		}
	}
}

func (session *Session) markDelivered(index int) {
	if index >= 0 {
		session.delivered[index] = true
	}
}

func indicesOf(items map[int]bool) []int {
	indices := make([]int, 0, len(items))
	for index := range items {
		indices = append(indices, index)
	}
	return indices
}
