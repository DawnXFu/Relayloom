package desktop

import "time"

// timestamp formats one instant for a persisted or displayed field. Task and
// resource payloads are part of the workspace format, so the layout is fixed.
func timestamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }
