package stream

import (
	"encoding/json"
	"sort"

	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

func (session *Session) adoptMeta(event *model.Event) {
	if event.Meta == nil {
		return
	}
	meta := *event.Meta
	meta.ID = session.responseID
	meta.Model = session.responseModel
	event.Meta = &meta
}

func (session *Session) emit(event model.Event) *model.Error {
	switch event.Kind {
	case model.EventMessageStart:
		if event.Meta != nil {
			session.journal.SetMeta(*event.Meta)
		}
		session.journal.Apply(event)
		return session.encode(event, -1)
	case model.EventItemStart:
		if event.Item == nil {
			return nil
		}
		state := &itemState{item: stripItemContent(*event.Item), parts: map[int]*partState{}}
		call := state.item.Kind == model.ItemToolCall || state.item.Kind == model.ItemServerToolCall
		state.tool = call || state.item.Kind == model.ItemServerToolResult
		if call {
			session.toolItems++
		}
		if state.item.ToolCall != nil {
			state.wireKind = state.item.ToolCall.Kind
			if session.toolKinds[state.item.ToolCall.Name] == model.ToolCustom && (session.format == model.Chat || session.format == model.Responses) {
				state.item.ToolCall.Kind = model.ToolCustom
			}
		}
		session.items[event.ItemIndex] = state
		session.order = append(session.order, event.ItemIndex)
		event.Item = &state.item
		session.journal.Apply(event)
		return session.encode(event, event.ItemIndex)
	case model.EventPartStart:
		state := session.items[event.ItemIndex]
		if state == nil || event.Part == nil {
			return nil
		}
		part := &partState{part: model.WithStreamedContent(*event.Part, "")}
		switch part.part.Kind {
		case model.PartToolArguments:
			if state.wireKind == model.ToolCustom {
				part.restorer = session.restorers.Text()
			} else {
				part.restorer = session.restorers.JSON()
			}
		default:
			if rawPart(part.part.Kind) || part.part.Kind == model.PartRefusal {
				part.restorer = session.restorers.Text()
			}
		}
		state.parts[event.PartIndex] = part
		state.order = append(state.order, event.PartIndex)
		event.Part = &part.part
		session.journal.Apply(event)
		return session.encode(event, event.ItemIndex)
	case model.EventPartDelta:
		state := session.items[event.ItemIndex]
		if state == nil || event.Delta == "" {
			return nil
		}
		part := state.parts[event.PartIndex]
		if part == nil {
			return nil
		}
		restored := event.Delta
		if part.restorer != nil {
			restored = part.restorer.Push(event.Delta)
			if restored == "" {
				return nil
			}
		}
		if part.part.Kind != model.PartToolArguments {
			session.accumulateReview(restored)
		}
		part.build.WriteString(restored)
		event.Delta = restored
		session.journal.Apply(event)
		return session.encode(event, event.ItemIndex)
	case model.EventPartStop:
		state := session.items[event.ItemIndex]
		if state == nil {
			return nil
		}
		part := state.parts[event.PartIndex]
		if part == nil {
			return nil
		}
		if part.restorer != nil {
			if flushed := part.restorer.Flush(); flushed != "" {
				part.build.WriteString(flushed)
				if part.part.Kind != model.PartToolArguments {
					session.accumulateReview(flushed)
				}
				delta := model.Event{Kind: model.EventPartDelta, ItemIndex: event.ItemIndex, ItemID: event.ItemID, PartIndex: event.PartIndex, PartID: event.PartID, Delta: flushed}
				session.journal.Apply(delta)
				if failure := session.encode(delta, event.ItemIndex); failure != nil {
					return failure
				}
			}
			part.restorer = nil
		}
		if event.Part != nil {
			snapshot := event.Part.Clone()
			session.restorePart(&snapshot)
			model.MergePart(&part.part, snapshot)
		}
		if part.build.Len() > 0 {
			part.part = model.WithStreamedContent(part.part, part.build.String())
		} else if part.part.Kind != model.PartToolArguments {
			session.accumulateReview(session.restoreText(part.part.Text))
		}
		event.Part = &part.part
		session.journal.Apply(event)
		return session.encode(event, event.ItemIndex)
	case model.EventItemStop:
		state := session.items[event.ItemIndex]
		if state == nil {
			return nil
		}
		if event.Item != nil {
			snapshot := event.Item.Clone()
			session.restoreItem(&snapshot)
			model.MergeItem(&state.item, snapshot)
		}
		session.materialize(state)
		session.normalizeTool(&state.item)
		event.Item = &state.item
		if state.tool && !state.judged {
			state.judged = true
			if session.gate != nil {
				if failure := session.judge(event.ItemIndex, state); failure != nil {
					return failure
				}
			}
		}
		session.journal.Apply(event)
		if failure := session.encode(event, event.ItemIndex); failure != nil {
			return failure
		}
		if state.tool {
			return session.release(event.ItemIndex)
		}
		return nil
	case model.EventMessageDelta:
		session.journal.Apply(event)
		return nil
	case model.EventMessageStop:
		session.journal.Apply(event)
		session.stopped.Store(true)
		return nil
	case model.EventError:
		session.journal.Apply(event)
		return nil
	case model.EventPing:
		session.journal.Apply(event)
		return session.encode(event, -1)
	}
	return nil
}

// normalizeTool restores a client custom tool that a target without custom tools received as a
// function taking one string input.
func (session *Session) normalizeTool(item *model.Item) {
	if item.Kind != model.ItemToolCall || item.ToolCall == nil || item.ToolCall.Kind != model.ToolFunction {
		return
	}
	if session.toolKinds[item.ToolCall.Name] != model.ToolCustom {
		return
	}
	if session.format != model.Chat && session.format != model.Responses {
		return
	}
	payload := map[string]any{}
	if err := json.Unmarshal([]byte(item.ToolCall.Arguments), &payload); err != nil || len(payload) != 1 {
		return
	}
	input, ok := payload["input"].(string)
	if !ok {
		return
	}
	item.ToolCall.Kind, item.ToolCall.Arguments = model.ToolCustom, input
}

func (session *Session) materialize(state *itemState) {
	order := append([]int(nil), state.order...)
	sort.Ints(order)
	parts := make([]model.Part, 0, len(order))
	arguments := ""
	for _, index := range order {
		part := state.parts[index]
		if part == nil {
			continue
		}
		if part.part.Kind == model.PartToolArguments {
			arguments = part.build.String()
			continue
		}
		parts = append(parts, part.part)
	}
	state.item.Parts = parts
	if state.tool && state.item.ToolCall != nil {
		if arguments == "" {
			arguments = session.restoreArguments(state.item.ToolCall, state.wireKind)
		}
		state.item.ToolCall.Arguments = arguments
	}
}

func (session *Session) judge(index int, state *itemState) *model.Error {
	if failure := session.gate(state.item); failure != nil {
		session.journal.Remove(index)
		session.discard(index)
		return failure
	}
	return nil
}

func (session *Session) restoreArguments(call *model.ToolCall, wireKind model.ToolKind) string {
	if call == nil {
		return ""
	}
	if wireKind == model.ToolCustom {
		restorer := session.restorers.Text()
		return restorer.Push(call.Arguments) + restorer.Flush()
	}
	restorer := session.restorers.JSON()
	return restorer.Push(call.Arguments) + restorer.Flush()
}

func (session *Session) restorePart(part *model.Part) {
	part.Citations = append([]model.Citation(nil), part.Citations...)
	for index := range part.Citations {
		part.Citations[index].CitedText = session.restoreText(part.Citations[index].CitedText)
		part.Citations[index].Title = session.restoreText(part.Citations[index].Title)
	}
}

func (session *Session) restoreItem(item *model.Item) {
	for index := range item.Parts {
		item.Parts[index].Text = session.restoreText(item.Parts[index].Text)
		session.restorePart(&item.Parts[index])
	}
}

func (session *Session) restoreText(text string) string {
	restorer := session.restorers.Text()
	return restorer.Push(text) + restorer.Flush()
}
