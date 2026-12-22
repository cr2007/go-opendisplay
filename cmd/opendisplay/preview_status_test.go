package main

import (
	"testing"
	"time"
)

func TestPreviewOldClearKeepsNewMessage(t *testing.T) {
	m := testPreview(t)
	first := time.Now()
	drive(m, doneMsg{text: "Sent."})
	drive(m, doneMsg{text: "Volume set."})
	drive(m, clearMsg{first})
	if m.status != "Volume set." {
		t.Errorf("status %q, want %q: the timer of the first message cleared the second one", m.status, "Volume set.")
	}
	drive(m, clearMsg{m.shownAt})
	if m.status != "" {
		t.Errorf("status %q after its own timer, want none", m.status)
	}
}
