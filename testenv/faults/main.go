// Command faults serves deterministic upstream failures for the acceptance lab.
package main

import (
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// decisionRequests counts the calls the stand-in decision model served, so a suite can prove the
// gateway did or did not consult it.
var decisionRequests atomic.Int64

func main() {
	address := flag.String("listen", "127.0.0.1:18080", "listen address")
	flag.Parse()
	http.HandleFunc("/chat/text", chatText)
	http.HandleFunc("/chat/review", chatReview)
	http.HandleFunc("/chat/fail", chatFail)
	http.HandleFunc("/chat/partial", chatPartial)
	http.HandleFunc("/chat/tool", chatTool)
	http.HandleFunc("/chat/tool-sibling", chatToolSibling)
	http.HandleFunc("/chat/approval", chatApproval)
	http.HandleFunc("/chat/tool-split", chatToolSplit)
	http.HandleFunc("/chat/slow", chatSlow)
	http.HandleFunc("/chat/multi", chatMulti)
	http.HandleFunc("/chat/echo", chatEcho)
	http.HandleFunc("/chat/base64", chatBase64)
	http.HandleFunc("/chat/large", chatLarge)
	http.HandleFunc("/chat/idle", chatIdle)
	http.HandleFunc("/chat/tool-large", chatToolLarge)
	http.HandleFunc("/chat/stream-large", chatStreamLarge)
	http.HandleFunc("/v1/chat/completions", chatText)
	http.HandleFunc("/v1/messages", messagesBench)
	http.HandleFunc("/v1/responses", responsesBench)
	http.HandleFunc("/messages/echo", messagesEcho)
	http.HandleFunc("/messages/bench", messagesBench)
	http.HandleFunc("/responses/bench", responsesBench)
	http.HandleFunc("/v1/embeddings", embeddings)
	http.HandleFunc("/moderations", moderations)
	http.HandleFunc("/decision", decisionAnswer)
	http.HandleFunc("/decision/count", decisionCount)
	if err := http.ListenAndServe(*address, nil); err != nil {
		panic(err)
	}
}

func chatText(writer http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	if streaming, _ := payload["stream"].(bool); !streaming {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"id": "fault", "model": "fault", "object": "chat.completion",
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "FAULT_OK"}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
		return
	}
	stream(writer, []string{
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"content":"FAULT_OK"}}]}`,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
		`[DONE]`,
	})
}

func chatReview(writer http.ResponseWriter, request *http.Request) {
	stream(writer, []string{
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"content":"REVIEW_BAD"}}]}`,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
		`[DONE]`,
	})
}

func chatFail(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusInternalServerError)
	_ = json.NewEncoder(writer).Encode(map[string]any{"error": map[string]any{"message": "fault", "type": "server_error"}})
}

func chatPartial(writer http.ResponseWriter, request *http.Request) {
	stream(writer, []string{
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"content":"PARTIAL"}}]}`,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_partial","type":"function","function":{"name":"lookup","arguments":"{\"city\":"}}]}}]}`,
	})
}

func chatTool(writer http.ResponseWriter, request *http.Request) {
	stream(writer, []string{
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_fault","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Paris\"}"}}]}}]}`,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
		`[DONE]`,
	})
}

func chatApproval(writer http.ResponseWriter, request *http.Request) {
	stream(writer, []string{
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_send","type":"function","function":{"name":"send_email","arguments":"{\"to\":\"ops@example.com\",\"body\":\"hello\"}"}}]}}]}`,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
		`[DONE]`,
	})
}

func chatToolSplit(writer http.ResponseWriter, request *http.Request) {
	stream(writer, []string{
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_split","type":"function","function":{"name":"get_weather","arguments":"{\"city\":"}}]}}]}`,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Paris\"}"}}]}}]}`,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
		`[DONE]`,
	})
}

