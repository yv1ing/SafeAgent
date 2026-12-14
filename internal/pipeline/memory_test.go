package pipeline_test

import (
	"context"
	"errors"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
	"github.com/yv1ing/SafeAgent/internal/testkit"
)

func TestMemoryRejectsACompetingToolResult(t *testing.T) {
	sequence := 0
	rig := newRig(t, func(testkit.Received) testkit.Reply {
		sequence++
		if sequence == 1 {
			return testkit.Reply{Frames: testkit.ChatToolCall("lookup", "read_file", `{"path":"a.txt"}`)}
		}
		return testkit.Reply{Frames: testkit.ChatText("done")}
	})
	const tools = `"tools":[{"type":"function","function":{"name":"read_file","description":"read","parameters":{"type":"object","properties":{"path":{"type":"string"}}}}}]`
	first := rig.chat(`{"model":"gpt-5","messages":[{"role":"user","content":"read a.txt"}],` + tools + `}`)
	if first.Code != 200 {
		t.Fatalf("first status=%d body=%s", first.Code, first.Body)
	}
	second := rig.chat(`{"model":"gpt-5","messages":[{"role":"user","content":"read a.txt"},{"role":"assistant","content":null,"tool_calls":[{"id":"lookup","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]},{"role":"tool","tool_call_id":"lookup","content":"segment_7648235643"}],` + tools + `}`)
	if second.Code != 200 {
		t.Fatalf("second status=%d body=%s", second.Code, second.Body)
	}
	var tool *entity.ToolCall
	for _, row := range rig.store.ToolRows {
		if row.ToolCallID == "lookup" {
			tool = row
			break
		}
	}
	if tool == nil || tool.Lifecycle != "executed" {
		t.Fatalf("tool row=%+v", tool)
	}
	_, err := rig.store.Append(context.Background(), ledger.Batch{
		ProjectID: tool.ProjectID, TaskID: tool.TaskID, InstanceID: tool.AgentInstanceID, TurnID: tool.TurnID,
		Events: []ledger.Draft{{
			Kind: ledger.KindToolResultObserved, Boundary: ledger.BoundaryAction, Actor: ledger.ActorTool,
			Principal: "key_1", CallID: tool.ModelCallID, ActionID: tool.ID,
			Payload: ledger.ToolResultObserved{ActionID: tool.ID, ToolCallID: tool.ToolCallID, Matched: true},
		}},
	})
	if !errors.Is(err, repository.ErrToolAlreadyClosed) {
		t.Fatalf("competing result err=%v", err)
	}
}
