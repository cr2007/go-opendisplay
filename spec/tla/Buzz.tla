------------------------------ MODULE Buzz ------------------------------
(* A melody of several buzzer frames, and what can go wrong while it plays.

   Code: cmd/opendisplay buzz.go (frames, playOn, play), and device.go (Buzzer,
   StopBuzzer, waitBuzzer). play sends frame i, waits
   for its ACK, waits until the planned length of frame i has passed since
   the send, and then sends frame i + 1. It returns after the ACK of the last
   frame, so the next call can then run, for example an upload.

   Ctrl-C ends the context of the command. playOn then keeps the link until the
   stop frame has its reply, for at most 2 s more (stopGrace). While the ACK of
   a frame is open, play waits for it, and the stop frame goes out after it.
   Before 2026-12-28, Ctrl-C closed the link at once (CloseFirst). While play
   waited for the next frame, the stop frame and the close raced. While an ACK
   was open, the close ended the wait for it, and no stop frame went out.
   When the ACK is lost, no stop frame goes out: that is a Drop here.

   An upload waits until the melody ends (waitBuzzer). It does not see the
   buzzer: Buzzer notes the time of the send plus the longest play time. That
   note is in the Device, so a new link or another process does not have it.
   After that wait, the upload sends at least a START and an END, and reads the
   reply of the START, before the refresh starts: U ticks.
   An open ACK with the link up is not here: Buzzer waits 30 s for it, and no
   frame plays for longer.

   Firmware 3.x (Firmware_Unified b716842, shared/core/od_buzzer.c): a valid
   frame stops the melody that plays and starts the new one at once (:164);
   there is no queue. The ACK comes after the first tone starts. A step ends
   at "service time + length" (:178-183), so a late service makes the frame
   longer (slip). Each frame stops at 30 s (:172). An e-paper refresh on
   ESP32 runs on the loop task, so the note that plays holds for the whole
   refresh. A disconnect does not stop the melody. A frame with one pattern
   of 0 steps stops the melody at once.

   Time is in ticks. A write reaches the display after 0 to J ticks. *)
EXTENDS Naturals

CONSTANTS N,           \* frames in the melody
          L,           \* planned length of each frame
          J,           \* largest delay of a write
          S,           \* largest slip of a frame, which the client counts too (MaxPlayTime)
          Cap,         \* the firmware stops a frame after Cap ticks
          R,           \* length of a refresh
          U,           \* shortest time from the end of the wait to the refresh
          H,           \* last tick of the model
          StopOnCancel, \* play sends a stop frame when its context ends
          CloseFirst,  \* Ctrl-C closes the link at once, not after the stop frame
          WaitForBuzz, \* an upload waits for the noted end of the melody
          Keep,        \* that note is made at the send, and a new link still has it
          Margin       \* frames plans each frame at most Cap - Margin

VARIABLES t,        \* the clock
          cpc,      \* client: "ack", "wait", "stopping", "done", "cancel", "fail"
          ci,       \* the frame that the client sends now or next
          sentAt,   \* when the client sent frame ci
          until,    \* the noted end of the melody (buzzUntil)
          air,      \* frame in flight: [f, at], f = 0 is the stop frame
          dev,      \* buzzer: [f, till], f = 0 is silence
          up,       \* the link of the melody is up
          upl,      \* the next upload: "idle", "send", "refresh", "end"
          uAt,      \* start of the refresh, then its end
          stopAt,   \* when Ctrl-C came with the link up, or H + 1
          lastEnd,  \* when the previous frame ended, or H + 1
          started,  \* the last frame that started
          cut,      \* most ticks that a frame lost to the next frame
          gap,      \* largest silence between two frames
          held,     \* a note played through a refresh: "no", "same" link or "new" link
          capCut    \* the 30 s cap stopped a frame early

vars == <<t, cpc, ci, sentAt, until, air, dev, up, upl, uAt, stopAt, lastEnd,
          started, cut, gap, held, capCut>>

