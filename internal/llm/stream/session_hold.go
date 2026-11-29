package stream

import (
	"net/http"

	"github.com/yv1ing/SafeAgent/internal/llm/codec"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

func (session *Session) encode(event model.Event, index int) *model.Error {
	if failure := session.reviewIfDue(false); failure != nil {
		return failure
	}
	held := session.willHold(index)
	if event.IsContent() && !held && session.reviewSettled() {
		session.firstToken()
	}
	frames, losses, err := session.encoder.Encode(event)
	session.journal.Apply(model.Event{Losses: losses})
	if err != nil {
		return internalFailure()
	}
	if event.IsContent() && !held {
		if failure := session.passFrames(frames, index, false); failure != nil {
			return failure
		}
		if failure := session.reviewIfDue(false); failure != nil {
			return failure
		}
		if session.mayCommit() {
			session.commit()
		}
		return nil
	}
	return session.passFrames(frames, index, held)
}

func (session *Session) willHold(index int) bool {
	if index < 0 {
		return false
	}
	state := session.items[index]
	return state != nil && state.tool && !state.judged
}

func (session *Session) passFrames(frames []codec.Frame, index int, held bool) *model.Error {
	for _, frame := range frames {
		encoded, err := frame.Encode()
		if err != nil {
			return internalFailure()
		}
		if held || len(session.queue) > 0 {
			if failure := session.enqueue(index, held, encoded); failure != nil {
				return failure
			}
			continue
		}
		if failure := session.pass(encoded, []int{index}); failure != nil {
			return failure
		}
	}
	return nil
}

func (session *Session) enqueue(index int, held bool, encoded []byte) *model.Error {
	var target *segment
	if held {
		for _, segment := range session.queue {
			if segment.held && segment.items[index] {
				target = segment
				break
			}
		}
	} else if len(session.queue) > 0 && !session.queue[len(session.queue)-1].held {
		target = session.queue[len(session.queue)-1]
	}
	if target == nil {
		target = &segment{held: held, items: map[int]bool{}}
		session.queue = append(session.queue, target)
	}
	if index >= 0 {
		target.items[index] = true
	}
	if held || session.heldQueued() {
		if session.holdLimit > 0 && session.queued+len(encoded) > session.holdLimit {
			return failure("upstream_failure", model.ClassRejected, "tool_call_too_large", "The tool call exceeded the buffering limit before the policy verdict.", http.StatusRequestEntityTooLarge)
		}
		session.queued += len(encoded)
	}
	target.frames.Write(encoded)
	return nil
}

func (session *Session) heldQueued() bool {
	for _, segment := range session.queue {
		if segment.held {
			return true
		}
	}
	return false
}

// release drops every queued frame of a judged item and flushes what no longer waits on a verdict.
func (session *Session) release(index int) *model.Error {
	for _, segment := range session.queue {
		if segment.held && segment.items[index] {
			segment.held = false
		}
	}
	return session.drain()
}

// discard removes every queued frame of a rejected item and keeps the following frames.
func (session *Session) discard(index int) {
	kept := make([]*segment, 0, len(session.queue))
	for _, segment := range session.queue {
		if segment.held && segment.items[index] {
			if session.queued >= segment.frames.Len() {
				session.queued -= segment.frames.Len()
			}
			continue
		}
		kept = append(kept, segment)
	}
	session.queue = kept
}

func (session *Session) drain() *model.Error {
	for len(session.queue) > 0 {
		head := session.queue[0]
		if head.held {
			break
		}
		session.queue = session.queue[1:]
		if session.queued >= head.frames.Len() {
			session.queued -= head.frames.Len()
		}
		if failure := session.pass(head.frames.Bytes(), indicesOf(head.items)); failure != nil {
			return failure
		}
		if session.mayCommit() {
			session.commit()
		}
	}
	return session.reviewIfDue(false)
}

func (session *Session) pass(encoded []byte, items []int) *model.Error {
	if !session.committed {
		session.buffer.Write(encoded)
		for _, index := range items {
			if index >= 0 {
				session.bufferedItems[index] = true
			}
		}
		return nil
	}
	return session.send(encoded, items)
}

func (session *Session) send(encoded []byte, items []int) *model.Error {
	session.mu.Lock()
	defer session.mu.Unlock()
	if _, err := session.writer.Write(encoded); err != nil {
		return cancelledFailure()
	}
	session.writer.Flush()
	for _, index := range items {
		session.markDelivered(index)
	}
	return nil
}
