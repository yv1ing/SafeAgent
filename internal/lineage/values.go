package lineage

import (
	"encoding/json/jsontext"
	"io"
	"strings"

	"github.com/yv1ing/SafeAgent/internal/ifc"
	"github.com/yv1ing/SafeAgent/internal/ledger"
)

// ValueKeys indexes distinctive values, never JSON property names. A match is
// an observation of repeated text, not proof of how the model chose a value.
func ValueKeys(secret []byte, projectID, agentKeyID, text, declaration string) ([]string, bool) {
	const maxKeys = 32
	const maxBytes = 1 << 20
	incomplete := len(text) > maxBytes
	if incomplete {
		text = text[:maxBytes]
		// A cut token is not a value observed on the wire.
		text = text[:strings.LastIndexAny(text, " \n\t\r\"")+1]
	}
	keys := []string{}
	seen := map[string]bool{}
	add := func(value string) {
		spans := ifc.Spans(value, 16)
		if len(spans) == 64 {
			incomplete = true
		}
		for _, span := range spans {
			if seen[span] || strings.Contains(declaration, span) || ledger.IsRecordID(span) || !specificValue(span) {
				continue
			}
			if len(keys) >= maxKeys {
				incomplete = true
				return
			}
			seen[span] = true
			keys = append(keys, Fingerprint(secret, "safeagent.tool.value\x00", projectID, agentKeyID, span))
		}
	}
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "{") && !strings.HasPrefix(text, "[") {
		add(text)
		return keys, incomplete
	}
	decoder := jsontext.NewDecoder(strings.NewReader(text))
	for {
		token, err := decoder.ReadToken()
		if err != nil {
			incomplete = incomplete || err != io.EOF
			break
		}
		if token.Kind() != '"' {
			continue
		}
		container, count := decoder.StackIndex(decoder.StackDepth())
		if container == '{' && count%2 != 0 {
			continue
		}
		add(token.String())
		if len(keys) == maxKeys && incomplete {
			break
		}
	}
	return keys, incomplete
}

func specificValue(span string) bool {
	if strings.ContainsAny(span, "/@") {
		return true
	}
	digits := 0
	for _, r := range span {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	return digits >= 4
}