None == [f |-> N + 1, at |-> H + 1]
Max(a, b) == IF a > b THEN a ELSE b
Planned == IF L + Margin > Cap THEN Cap - Margin ELSE L
Length(s) == IF Planned + s > Cap THEN Cap ELSE Planned + s

Init == /\ t = 0 /\ cpc = "ack" /\ ci = 1 /\ sentAt = 0
        /\ until = (IF Keep THEN Length(S) ELSE 0)
        /\ air \in {[f |-> 1, at |-> d] : d \in 0..J}
        /\ dev = [f |-> 0, till |-> 0] /\ up = TRUE /\ upl = "idle"
        /\ uAt = H + 1 /\ stopAt = H + 1 /\ lastEnd = H + 1
        /\ started = 0 /\ cut = 0 /\ gap = 0 /\ held = "no" /\ capCut = FALSE

StopFrame == \E d \in 0..J : air' = [f |-> 0, at |-> t + d]
Hold == held' = IF up THEN "same" ELSE IF held = "same" THEN held ELSE "new"

----------------------------------------------------------------------------
\* The display takes the frame in flight, and the client gets the ACK. After a
\* Ctrl-C that waited for this ACK, the stop frame goes out now.
Arrive == /\ air.at = t /\ up
          /\ \E s \in 0..S :
               /\ cut' = IF dev.f # 0 /\ air.f # 0 /\ t < dev.till THEN Max(cut, dev.till - t) ELSE cut
               /\ gap' = IF dev.f = 0 /\ air.f > 1 /\ lastEnd <= t THEN Max(gap, t - lastEnd) ELSE gap
               /\ capCut' = (capCut \/ (air.f # 0 /\ Planned + s > Cap))
               /\ dev' = IF air.f = 0 THEN [f |-> 0, till |-> t]
                         ELSE [f |-> air.f, till |-> t + Length(s)]
          /\ started' = IF air.f # 0 THEN air.f ELSE started
          /\ until' = IF air.f = 0 THEN 0 ELSE IF cpc = "ack" THEN sentAt + Length(S) ELSE until
          /\ IF cpc = "stopping" THEN StopFrame /\ cpc' = "cancel"
             ELSE /\ air' = None
                  /\ cpc' = IF cpc = "ack" THEN (IF ci = N THEN "done" ELSE "wait") ELSE cpc
          /\ UNCHANGED <<t, ci, sentAt, up, upl, uAt, stopAt, lastEnd, held>>

\* The frame ends; during a refresh the note holds.
End == /\ dev.f # 0 /\ dev.till = t
       /\ IF upl = "refresh"
            THEN dev' = [dev EXCEPT !.till = uAt] /\ Hold /\ UNCHANGED lastEnd
            ELSE dev' = [f |-> 0, till |-> t] /\ lastEnd' = t /\ UNCHANGED held
       /\ UNCHANGED <<t, cpc, ci, sentAt, until, air, up, upl, uAt, stopAt, started, cut, gap, capCut>>

\* play sends the next frame when the planned length of the last one passed.
Send == /\ cpc = "wait" /\ t = sentAt + Planned /\ up
        /\ \E d \in 0..J : air' = [f |-> ci + 1, at |-> t + d]
        /\ cpc' = "ack" /\ ci' = ci + 1 /\ sentAt' = t
        /\ until' = IF Keep THEN t + Length(S) ELSE until
        /\ UNCHANGED <<t, dev, up, upl, uAt, stopAt, lastEnd, started, cut, gap, held, capCut>>

\* Ctrl-C while play waits for an ACK or for the end of a frame.
Cancel == /\ cpc \in {"ack", "wait"} /\ up /\ stopAt' = t
          /\ IF StopOnCancel /\ cpc = "wait" THEN StopFrame ELSE UNCHANGED air
          /\ cpc' = IF StopOnCancel /\ cpc = "ack" /\ ~CloseFirst THEN "stopping" ELSE "cancel"
          /\ UNCHANGED <<t, ci, sentAt, until, dev, up, upl, uAt, lastEnd, started, cut, gap, held, capCut>>

