package main

import "testing"

func TestPreviewOldClearKeepsNewMessage(t *testing.T) {
	m := testPreview(t)
	drive(m, doneMsg{text: "Sent."})
	first := m.shown
	drive(m, doneMsg{text: "Volume set."})
	drive(m, clearMsg{first})
	if m.status != "Volume set." {
		t.Errorf("status %q, want %q: the timer of the first message cleared the second one", m.status, "Volume set.")
	}
	drive(m, clearMsg{m.shown})
	if m.status != "" {
		t.Errorf("status %q after its own timer, want none", m.status)
	}
}
