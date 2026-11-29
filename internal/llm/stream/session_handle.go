package stream

import (
	"github.com/yv1ing/SafeAgent/internal/llm/codec"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

// Handle applies one upstream frame. frame is the raw SSE frame when raw pass-through may apply;
// events are the decoded shadow events for the same frame.
func (session *Session) Handle(events []model.Event, frame *codec.Frame) *model.Error {
	if session.stopped.Load() {
		return nil
	}
	if session.raw {
		if len(events) == 0 {
			if frame != nil && usageOnly(session.format, *frame) {
				if !session.includeUsage {
					return nil
				}
				encoded, err := frame.Encode()
				if err != nil {
					return internalFailure()
				}
				return session.pass(encoded, nil)
			}
			session.switchCanonical()
			return nil
		}
		if session.rawSafe(events) {
			return session.forwardRaw(events, frame)
		}
		session.switchCanonical()
	}
	for index := range events {
		session.adoptMeta(&events[index])
	}
	for _, event := range events {
		if failure := session.emit(event); failure != nil {
			return failure
		}
	}
	return nil
}
