package console

import (
	"testing"

	"github.com/yv1ing/SafeAgent/internal/storage/entity"
)

func TestKeyUpdateKeepsStoredEnabledWhenOmitted(t *testing.T) {
	existing := &entity.AgentKey{Enabled: true}
	normalized, err := (KeyUpdateInput{Label: "key", RequestsPerMinute: 10, Concurrency: 2, Role: "agent"}).normalize(existing)
	if err != nil || !normalized.Enabled {
		t.Fatalf("omitted enabled field changed the key: %+v %v", normalized, err)
	}
	disabled := false
	normalized, err = (KeyUpdateInput{Label: "key", Role: "agent", Enabled: &disabled}).normalize(existing)
	if err != nil || normalized.Enabled {
		t.Fatalf("explicit false was ignored: %+v %v", normalized, err)
	}
}
