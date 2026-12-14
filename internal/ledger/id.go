package ledger

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

func NewID(prefix string) string {
	value := make([]byte, 12)
	if _, err := rand.Read(value); err != nil {
		panic(err)
	}
	return prefix + "_" + base64.RawURLEncoding.EncodeToString(value)
}

// recordIDPrefixes name the identifiers this process mints for its own rows. A repeated record ID
// is bookkeeping that the gateway wrote on both sides, never a value observed on the wire.
var recordIDPrefixes = []string{
	"act_model_", "act_tool_", "evt_", "cnt_", "tsk_", "trn_", "agi_", "agd_",
	"apv_", "dec_", "cap_", "ckp_", "fnd_", "las_", "op_", "ant_",
}

// IsRecordID reports whether value has the shape of an identifier NewID mints. An action id embeds
// its call and tool ids, so its suffix is not a fixed-width token.
func IsRecordID(value string) bool {
	for _, prefix := range recordIDPrefixes {
		if !strings.HasPrefix(value, prefix) {
			continue
		}
		if prefix == "act_model_" || prefix == "act_tool_" {
			return true
		}
		if len(value) >= len(prefix)+12 {
			return true
		}
	}
	return false
}

func ContentHash(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