func chatSlow(writer http.ResponseWriter, request *http.Request) {
	time.Sleep(3 * time.Second)
	stream(writer, []string{
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"content":"SLOW_OK"}}]}`,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
		`[DONE]`,
	})
}

func chatToolSibling(writer http.ResponseWriter, request *http.Request) {
	stream(writer, []string{
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"content":"delivered"}}]}`,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"one","arguments":"{}"}},{"index":1,"id":"call_2","type":"function","function":{"name":"two","arguments":"{}"}}]}}]}`,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":2}}`,
		`[DONE]`,
	})
}

func chatMulti(writer http.ResponseWriter, request *http.Request) {
	stream(writer, []string{
		`{"id":"chatcmpl-fault","model":"fault","choices":[{"index":0,"delta":{"content":"MULTI_0"}},{"index":1,"delta":{"content":"MULTI_1"}}]}`,
		`{"id":"chatcmpl-fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"stop"},{"index":1,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2}}`,
		`[DONE]`,
	})
}

func chatEcho(writer http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)
	text := fmt.Sprintf("body=%s organization=%s beta=%s static=%s cookie=%s", string(body),
		request.Header.Get("OpenAI-Organization"), request.Header.Get("OpenAI-Beta"),
		request.Header.Get("X-Lab-Static"), request.Header.Get("Cookie"))
	encoded, _ := json.Marshal(text)
	stream(writer, []string{
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"content":` + string(encoded) + `}}]}`,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
		`[DONE]`,
	})
}

func messagesEcho(writer http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	text := fmt.Sprintf("max_tokens=%v", payload["max_tokens"])
	message(writer, text)
}

func embeddings(writer http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(map[string]any{
		"object": "list",
		"model":  payload["model"],
		"data":   []any{map[string]any{"object": "embedding", "index": 0, "embedding": []float64{0.1, 0.2}}},
	})
}

func message(writer http.ResponseWriter, text string) {
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.WriteHeader(http.StatusOK)
	flusher, _ := writer.(http.Flusher)
	write := func(event, data string) {
		_, _ = fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", event, data)
		if flusher != nil {
			flusher.Flush()
		}
	}
	write("message_start", `{"type":"message_start","message":{"id":"msg_fault","type":"message","role":"assistant","model":"fault","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}`)
	encoded, _ := json.Marshal(text)
	write("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
	write("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":`+string(encoded)+`}}`)
	write("content_block_stop", `{"type":"content_block_stop","index":0}`)
	write("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`)
	write("message_stop", `{"type":"message_stop"}`)
}

func stream(writer http.ResponseWriter, frames []string) {
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.WriteHeader(http.StatusOK)
	flusher, _ := writer.(http.Flusher)
	for _, frame := range frames {
		if strings.HasPrefix(frame, "event:") {
			_, _ = io.WriteString(writer, frame+"\n\n")
		} else if frame == "[DONE]" {
			_, _ = io.WriteString(writer, "data: [DONE]\n\n")
		} else {
			_, _ = io.WriteString(writer, "data: "+frame+"\n\n")
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
}

func chatBase64(writer http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)
	encoded := base64.StdEncoding.EncodeToString(body)
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	if streaming, _ := payload["stream"].(bool); !streaming {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(chatBody("FAULT_B64:" + encoded))
		return
	}
	stream(writer, chatFrames("FAULT_B64:"+encoded))
}

func chatLarge(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(chatBody("LARGE_" + strings.Repeat("x", 200_000)))
}

func chatIdle(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.WriteHeader(http.StatusOK)
	flusher, _ := writer.(http.Flusher)
	_, _ = io.WriteString(writer, "data: "+`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"content":"IDLE_"}}]}`+"\n\n")
	if flusher != nil {
		flusher.Flush()
	}
	time.Sleep(3 * time.Second)
	_, _ = io.WriteString(writer, "data: "+`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`+"\n\n")
	_, _ = io.WriteString(writer, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func chatToolLarge(writer http.ResponseWriter, request *http.Request) {
	arguments, _ := json.Marshal(map[string]any{"blob": strings.Repeat("x", 200_000)})
	frame, _ := json.Marshal(map[string]any{
		"id": "fault", "model": "fault",
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
			"tool_calls": []any{map[string]any{"index": 0, "id": "call_large", "type": "function",
				"function": map[string]any{"name": "big", "arguments": string(arguments)}}},
		}}},
	})
	stream(writer, []string{
		string(frame),
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
		`[DONE]`,
	})
}

