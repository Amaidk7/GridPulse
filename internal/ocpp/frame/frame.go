package frame

import (
	"encoding/json"
	"fmt"
)

type MessageType int

const (
	Call       MessageType = 2
	CallResult MessageType = 3
	CallError  MessageType = 4
)

type Frame struct {
	Type    MessageType
	ID      string
	Action  string          // only for Call
	Payload json.RawMessage // Call and CallResult

	ErrorCode        string          // only for CallError
	ErrorDescription string          // only for CallError
	ErrorDetails     json.RawMessage // only for CallError
}

// Parse validates the frame shape: JSON array, known type, ID, field count.
// It does NOT validate the payload; handlers do that per action.
func Parse(data []byte) (*Frame, error) {
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("frame is not a JSON array: %w", err)
	}
	if len(raw) < 3 || len(raw) > 5 {
		return nil, fmt.Errorf("invalid frame length %d", len(raw))
	}

	var t int
	if err := json.Unmarshal(raw[0], &t); err != nil {
		return nil, fmt.Errorf("message type must be a number: %w", err)
	}
	var id string
	if err := json.Unmarshal(raw[1], &id); err != nil {
		return nil, fmt.Errorf("message id must be a string: %w", err)
	}
	if id == "" || len(id) > 36 {
		return nil, fmt.Errorf("message id must be 1-36 characters")
	}

	f := &Frame{Type: MessageType(t), ID: id}
	switch f.Type {
	case Call:
		if len(raw) != 4 {
			return nil, fmt.Errorf("CALL must have 4 elements, got %d", len(raw))
		}
		if err := json.Unmarshal(raw[2], &f.Action); err != nil || f.Action == "" {
			return nil, fmt.Errorf("CALL action must be a non-empty string")
		}
		f.Payload = raw[3]
	case CallResult:
		if len(raw) != 3 {
			return nil, fmt.Errorf("CALLRESULT must have 3 elements, got %d", len(raw))
		}
		f.Payload = raw[2]
	case CallError:
		if len(raw) != 5 {
			return nil, fmt.Errorf("CALLERROR must have 5 elements, got %d", len(raw))
		}
		if err := json.Unmarshal(raw[2], &f.ErrorCode); err != nil {
			return nil, fmt.Errorf("error code must be a string: %w", err)
		}
		if err := json.Unmarshal(raw[3], &f.ErrorDescription); err != nil {
			return nil, fmt.Errorf("error description must be a string: %w", err)
		}
		f.ErrorDetails = raw[4]
	default:
		return nil, fmt.Errorf("unknown message type %d", t)
	}
	return f, nil
}

func NewCall(id, action string, payload any) ([]byte, error) {
	return json.Marshal([]any{int(Call), id, action, payload})
}

func NewCallResult(id string, payload any) ([]byte, error) {
	return json.Marshal([]any{int(CallResult), id, payload})
}

func NewCallError(id, code, description string) []byte {
	b, _ := json.Marshal([]any{int(CallError), id, code, description, struct{}{}})
	return b
}
