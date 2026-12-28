package xray

import (
	"strings"
	"testing"

	statsService "github.com/xtls/xray-core/app/stats/command"
)

func TestParseSessionStatsDistinguishesUnsupportedAndIdle(t *testing.T) {
	if got := parseSessionStats(nil); got != nil {
		t.Fatalf("old core reported a live sample: %v", got)
	}
	stats := []*statsService.Stat{{Name: "sessions>>>version", Value: 1}}
	if got := parseSessionStats(stats); got == nil || len(got) != 0 {
		t.Fatalf("idle sample = %#v", got)
	}
	stats = append(stats,
		&statsService.Stat{Name: "sessions>>>peak>>>alice", Value: 11},
		&statsService.Stat{Name: "sessions>>>active>>>alice", Value: 3},
	)
	if got := parseSessionStats(stats)["alice"]; got.Active != 3 || got.Peak != 11 {
		t.Fatalf("incorrect session counts: %+v", got)
	}
	// The sentinel arrives in map iteration order, not necessarily first.
	reordered := []*statsService.Stat{
		{Name: "sessions>>>active>>>alice", Value: 3},
		{Name: "sessions>>>peak>>>alice", Value: 11},
		{Name: "sessions>>>version", Value: 1},
	}
	if got := parseSessionStats(reordered)["alice"]; got.Active != 3 || got.Peak != 11 {
		t.Fatalf("sentinel at tail broke parsing: %+v", got)
	}
}

func TestUserDeviceLimit(t *testing.T) {
	for _, tc := range []struct {
		user map[string]any
		want uint32
	}{
		{map[string]any{"limitIp": float64(2)}, 2},
		{map[string]any{"deviceLimit": 4}, 4},
		{map[string]any{"limitIp": 0, "deviceLimit": 4}, 0},
		{map[string]any{}, 0},
	} {
		got, err := userDeviceLimit(tc.user)
		if err != nil || got != tc.want {
			t.Errorf("userDeviceLimit(%v) = %d, %v; want %d", tc.user, got, err, tc.want)
		}
	}
	if _, err := userDeviceLimit(map[string]any{"limitIp": uint64(1 << 32)}); err == nil || !strings.Contains(err.Error(), "overflows uint32") {
		t.Errorf("expected IP limit overflow error, got %v", err)
	}
}

func TestGetRequiredUserString_Present(t *testing.T) {
	user := map[string]any{"email": "alice@example.com"}
	got, err := getRequiredUserString(user, "email")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "alice@example.com" {
		t.Fatalf("got %q, want %q", got, "alice@example.com")
	}
}

func TestGetRequiredUserString_Missing(t *testing.T) {
	user := map[string]any{}
	if _, err := getRequiredUserString(user, "email"); err == nil {
		t.Fatal("expected error for missing key")
	}
}

func TestGetRequiredUserString_NilValue(t *testing.T) {
	user := map[string]any{"email": nil}
	if _, err := getRequiredUserString(user, "email"); err == nil {
		t.Fatal("expected error for nil value")
	}
}

func TestGetRequiredUserString_WrongType(t *testing.T) {
	user := map[string]any{"email": 42}
	_, err := getRequiredUserString(user, "email")
	if err == nil {
		t.Fatal("expected error for non-string value")
	}
	if !strings.Contains(err.Error(), "invalid type") {
		t.Fatalf("expected %q in error, got: %v", "invalid type", err)
	}
}

func TestGetOptionalUserString_Present(t *testing.T) {
	user := map[string]any{"flow": "xtls-rprx-vision"}
	got, err := getOptionalUserString(user, "flow")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "xtls-rprx-vision" {
		t.Fatalf("got %q, want %q", got, "xtls-rprx-vision")
	}
}

func TestGetOptionalUserString_MissingReturnsEmptyNoError(t *testing.T) {
	user := map[string]any{}
	got, err := getOptionalUserString(user, "flow")
	if err != nil {
		t.Fatalf("unexpected error for missing optional field: %v", err)
	}
	if got != "" {
		t.Fatalf("got %q, want empty string", got)
	}
}

func TestGetOptionalUserString_NilReturnsEmptyNoError(t *testing.T) {
	user := map[string]any{"flow": nil}
	got, err := getOptionalUserString(user, "flow")
	if err != nil {
		t.Fatalf("unexpected error for nil optional field: %v", err)
	}
	if got != "" {
		t.Fatalf("got %q, want empty string", got)
	}
}

func TestGetOptionalUserString_WrongTypeErrors(t *testing.T) {
	user := map[string]any{"flow": []string{"a", "b"}}
	if _, err := getOptionalUserString(user, "flow"); err == nil {
		t.Fatal("expected error for non-string optional value")
	}
}
