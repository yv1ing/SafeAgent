package lineage

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	domainItem       = "safeagent.lineage.item/v1\x00"
	domainDefinition = "safeagent.lineage.definition/v1\x00"
)

var (
	uuidPattern      = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	timestampPattern = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b`)
	blankLinePattern = regexp.MustCompile(`\n{3,}`)
)

// Fingerprint returns a keyed digest. Every durable lineage key is a keyed digest so it can be
// compared inside one instance and nowhere else.
func Fingerprint(secret []byte, domain string, fields ...string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(domain))
	for _, field := range fields {
		mac.Write([]byte(strconv.Itoa(len(field))))
		mac.Write([]byte(":"))
		mac.Write([]byte(field))
		mac.Write([]byte("\x00"))
	}
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// ItemFingerprint hashes the semantic content of one item. Item ids, cache markers and signatures
// are deliberately absent because clients do not echo them consistently.
func ItemFingerprint(secret []byte, item ItemFact) string {
	return Fingerprint(secret, domainItem,
		item.Kind, item.Role, item.Text, item.ToolCallID, item.ToolName,
		canonicalArguments(item.Arguments), strconv.FormatBool(item.IsError),
	)
}

// FingerprintItems fills the fingerprint of every item and returns the values in order.
func FingerprintItems(secret []byte, items []ItemFact) []string {
	result := make([]string, len(items))
	for index := range items {
		result[index] = ItemFingerprint(secret, items[index])
	}
	return result
}

// IsUser reports whether an item is a user or developer message. Tool results are never user
// messages even though the API transports them in the user turn.
func IsUser(item ItemFact) bool {
	return item.Kind == "message" && (item.Role == "user" || item.Role == "developer")
}

// FirstUserText returns the first non-empty user or developer message text.
func FirstUserText(items []ItemFact) string {
	for _, item := range items {
		if IsUser(item) && strings.TrimSpace(item.Text) != "" {
			return item.Text
		}
	}
	return ""
}

// DefinitionFingerprint derives the AgentDefinition key from the canonical request. The model name
// is not part of the key: one agent may switch models without becoming another agent.
func DefinitionFingerprint(secret []byte, instructions string, tools []ToolFact, clientFamily string) string {
	normalizedTools := append([]ToolFact(nil), tools...)
	sort.Slice(normalizedTools, func(left, right int) bool { return normalizedTools[left].Name < normalizedTools[right].Name })
	fields := []string{NormalizeText(instructions), clientFamily}
	for _, tool := range normalizedTools {
		fields = append(fields, tool.Kind, tool.Name, NormalizeText(tool.Description), canonicalJSON(tool.Parameters))
	}
	return Fingerprint(secret, domainDefinition, fields...)
}

// FallbackDefinitionFingerprint is used when a client's instructions churn on every request. The
// tool set and client family are the stable part of the agent identity in that case.
func FallbackDefinitionFingerprint(secret []byte, tools []ToolFact, clientFamily string) string {
	normalizedTools := append([]ToolFact(nil), tools...)
	sort.Slice(normalizedTools, func(left, right int) bool { return normalizedTools[left].Name < normalizedTools[right].Name })
	fields := []string{clientFamily}
	for _, tool := range normalizedTools {
		fields = append(fields, tool.Kind, tool.Name, canonicalJSON(tool.Parameters))
	}
	return Fingerprint(secret, domainDefinition, fields...)
}

// DefinitionStable reports whether the recent fingerprints of one client family agree. More than
// three distinct fingerprints is churn; the caller then degrades to the fallback.
func DefinitionStable(fingerprints []string) bool {
	distinct := map[string]bool{}
	for _, fingerprint := range fingerprints {
		if fingerprint != "" {
			distinct[fingerprint] = true
		}
	}
	return len(distinct) <= 3
}

// NormalizeText removes the volatile fragments that are known to change between otherwise equal
// requests. The list stays conservative: a guess that removes meaning would merge different agents.
func NormalizeText(value string) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = uuidPattern.ReplaceAllString(value, "<uuid>")
	value = timestampPattern.ReplaceAllString(value, "<timestamp>")
	lines := strings.Split(value, "\n")
	for index, line := range lines {
		lines[index] = strings.TrimRight(line, " \t")
	}
	value = strings.Join(lines, "\n")
	value = blankLinePattern.ReplaceAllString(value, "\n\n")
	return strings.TrimSpace(value)
}

// BlockWeight is the matching weight of one item. Very short boilerplate (separators, empty tool
// results) cannot carry lineage on its own.
func BlockWeight(item ItemFact) int {
	text := item.Text
	if len(item.Arguments) > len(text) {
		text = item.Arguments
	}
	if len(text) < 8 {
		return 0
	}
	if len(text) > 4096 {
		return 4096
	}
	return len(text)
}

func canonicalArguments(value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	return canonicalJSON(value)
}

func canonicalJSON(value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	var decoded any
	if err := json.Unmarshal([]byte(value), &decoded); err != nil {
		return strings.TrimSpace(value)
	}
	encoded, err := json.Marshal(decoded)
	if err != nil {
		return strings.TrimSpace(value)
	}
	return string(encoded)
}
