package stream

import (
	"bytes"
	"net/http"
	"time"

	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

func (session *Session) commit() {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.committed {
		return
	}
	session.committed = true
	if session.review != nil && !session.reviewed && session.reviewText.Len() == 0 {
		session.reviewed = true
	}
	header := session.writer.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Accel-Buffering", "no")
	session.writer.WriteHeader(http.StatusOK)
	written := true
	if session.buffer.Len() > 0 {
		if _, err := session.writer.Write(session.buffer.Bytes()); err != nil {
			written = false
		}
		session.buffer.Reset()
	}
	if written {
		for index := range session.bufferedItems {
			session.markDelivered(index)
		}
	}
	session.bufferedItems = map[int]bool{}
	session.writer.Flush()
}

func (session *Session) firstToken() {
	if session.onFirstToken != nil {
		session.onFirstToken()
	}
}

func (session *Session) keepaliveLoop() {
	if session.keepalive <= 0 || session.format == model.Gemini {
		return
	}
	ticker := time.NewTicker(session.keepalive)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			session.mu.Lock()
			if !session.committed || session.stopped.Load() {
				session.mu.Unlock()
				continue
			}
			if session.format == model.Messages {
				_, _ = session.writer.Write([]byte("event: ping\ndata: {\"type\": \"ping\"}\n\n"))
			} else {
				_, _ = session.writer.Write([]byte(": keepalive\n\n"))
			}
			session.writer.Flush()
			session.mu.Unlock()
		case <-session.stopKeepalive:
			return
		}
	}
}

// StageComplete encodes the terminal frames before the call is sealed, so their conversion losses
// are part of the audit record. The bytes are written after the seal.
func (session *Session) StageComplete() error {
	if session.terminalStaged || session.rawClosed {
		return nil
	}
	session.terminalStaged = true
	var buffer bytes.Buffer
	events := []model.Event{{Kind: model.EventMessageDelta, Usage: session.journal.Usage(), Finish: finishOf(session.journal), Failure: session.journal.Failure()}, {Kind: model.EventMessageStop}}
	for _, event := range events {
		frames, losses, err := session.encoder.Encode(event)
		session.journal.Apply(model.Event{Losses: losses})
		if err != nil {
			return err
		}
		for _, frame := range frames {
			encoded, err := frame.Encode()
			if err != nil {
				return err
			}
			buffer.Write(encoded)
		}
	}
	trailing, losses, err := session.encoder.Finish()
	session.journal.Apply(model.Event{Losses: losses})
	if err != nil {
		return err
	}
	for _, frame := range trailing {
		encoded, err := frame.Encode()
		if err != nil {
			return err
		}
		buffer.Write(encoded)
	}
	session.staged = buffer.Bytes()
	return nil
}

func finishOf(journal *model.Journal) *model.Finish {
	finish := journal.Finish()
	return &finish
}

// StageFailure encodes a protocol-native error frame for an already committed stream. It replaces a
// staged success when settlement fails after StageComplete.
func (session *Session) StageFailure(failure *model.Error) {
	if session.rawClosed || !session.committed {
		return
	}
	encoder := session.encoder
	if session.terminalStaged {
		if session.failureEncoder == nil {
			return
		}
		encoder = session.failureEncoder()
		if encoder == nil {
			return
		}
	}
	session.terminalStaged = true
	session.staged = nil
	frames, losses, err := encoder.Fail(failure)
	session.journal.Apply(model.Event{Losses: losses})
	if err != nil {
		return
	}
	var buffer bytes.Buffer
	for _, frame := range frames {
		encoded, err := frame.Encode()
		if err != nil {
			return
		}
		buffer.Write(encoded)
	}
	session.stagedFailure = buffer.Bytes()
}

// WriteStaged writes terminal frames that were encoded before settlement. The audit record is
// already durable; a write failure means the client went away and is returned for logging.
func (session *Session) WriteStaged() error {
	defer session.Close()
	var firstErr error
	if len(session.staged) > 0 {
		if !session.committed {
			session.commit()
		}
		if err := session.send(session.staged, nil); err != nil {
			firstErr = err
		}
		session.staged = nil
	}
	if len(session.stagedFailure) > 0 {
		if !session.committed {
			session.commit()
		}
		if err := session.send(session.stagedFailure, nil); err != nil && firstErr == nil {
			firstErr = err
		}
		session.stagedFailure = nil
	}
	return firstErr
}

func (session *Session) Close() {
	session.keepaliveOnce.Do(func() { close(session.stopKeepalive) })
}

func stripItemContent(item model.Item) model.Item {
	clone := item.Clone()
	for index := range clone.Parts {
		clone.Parts[index] = model.WithStreamedContent(clone.Parts[index], "")
	}
	if clone.ToolCall != nil {
		clone.ToolCall.Arguments = ""
	}
	return clone
}

func internalFailure() *model.Error {
	return &model.Error{Kind: "internal", Class: model.ClassInternal, Code: "encode_failed", Message: "The response could not be encoded.", Status: http.StatusInternalServerError}
}

func cancelledFailure() *model.Error {
	return &model.Error{Kind: "timeout", Class: model.ClassCancelled, Code: "client_cancelled", Message: "The client canceled the request.", Status: 499}
}

func failure(kind string, class model.FailureClass, code, message string, status int) *model.Error {
	return &model.Error{Kind: kind, Class: class, Code: code, Message: message, Status: status}
}
