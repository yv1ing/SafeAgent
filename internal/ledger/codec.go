package ledger

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
)

const (
	// SchemaVersion is written into every event envelope. A reader that does not know this value
	// must refuse the chain rather than guess at its shape.
	SchemaVersion = "2026.12"
	hashDomain    = "SafeAgent/event"
)

func Canonicalize(raw []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("the JSON value has trailing data")
		}
		return nil, err
	}
	normalized, err := normalize(value)
	if err != nil {
		return nil, err
	}
	return marshalCanonical(normalized)
}

func normalize(value any) (any, error) {
	switch typed := value.(type) {
	case json.Number:
		normalized, err := normalizeNumber(typed.String())
		if err != nil {
			return nil, err
		}
		return json.Number(normalized), nil
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, entry := range typed {
			normalized, err := normalize(entry)
			if err != nil {
				return nil, err
			}
			result[key] = normalized
		}
		return result, nil
	case []any:
		result := make([]any, len(typed))
		for index, entry := range typed {
			normalized, err := normalize(entry)
			if err != nil {
				return nil, err
			}
			result[index] = normalized
		}
		return result, nil
	default:
		return value, nil
	}
}

func normalizeNumber(raw string) (string, error) {
	if !strings.ContainsAny(raw, ".eE") {
		integer := new(big.Int)
		if _, ok := integer.SetString(raw, 10); ok {
			return integer.String(), nil
		}
		return raw, nil
	}
	number, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsInf(number, 0) || math.IsNaN(number) {
		return "", fmt.Errorf("invalid JSON number %q", raw)
	}
	if number == 0 {
		return "0", nil
	}
	return strconv.FormatFloat(number, 'g', -1, 64), nil
}

func marshalCanonical(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}

// Marshal encodes a payload for the event log. Callers on the append path must propagate the error:
// an event whose payload cannot be represented must not become durable.
func Marshal(value any) (json.RawMessage, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return payload, nil
}

// MustMarshal is for fixtures and static payloads whose shape the compiler already guarantees. It
// must not be used on the request path.
func MustMarshal(value any) json.RawMessage {
	payload, err := Marshal(value)
	if err != nil {
		panic(err)
	}
	return payload
}

func SanitizePayload(payload []byte) []byte {
	const nul = `\u0000`
	const replacement = `\ufffd`
	result := payload
	copied := false
	for index := 0; index+len(nul) <= len(payload); index++ {
		if string(payload[index:index+len(nul)]) != nul {
			continue
		}
		backslashes := 0
		for before := index - 1; before >= 0 && payload[before] == '\\'; before-- {
			backslashes++
		}
		if backslashes%2 == 1 {
			continue
		}
		if !copied {
			result = append([]byte(nil), payload...)
			copied = true
		}
		copy(result[index:], replacement)
	}
	return result
}

// Seal canonicalises the payload and computes the keyless event hash. The hash proves that two
// readers see the same event bytes; it deliberately does not prove who wrote them, because that is
// the job of the checkpoint signature over a range of hashes. A verifier therefore needs no secret.
func Seal(event *Event) error {
	payload, err := Canonicalize(SanitizePayload(event.Payload))
	if err != nil {
		return fmt.Errorf("ledger: event %s: %w", event.ID, err)
	}
	event.Payload = payload
	event.At = event.At.UTC().Truncate(time.Microsecond)
	event.Inputs = nonNilRefs(event.Inputs)
	event.Outputs = nonNilRefs(event.Outputs)
	event.Checks = nonNilChecks(event.Checks)
	if event.Schema == "" {
		event.Schema = SchemaVersion
	}
	material, err := marshalCanonical(hashMaterial{
		Algorithm: hashAlgorithm, Schema: event.Schema,
		ID: event.ID, TaskID: event.TaskID, TurnID: event.TurnID, InstanceID: event.InstanceID, ProjectID: event.ProjectID,
		Seq: event.Seq, Kind: event.Kind, Boundary: event.Boundary, Actor: event.Actor,
		Principal: event.Principal, CallID: event.CallID, ActionID: event.ActionID,
		AtMicros: event.At.UnixMicro(), Inputs: event.Inputs, Outputs: event.Outputs,
		Checks:  event.Checks,
		Capture: event.Capture, Payload: event.Payload,
		PrevHash: event.PrevHash,
	})
	if err != nil {
		return err
	}
	digest := sha256.Sum256(append([]byte(hashDomain+"\x00"), material...))
	event.Hash = hex.EncodeToString(digest[:])
	return nil
}

const hashAlgorithm = "SHA-256"

type hashMaterial struct {
	Algorithm  string          `json:"alg"`
	Schema     string          `json:"schema"`
	ID         string          `json:"id"`
	TaskID     string          `json:"task_id,omitempty"`
	TurnID     string          `json:"turn_id,omitempty"`
	InstanceID string          `json:"agent_instance_id"`
	ProjectID  string          `json:"project_id"`
	Seq        int64           `json:"seq"`
	Kind       Kind            `json:"kind"`
	Boundary   Boundary        `json:"boundary"`
	Actor      Actor           `json:"actor"`
	Principal  string          `json:"principal"`
	CallID     string          `json:"call_id,omitempty"`
	ActionID   string          `json:"action_id,omitempty"`
	AtMicros   int64           `json:"occurred_at_micros"`
	Inputs     []Ref           `json:"inputs"`
	Outputs    []Ref           `json:"outputs"`
	Checks     []Check         `json:"checks"`
	Capture    Capture         `json:"capture"`
	Payload    json.RawMessage `json:"payload"`
	PrevHash   string          `json:"prev_hash"`
}

// VerifyChain recomputes every hash and checks the previous-hash chain. It needs no key, so any
// reader of an exported bundle can run it.
func VerifyChain(events []Event) ChainReport {
	report := ChainReport{Status: StatusVerified}
	previous := ""
	for index := range events {
		event := events[index]
		sequence := int64(index + 1)
		if event.Seq != sequence {
			return brokenReport(event.Seq, "sequence_gap")
		}
		if event.PrevHash != previous {
			return brokenReport(event.Seq, "previous_hash_mismatch")
		}
		if event.Schema != SchemaVersion {
			return brokenReport(event.Seq, "unknown_schema")
		}
		expected := event
		expected.Hash = ""
		if err := Seal(&expected); err != nil {
			return brokenReport(event.Seq, "invalid_payload")
		}
		if subtle.ConstantTimeCompare([]byte(expected.Hash), []byte(event.Hash)) != 1 {
			return brokenReport(event.Seq, "hash_mismatch")
		}
		previous = event.Hash
		report.Events++
	}
	report.Head = previous
	return report
}

func brokenReport(sequence int64, reason string) ChainReport {
	return ChainReport{Status: StatusBroken, BrokenAt: sequence, Error: reason}
}

func nonNilRefs(values []Ref) []Ref {
	if values == nil {
		return []Ref{}
	}
	return values
}

func nonNilChecks(values []Check) []Check {
	if values == nil {
		return []Check{}
	}
	return values
}
