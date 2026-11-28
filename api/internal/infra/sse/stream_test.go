package sse

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestEncodeBasicTypes(t *testing.T) {
	if got := encode("abc"); got != "abc" {
		t.Errorf("expected 'abc', got %q", got)
	}
	if got := encode(42); got != "42" {
		t.Errorf("expected '42', got %q", got)
	}
	if got := encode(true); got != "true" {
		t.Errorf("expected 'true', got %q", got)
	}
}

type myType int

func (m myType) String() string {
	return fmt.Sprintf("val=%d", m)
}

func TestEncodeStringer(t *testing.T) {
	if got := encode(myType(7)); got != "val=7" {
		t.Errorf("expected 'val=7', got %q", got)
	}
}

func TestEncodeStructToJSON(t *testing.T) {
	type user struct {
		Name string
		Age  int
	}
	u := user{"Alice", 30}
	got := encode(u)

	var decoded user
	if err := json.Unmarshal([]byte(got), &decoded); err != nil {
		t.Fatalf("expected valid JSON, got error %v", err)
	}
	if decoded.Name != "Alice" || decoded.Age != 30 {
		t.Errorf("unexpected JSON content: %+v", decoded)
	}
}

func TestEncodeErrorOnMarshal(t *testing.T) {
	// reflect.ValueOf(chan int) is not JSON-serializable
	ch := make(chan int)
	got := encode(ch)
	if !strings.Contains(got, "error:") {
		t.Errorf("expected error message, got %q", got)
	}
}
