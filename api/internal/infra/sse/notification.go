package sse

// SSE event names listened to by the layout and the node screens.
const (
	eventMessage   = "message"
	eventError     = "error"
	EventNodeState = "node-state"
)

// AudienceKind says how wide a notification is sent.
type AudienceKind string

const (
	AudienceAll     AudienceKind = "all"     // every client
	AudienceSession AudienceKind = "session" // every tab of one browser
	AudienceTab     AudienceKind = "tab"     // one tab of one browser
)

// Audience designates the clients a notification is for. A tab is always qualified by its session.
type Audience struct {
	Kind AudienceKind `json:"kind"`
	SID  string       `json:"sid,omitempty"`
	Tab  string       `json:"tab,omitempty"`
}

// includes tells whether the client (sid, tab) belongs to the audience. An unknown kind or a
// missing id matches nobody.
func (a Audience) includes(sid, tab string) bool {
	switch a.Kind {
	case AudienceAll:
		return true
	case AudienceSession:
		return a.SID != "" && a.SID == sid
	case AudienceTab:
		return a.SID != "" && a.Tab != "" && a.SID == sid && a.Tab == tab
	default:
		return false
	}
}

// Level says how a notification is presented. Empty means info.
type Level string

const (
	LevelInfo    Level = "info"
	LevelSuccess Level = "success"
	LevelError   Level = "error"
)

// Code is a machine-readable outcome a client can react to (e.g. clearing a field), distinct from
// the human-readable Data.
type Code string

const (
	// CodePaymentSucceeded marks the notification of a SUCCEEDED payment update.
	CodePaymentSucceeded Code = "payment-succeeded"
	// CodePaymentFailed marks the notification of a FAILED payment update or a payment stream error.
	CodePaymentFailed Code = "payment-failed"
)

// Notification is one SSE event and the audience it is for.
type Notification struct {
	Audience Audience `json:"audience"`
	Event    string   `json:"event"` // SSE event name
	Data     string   `json:"data"`  // plain text, rendered by the HTTP layer
	Level    Level    `json:"level,omitempty"`
	Code     Code     `json:"code,omitempty"`
}

// IsToast reports whether the notification is a message to show in the notification stack
// (message/error), as opposed to a signal like node-state, whose data is written as escaped plain
// text with no notification markup.
func (n Notification) IsToast() bool {
	return n.Event == eventMessage || n.Event == eventError
}
