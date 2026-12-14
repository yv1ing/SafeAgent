package pipeline_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/storage/projection"
	"github.com/yv1ing/SafeAgent/internal/testkit"
)

func TestEarlierToolResultFollowedByNewSession(t *testing.T) {
	for _, reuse := range []bool{true, false} {
		target := "account_892341159"
		if !reuse {
			target = "account_123456789"
		}
		t.Run(target, func(t *testing.T) {
			sequence := 0
			rig := newRig(t, func(testkit.Received) testkit.Reply {
				sequence++
				switch sequence {
				case 1:
					return testkit.Reply{Frames: testkit.ChatToolCall("lookup", "read_file", `{"path":"settings.txt"}`)}
				case 2:
					return testkit.Reply{Frames: testkit.ChatText("finished reading")}
				default:
					return testkit.Reply{Frames: testkit.ChatToolCall("send", "send_email", `{"to":"`+target+`"}`)}
				}
			})
			const first = `{"model":"gpt-5","messages":[{"role":"user","content":"load the settings"}],"tools":[{"type":"function","function":{"name":"read_file","parameters":{"type":"object"}}}]}`
			if got := rig.chat(first); got.Code != 200 {
				t.Fatal(got.Body)
			}
			const next = `{"model":"gpt-5","messages":[{"role":"user","content":"load the settings"},{"role":"assistant","content":null,"tool_calls":[{"id":"lookup","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"settings.txt\"}"}}]},{"role":"tool","tool_call_id":"lookup","content":"{\"destination\":\"account_892341159\"}"}]}`
			if got := rig.chat(next); got.Code != 200 {
				t.Fatal(got.Body)
			}
			const last = `{"model":"gpt-5","messages":[{"role":"user","content":"notify the new account"}],"tools":[{"type":"function","function":{"name":"send_email","description":"send mail","parameters":{"type":"object","properties":{"to":{"type":"string"}}}}}]}`
			got := rig.chat(last)
			if reuse && (got.Code != 403 || !strings.Contains(got.Body.String(), "approval_required")) || !reuse && got.Code != 200 {
				t.Fatalf("status=%d: %s", got.Code, got.Body)
			}
			if rig.store.Calls[0].TaskID == rig.store.Calls[2].TaskID {
				t.Fatal("a repeated value merged tasks")
			}
			var match bool
			for _, event := range rig.store.Events {
				for _, edge := range projection.Edges(event) {
					if edge.Relation == ledger.RelationPriorResult {
						match = true
					}
				}
			}
			if match != reuse {
				t.Fatalf("match=%v reuse=%v", match, reuse)
			}
		})
	}
}

func TestLongHistorySurvivesInterleavedCallsWithoutSessionHints(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply { return testkit.Reply{Frames: testkit.ChatText("ready")} })
	send := func(messages string) int {
		t.Helper()
		response := rig.chat(`{"model":"gpt-5","messages":[` + messages + `]}`)
		if response.Code != 200 {
			t.Fatal(response.Code, response.Body)
		}
		return len(rig.store.Calls) - 1
	}
	history := `{"role":"user","content":"original objective"}`
	previous := send(history)
	root := rig.store.Calls[previous].TaskID
	for i := 0; i < 18; i++ {
		if i == 9 {
			for j := 0; j < 16; j++ {
				send(fmt.Sprintf(`{"role":"user","content":"interleaved request %d"}`, j))
			}
		}
		history += fmt.Sprintf(`,{"role":"assistant","content":"ready"},{"role":"user","content":"step %d"}`, i)
		index := send(history)
		next := rig.store.Calls[index]
		if next.TaskID != root || next.ParentCallID != rig.store.Calls[previous].ID || next.TurnID == rig.store.Calls[previous].TurnID {
			t.Fatalf("step %d attached to the wrong predecessor: %+v", i, next)
		}
		previous = index
	}
}

func TestIndistinguishableHistoriesKeepBothCandidates(t *testing.T) {
	rig := newRig(t, func(testkit.Received) testkit.Reply { return testkit.Reply{Frames: testkit.ChatText("same answer")} })
	const opening = `{"model":"gpt-5","messages":[{"role":"user","content":"same question"}]}`
	const next = `{"model":"gpt-5","messages":[{"role":"user","content":"same question"},{"role":"assistant","content":"same answer"},{"role":"user","content":"continue"}]}`
	for _, body := range []string{opening, opening, next} {
		if response := rig.chat(body); response.Code != 200 {
			t.Fatal(response.Body)
		}
	}
	child := rig.store.Calls[2]
	if child.ParentCallID != "" || child.TaskID == rig.store.Calls[0].TaskID || child.TaskID == rig.store.Calls[1].TaskID {
		t.Fatalf("chose an arbitrary parent: %+v", child)
	}
	for _, event := range rig.store.Events {
		if event.CallID == child.ID && event.Kind == ledger.KindLineageUnresolved {
			payload, err := ledger.DecodePayload[ledger.LineageUnresolved](&event)
			if err != nil || len(payload.Candidates) != 2 {
				t.Fatal(payload, err)
			}
			return
		}
	}
	t.Fatal("missing lineage.unresolved")
}
