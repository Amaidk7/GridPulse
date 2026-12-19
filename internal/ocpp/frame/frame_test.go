package frame

import "testing"

func TestParseValidCall(t *testing.T) {
	f, err := Parse([]byte(`[2,"abc-1","Heartbeat",{}]`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if f.Type != Call || f.ID != "abc-1" || f.Action != "Heartbeat" {
		t.Fatalf("wrong frame: %+v", f)
	}
}

func TestParseValidCallResult(t *testing.T) {
	f, err := Parse([]byte(`[3,"abc-1",{"currentTime":"2026-12-04T10:00:00Z"}]`))
	if err != nil || f.Type != CallResult {
		t.Fatalf("expected CallResult, got %+v, err=%v", f, err)
	}
}

func TestParseValidCallError(t *testing.T) {
	f, err := Parse([]byte(`[4,"abc-1","NotImplemented","nope",{}]`))
	if err != nil || f.Type != CallError || f.ErrorCode != "NotImplemented" {
		t.Fatalf("expected CallError, got %+v, err=%v", f, err)
	}
}

func TestParseInvalid(t *testing.T) {
	cases := map[string]string{
		"not json":          `hello`,
		"not an array":      `{"a":1}`,
		"too short":         `[2,"id"]`,
		"call missing body": `[2,"id","Heartbeat"]`,
		"empty id":          `[2,"","Heartbeat",{}]`,
		"id too long":       `[2,"0123456789012345678901234567890123456789","Heartbeat",{}]`,
		"unknown type":      `[9,"id","Heartbeat",{}]`,
		"id not string":     `[2,5,"Heartbeat",{}]`,
		"empty action":      `[2,"id","",{}]`,
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(input)); err == nil {
				t.Fatalf("expected error for %s", input)
			}
		})
	}
}
