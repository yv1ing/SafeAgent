package stream

import (
	"github.com/yv1ing/SafeAgent/internal/llm/codec"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

func (session *Session) rawSafe(events []model.Event) bool {
	for _, event := range events {
		switch event.Kind {
		case model.EventMessageStart:
			if event.Meta != nil && event.Meta.ID != "" && !model.CompatibleResponseID(session.format, event.Meta.ID) {
				return false
			}
		case model.EventItemStart:
			if event.Item == nil || event.Item.Kind != model.ItemMessage {
				return false
			}
		case model.EventPartStart, model.EventPartStop:
			if event.Part == nil || !rawPart(event.Part.Kind) {
				return false
			}
		case model.EventPartDelta, model.EventItemStop, model.EventMessageDelta, model.EventMessageStop, model.EventPing:
		default:
			return false
		}
	}
	return true
}

// usageOnly reports a frame that carries nothing but a usage total, which a client that did not ask
// for stream usage must not receive. Only the shapes the protocols actually send are recognised: a
// Chat chunk whose choices are empty or carry no data, and a Messages message_delta whose delta
// carries no stop metadata. A message_delta that closes the message is terminal output, not usage.
func usageOnly(format model.Format, frame codec.Frame) bool {
	root, err := model.DecodeObject(frame.Data)
	if err != nil || root["usage"] == nil {
		return false
	}
	switch format {
	case model.Messages:
		kind := model.String(root["type"])
		if kind == "" {
			kind = frame.Event
		}
		if kind != "message_delta" {
			return false
		}
		delta := model.Object(root["delta"])
		return model.String(delta["stop_reason"]) == "" && model.String(delta["stop_sequence"]) == ""
	case model.Chat:
		choices, ok := root["choices"].([]any)
		if !ok {
			return false
		}
		for _, choice := range choices {
			entry := model.Object(choice)
			if delta := model.Object(entry["delta"]); len(delta) > 0 {
				return false
			}
			if model.String(entry["finish_reason"]) != "" {
				return false
			}
		}
		return true
	}
	return false
}

func rawPart(kind model.PartKind) bool {
	switch kind {
	case model.PartText, model.PartRefusal, model.PartReasoningText, model.PartReasoningSummary:
		return true
	}
	return false
}

func (session *Session) forwardRaw(events []model.Event, frame *codec.Frame) *model.Error {
	if frame == nil {
		session.switchCanonical()
		for _, event := range events {
			if failure := session.emit(event); failure != nil {
				return failure
			}
		}
		return nil
	}
	for _, event := range events {
		session.journal.Apply(event)
		switch event.Kind {
		case model.EventItemStart:
			session.rawItems++
		case model.EventPartStart:
			session.rawParts++
		}
	}
	terminal := false
	content := false
	indices := map[int]bool{}
	for _, event := range events {
		if event.Kind == model.EventMessageStop {
			terminal = true
		}
		if event.Kind == model.EventPartDelta && event.Delta != "" {
			content = true
			session.accumulateReview(event.Delta)
		}
		if event.ItemIndex >= 0 {
			indices[event.ItemIndex] = true
		}
	}
	if terminal && !session.journal.Content() {
		return nil
	}
	if terminal {
		if failure := session.ReviewNow(); failure != nil {
			return failure
		}
	}
	encoded, err := frame.Encode()
	if err != nil {
		return internalFailure()
	}
	if content {
		if session.reviewSettled() {
			session.firstToken()
		}
	}
	if failure := session.pass(encoded, indicesOf(indices)); failure != nil {
		return failure
	}
	if content && session.mayCommit() {
		session.commit()
	}
	if failure := session.reviewIfDue(false); failure != nil {
		return failure
	}
	if terminal {
		session.rawClosed = true
		session.stopped.Store(true)
	}
	return nil
}

func (session *Session) switchCanonical() {
	if !session.raw {
		return
	}
	session.raw = false
	if encoder, ok := session.encoder.(codec.Continuable); ok && session.rawItems > 0 {
		encoder.Resume(session.rawItems, session.rawParts)
	}
}
