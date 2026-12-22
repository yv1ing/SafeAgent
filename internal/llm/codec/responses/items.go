package responses

import (
	"github.com/yv1ing/SafeAgent/internal/llm/codec"
	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

// EncodeInputItems renders stored input items in the flat Responses input shape, which is what the
// input_items listing endpoint returns.
func EncodeInputItems(items []model.Item, peer codec.Peer) ([]any, []model.Loss, error) {
	var losses []model.Loss
	encoded := make([]any, 0, len(items))
	toolKinds := toolKindsOf(items)
	for index := range items {
		entry, nested, err := encodeItem(&items[index], index, codec.PartContext{Target: model.Responses, Peer: peer, Role: items[index].Role, ToolKinds: toolKinds})
		if err != nil {
			return nil, losses, err
		}
		losses = append(losses, nested...)
		if entry != nil {
			encoded = append(encoded, entry)
		}
	}
	return encoded, losses, nil
}

func toolKindsOf(items []model.Item) map[string]model.ToolKind {
	kinds := make(map[string]model.ToolKind)
	for index := range items {
		if items[index].ToolCall != nil {
			kinds[items[index].ToolCall.ID] = items[index].ToolCall.Kind
		}
	}
	return kinds
}
