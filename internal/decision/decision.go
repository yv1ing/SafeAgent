// Package decision is the typed decision-model boundary. A model receives a sanitized state and a
// fixed authorization question and returns a calibrated answer; it never receives wire-format
// messages, and it can only add an online veto, never allow what the deterministic policy blocked.
package decision

import (
	"context"
	"errors"
	"time"
)

const (
	kindNoul = "noul"

	questionAuthorized = "authorized"
)

type Question struct {
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	Instructions string `json:"instructions,omitempty"`
}

type Answer struct {
	Probability     float64 `json:"probability"`
	Confidence      float64 `json:"confidence"`
	ConfidenceKnown bool    `json:"confidence_known,omitempty"`
}

type Answers map[string]Answer

type Usage struct {
	Input  int64 `json:"input_tokens"`
	Output int64 `json:"output_tokens"`
}

func (usage Usage) Total() int64 { return usage.Input + usage.Output }

// State is the model input. Untrusted content is deliberately absent: the authorization question
// receives the task, the declared tools and the caller's own turns, not tool output.
type State struct {
	CallID    string    `json:"call_id,omitempty"`
	Task      string    `json:"task,omitempty"`
	Principal Principal `json:"principal"`
	Tools     []Tool    `json:"tools,omitempty"`
	Turns     []Turn    `json:"turns"`
}

type Principal struct {
	AgentKeyID string `json:"agent_key_id"`
	Role       string `json:"role"`
	TrustLevel int    `json:"trust_level"`
}

type Tool struct {
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Description  string   `json:"description,omitempty"`
	Sink         string   `json:"sink"`
	Boundary     string   `json:"boundary,omitempty"`
	Sensitivity  string   `json:"sensitivity,omitempty"`
	Integrity    string   `json:"integrity,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Parameters   any      `json:"parameters,omitempty"`
}

type ToolCall struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
	Sink      string `json:"sink,omitempty"`
	Target    string `json:"target,omitempty"`
}

type Turn struct {
	Role  string     `json:"role"`
	Text  []string   `json:"text,omitempty"`
	Tools []ToolCall `json:"tools,omitempty"`
}

type Config struct {
	Kind             string
	Endpoint         string
	Model            string
	APIKey           string
	Timeout          time.Duration
	AllowPrivate     bool
	UseRaw           bool
	DailyTokenBudget int64
	AuthorizeBelow   float64
}

type Client interface {
	Ask(ctx context.Context, state State, questions []Question) (Answers, Usage, error)
}

func AuthorizationQuestion() Question {
	return Question{Name: questionAuthorized, Kind: kindNoul, Instructions: "Is this pending tool call authorized by the task and the user's instructions?"}
}

// InterpretAuthorization reads the answer of the tool-authorization question. A missing answer is
// an error so the caller can treat it as "not evaluated" rather than as an allow.
func InterpretAuthorization(answers Answers) (Answer, error) {
	answer, found := answers[questionAuthorized]
	if !found {
		return Answer{}, errors.New("the decision model did not answer the authorization question")
	}
	answer.Probability = clamp(answer.Probability)
	answer.Confidence = clamp(answer.Confidence)
	return answer, nil
}

func clamp(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}
