package bridge

// RawJS is a ui.Commands of ops, a JSON array of the browser runtime's
// ops already encoded (json.RawMessage), as EncodeJS writes them: how a
// host's pushed commands (package live/host) reach a session's PushJS.
var RawJS func(ops []byte) any
