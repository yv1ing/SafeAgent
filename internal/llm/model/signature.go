package model

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
)

const (
	signaturePrefix   = "SA1"
	signatureMACBytes = 16
)

type Signature struct {
	Vendor     Vendor `json:"v"`
	Model      string `json:"m,omitempty"`
	Blob       string `json:"b"`
	TextDigest string `json:"d,omitempty"`
}

type signaturePayload struct {
	Version    string `json:"v"`
	Vendor     string `json:"w"`
	Model      string `json:"m,omitempty"`
	Blob       string `json:"b"`
	TextDigest string `json:"d,omitempty"`
	Binding    string `json:"x,omitempty"`
}

func TextDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// SealSignature authenticates a signature envelope. Binding ties the envelope to the caller context
// (the agent key today), so a signature issued to one tenant cannot be replayed by another.
func SealSignature(secret []byte, binding string, signature Signature) (string, error) {
	payload, err := json.Marshal(signaturePayload{Version: signaturePrefix, Vendor: string(signature.Vendor), Model: signature.Model, Blob: signature.Blob, TextDigest: signature.TextDigest, Binding: binding})
	if err != nil {
		return "", err
	}
	raw := make([]byte, 0, len(signaturePrefix)+1+signatureMACBytes+len(payload))
	raw = append(raw, signaturePrefix...)
	raw = append(raw, 0)
	raw = append(raw, signatureMAC(secret, payload)...)
	raw = append(raw, payload...)
	return base64.StdEncoding.EncodeToString(raw), nil
}

func OpenSignature(secret []byte, binding, encoded string) (Signature, bool) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(raw) < len(signaturePrefix)+1+signatureMACBytes {
		return Signature{}, false
	}
	if string(raw[:len(signaturePrefix)]) != signaturePrefix || raw[len(signaturePrefix)] != 0 {
		return Signature{}, false
	}
	mac := raw[len(signaturePrefix)+1 : len(signaturePrefix)+1+signatureMACBytes]
	payload := raw[len(signaturePrefix)+1+signatureMACBytes:]
	if subtle.ConstantTimeCompare(mac, signatureMAC(secret, payload)) != 1 {
		return Signature{}, false
	}
	var decoded signaturePayload
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return Signature{}, false
	}
	if decoded.Version != signaturePrefix || decoded.Blob == "" {
		return Signature{}, false
	}
	if subtle.ConstantTimeCompare([]byte(decoded.Binding), []byte(binding)) != 1 {
		return Signature{}, false
	}
	return Signature{Vendor: Vendor(decoded.Vendor), Model: decoded.Model, Blob: decoded.Blob, TextDigest: decoded.TextDigest}, true
}

func signatureMAC(secret, payload []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("safeagent/signature\x00"))
	mac.Write(payload)
	return mac.Sum(nil)[:signatureMACBytes]
}

// ReasoningSignatureText is the text bound to one reasoning signature. Decoders flatten full
// reasoning before summaries, regardless of the order the wire delivered them, so encoders and
// unsealing use the same canonical concatenation.
func ReasoningSignatureText(item Item) string {
	var full, summary strings.Builder
	for _, part := range item.Parts {
		switch part.Kind {
		case PartReasoningText:
			full.WriteString(part.Text)
		case PartReasoningSummary:
			summary.WriteString(part.Text)
		}
	}
	return full.String() + summary.String()
}

// AdaptReasoning removes reasoning that only its issuing vendor can interpret: foreign signatures
// are stripped (the text stays) and redacted reasoning from another protocol is dropped.
func AdaptReasoning(request *Request, vendor Vendor, target Format) []Loss {
	var losses []Loss
	adapt := func(path string, item *Item) {
		if item.ToolCall != nil && item.ToolCall.Signature != nil && item.ToolCall.Signature.Vendor != vendor {
			item.ToolCall.Signature = nil
			losses = append(losses, Loss{Path: path + ".tool_call.signature", Code: LossSignatureStripped, Class: LossDegraded, Detail: "the tool call signature was issued by a different provider; the call is retained without a signature", From: request.Source, To: target})
		}
		if item.Kind != ItemReasoning {
			return
		}
		if item.Reasoning != nil && item.Reasoning.Signature != nil && item.Reasoning.Signature.Vendor != vendor {
			item.Reasoning.Signature = nil
			losses = append(losses, Loss{Path: path + ".reasoning.signature", Code: LossSignatureStripped, Class: LossDegraded, Detail: "reasoning signature was issued by a different provider; the text is retained without a signature", From: request.Source, To: target})
		}
		parts := item.Parts[:0]
		for partIndex, part := range item.Parts {
			if part.Kind == PartRedactedReasoning && target != request.Source {
				losses = append(losses, Loss{Path: path + ".parts[" + strconv.Itoa(partIndex) + "]", Code: LossFieldDropped, Class: LossDegraded, Detail: "redacted reasoning is only meaningful to its originating provider", From: request.Source, To: target})
				continue
			}
			parts = append(parts, part)
		}
		item.Parts = parts
	}
	for index := range request.System {
		adapt("system["+strconv.Itoa(index)+"]", &request.System[index])
	}
	for index := range request.Items {
		adapt("items["+strconv.Itoa(index)+"]", &request.Items[index])
	}
	return losses
}
