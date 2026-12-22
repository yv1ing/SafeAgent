package console

import (
	"errors"
	"testing"
	"time"

	"github.com/yv1ing/SafeAgent/internal/service/access"
)

func TestParseCursorAndPagination(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	cursor, err := ParseCursor("5", at.Format(time.RFC3339Nano), "row_5")
	if err != nil || cursor.Limit != 5 || cursor.BeforeID != "row_5" || !cursor.Before.Equal(at) || cursor.Fetch() != 6 {
		t.Fatalf("cursor = %+v err=%v", cursor, err)
	}
	if cursor, err := ParseCursor("", "", ""); err != nil || cursor.Limit != DefaultPageSize {
		t.Fatalf("default cursor = %+v err=%v", cursor, err)
	}
	for _, args := range [][2]string{{"0", ""}, {"101", ""}, {"x", ""}, {"1", "time"}} {
		_, err := ParseCursor(args[0], "", args[1])
		if err == nil {
			t.Fatalf("invalid cursor accepted: %v", args)
		}
		var failure *access.Failure
		if !errors.As(err, &failure) || failure.Kind != access.KindInvalid {
			t.Fatalf("cursor error = %v", err)
		}
	}
	if _, err := ParseCursor("", "bad", "row"); err == nil {
		t.Fatal("malformed cursor time was accepted")
	}
	if _, err := ParseCursor("", at.Format(time.RFC3339Nano), ""); err == nil {
		t.Fatal("cursor without before_id was accepted")
	}
	rows := []int{1, 2, 3}
	page := Paginate(rows, Cursor{Limit: 2}, func(value int) Position { return Position{At: at, ID: string(rune('a' + value))} })
	if len(page.Items) != 2 || page.Next == nil || page.Next.ID != "c" {
		t.Fatalf("page = %+v", page)
	}
	last := Paginate(rows, Cursor{Limit: 3}, func(value int) Position { return Position{ID: "x"} })
	if len(last.Items) != 3 || last.Next != nil {
		t.Fatalf("last page = %+v", last)
	}
}

func TestUsernameValidation(t *testing.T) {
	if name, err := validUsername("  user.name-1_2 "); err != nil || name != "user.name-1_2" {
		t.Fatalf("name = %q err=%v", name, err)
	}
	for _, invalid := range []string{"", "has space", "bad/slash", "用户名", "x" + string(make([]byte, 65))} {
		if _, err := validUsername(invalid); err == nil {
			t.Fatalf("invalid username accepted: %q", invalid)
		}
	}
}