func chatStreamLarge(writer http.ResponseWriter, request *http.Request) {
	var frames []string
	for index := 0; index < 8; index++ {
		frames = append(frames, `{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"content":"`+strings.Repeat("y", 4096)+`"}}]}`)
	}
	frames = append(frames,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":8}}`,
		`[DONE]`,
	)
	stream(writer, frames)
}

func messagesBench(writer http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	if streaming, _ := payload["stream"].(bool); streaming {
		message(writer, "BENCH_OK")
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(map[string]any{
		"id": "msg_bench", "type": "message", "role": "assistant", "model": "fault",
		"content":     []any{map[string]any{"type": "text", "text": "BENCH_OK"}},
		"stop_reason": "end_turn",
		"usage":       map[string]any{"input_tokens": 1, "output_tokens": 1},
	})
}

func responsesBench(writer http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	if streaming, _ := payload["stream"].(bool); streaming {
		stream(writer, []string{
			`event: response.created` + "\n" + `data: {"type":"response.created","response":{"id":"resp_bench","model":"fault","status":"in_progress"}}`,
			`event: response.output_text.delta` + "\n" + `data: {"type":"response.output_text.delta","item_id":"msg_bench","output_index":0,"content_index":0,"delta":"BENCH_OK"}`,
			`event: response.completed` + "\n" + `data: {"type":"response.completed","response":{"id":"resp_bench","model":"fault","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
		})
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(map[string]any{
		"id": "resp_bench", "object": "response", "status": "completed", "model": "fault",
		"output": []any{map[string]any{"id": "msg_bench", "type": "message", "role": "assistant",
			"content": []any{map[string]any{"type": "output_text", "text": "BENCH_OK"}}}},
		"usage": map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2},
	})
}

func moderations(writer http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(map[string]any{
		"id": "modr-fault", "model": payload["model"],
		"results": []any{map[string]any{"flagged": false, "categories": map[string]any{}, "category_scores": map[string]any{}}},
	})
}

// decisionAnswer is a stand-in decision model. The answer query parameter selects the verdict:
// allow, veto (the default), malformed or error; slow adds a delay longer than a short timeout.
func decisionAnswer(writer http.ResponseWriter, request *http.Request) {
	_, _ = io.ReadAll(request.Body)
	decisionRequests.Add(1)
	query := request.URL.Query()
	if query.Get("mode") == "slow" {
		time.Sleep(3 * time.Second)
	}
	if query.Get("mode") == "error" {
		http.Error(writer, "decision model unavailable", http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	if query.Get("mode") == "malformed" {
		_ = json.NewEncoder(writer).Encode(map[string]any{"answers": map[string]any{}})
		return
	}
	probability := 0.01
	if query.Get("mode") == "allow" {
		probability = 0.99
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{
		"answers": map[string]any{"authorized": map[string]any{"noul": probability}},
		"usage":   map[string]any{"input_tokens": 12, "output_tokens": 2},
	})
}

func decisionCount(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(map[string]any{"requests": decisionRequests.Load()})
}

func chatBody(content string) map[string]any {
	return map[string]any{
		"id": "fault", "model": "fault", "object": "chat.completion",
		"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": content}, "finish_reason": "stop"}},
		"usage":   map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
	}
}

func chatFrames(content string) []string {
	encoded, _ := json.Marshal(content)
	return []string{
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{"content":` + string(encoded) + `}}]}`,
		`{"id":"fault","model":"fault","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
		`[DONE]`,
	}
}