\* The close of the link that the same Ctrl-C started. A frame in flight is lost.
Shut == /\ CloseFirst /\ cpc = "cancel" /\ up
        /\ up' = FALSE /\ air' = None
        /\ UNCHANGED <<t, cpc, ci, sentAt, until, dev, upl, uAt, stopAt, lastEnd, started, cut, gap, held, capCut>>

\* The link drops, or a buzz that is done ends its process: the frame in flight
\* is lost, and an open call gets an error. Nothing can stop the buzzer then, so
\* SilentAfterStop no longer applies.
Drop == /\ up /\ up' = FALSE /\ air' = None /\ stopAt' = H + 1
        /\ cpc' = IF cpc \in {"ack", "wait", "stopping"} THEN "fail" ELSE cpc
        /\ UNCHANGED <<t, ci, sentAt, until, dev, upl, uAt, lastEnd, started, cut, gap, held, capCut>>

\* The next call is an upload: on this link, or on a new one after a close.
Upload == /\ cpc \in {"done", "cancel", "fail"} /\ upl = "idle" /\ air = None
          /\ cpc = "cancel" /\ CloseFirst => ~up
          /\ upl' = "send"
          /\ uAt' = U + (IF WaitForBuzz /\ (up \/ Keep) THEN Max(t, until) ELSE t)
          /\ UNCHANGED <<t, cpc, ci, sentAt, until, air, dev, up, stopAt, lastEnd, started, cut, gap, held, capCut>>

\* The refresh starts. A frame that ends at the same tick ends first.
Refresh == /\ upl = "send" /\ uAt = t /\ ~(dev.f # 0 /\ dev.till = t)
           /\ upl' = "refresh" /\ uAt' = t + R
           /\ IF dev.f # 0 THEN Hold ELSE UNCHANGED held
           /\ UNCHANGED <<t, cpc, ci, sentAt, until, air, dev, up, stopAt, lastEnd, started, cut, gap, capCut>>

RefreshEnd == /\ upl = "refresh" /\ uAt = t /\ upl' = "end"
              /\ UNCHANGED <<t, cpc, ci, sentAt, until, air, dev, up, uAt, stopAt, lastEnd, started, cut, gap, held, capCut>>

\* Time moves on only when nothing is due now.
Due == \/ (air.at = t /\ up) \/ (dev.f # 0 /\ dev.till = t)
       \/ (cpc = "wait" /\ t = sentAt + Planned /\ up)
       \/ (upl \in {"send", "refresh"} /\ uAt = t)
Tick == /\ t < H /\ ~Due /\ t' = t + 1
        /\ UNCHANGED <<cpc, ci, sentAt, until, air, dev, up, upl, uAt, stopAt, lastEnd, started, cut, gap, held, capCut>>

Next == Arrive \/ End \/ Send \/ Cancel \/ Shut \/ Drop \/ Upload \/ Refresh \/ RefreshEnd \/ Tick
Spec == Init /\ [][Next]_vars

----------------------------------------------------------------------------
\* Frames play in order, each once, and all of them play before play is done.
InOrder == started \in {ci - 1, ci} /\ (cpc = "done" => started = N)
\* The client frame never stops the frame before it early.
NoCut == cut = 0
\* It stops it early by at most one write delay and one slip.
CutBound == cut <= J + S
\* The silence between two frames is at most one write delay.
GapBound == gap <= J
\* After Ctrl-C with the link up, the buzzer is silent within two write delays:
\* the one of the frame in flight and the one of the stop frame.
SilentAfterStop == (t > stopAt + 2 * J) => dev.f = 0
\* No note plays through a refresh.
NoHeldTone == held = "no"
\* No note plays through a refresh on the link that played it.
NoHeldOnLink == held # "same"
\* The 30 s cap never stops a frame early.
NoCapCut == ~capCut
=============================================================================
