------------------------------ MODULE Buzz ------------------------------
(* A melody of several buzzer frames, and what can go wrong while it plays.

   Code: cmd/opendisplay buzz.go (frames, play). play sends frame i, waits
   for its ACK, waits until the planned length of frame i has passed since
   the send, and then sends frame i + 1. It returns after the ACK of the last
   frame, so serve can then run the next call, for example an upload.

   Firmware 3.x (Firmware_Unified b716842, shared/core/od_buzzer.c): a valid
   frame stops the melody that plays and starts the new one at once (:164);
   there is no queue. The ACK comes after the first tone starts. A step ends
   at "service time + length" (:178-183), so a late service makes the frame
   longer (slip). Each frame stops at 30 s (:172). An e-paper refresh on
   ESP32 runs on the loop task, so the note that plays holds for the whole
   refresh. A disconnect does not stop the melody. A frame with one pattern
   of 0 steps stops the melody at once.

   Time is in ticks. A write reaches the display after 0 to J ticks.

   The three switches are fixes. FALSE gives the behaviour of the code of
   2026-12-22. *)
EXTENDS Naturals

CONSTANTS N,           \* frames in the melody
          L,           \* planned length of each frame
          J,           \* largest delay of a write
          S,           \* largest slip of a frame
          Cap,         \* the firmware stops a frame after Cap ticks
          R,           \* length of a refresh
          H,           \* last tick of the model
          StopOnCancel, \* play sends a stop frame when its context ends
          WaitForBuzz, \* a refresh waits until the melody ends
          Margin       \* frames plans each frame at most Cap - Margin

VARIABLES t,        \* the clock
          cpc,      \* client: "ack", "wait", "done", "cancel", "fail"
          ci,       \* the frame that the client sends now or next
          sentAt,   \* when the client sent frame ci
          air,      \* frame in flight: [f, at], f = 0 is the stop frame
          dev,      \* buzzer: [f, till], f = 0 is silence
          up,       \* the link is up
          upl,      \* the next call: "idle", "wait", "refresh", "end"
          rEnd,     \* end of the refresh
          stopAt,   \* when Ctrl-C came with the link up, or H + 1
          lastEnd,  \* when the previous frame ended, or H + 1
          started,  \* the last frame that started
          cut,      \* a frame stopped a frame that had not ended
          gap,      \* largest silence between two frames
          held,     \* a note played through a refresh
          capCut    \* the 30 s cap stopped a frame early

vars == <<t, cpc, ci, sentAt, air, dev, up, upl, rEnd, stopAt, lastEnd,
          started, cut, gap, held, capCut>>

None == [f |-> N + 1, at |-> H + 1]
Planned == IF L + Margin > Cap THEN Cap - Margin ELSE L

Init == /\ t = 0 /\ cpc = "ack" /\ ci = 1 /\ sentAt = 0
        /\ air \in {[f |-> 1, at |-> d] : d \in 0..J}
        /\ dev = [f |-> 0, till |-> 0] /\ up = TRUE /\ upl = "idle"
        /\ rEnd = H + 1 /\ stopAt = H + 1 /\ lastEnd = H + 1
        /\ started = 0 /\ cut = FALSE /\ gap = 0 /\ held = FALSE /\ capCut = FALSE

----------------------------------------------------------------------------
\* The display takes the frame in flight.
Arrive == /\ air.at = t /\ up
          /\ \E s \in 0..S :
               /\ cut' = (cut \/ (dev.f # 0 /\ air.f # 0 /\ t < dev.till))
               /\ gap' = IF dev.f = 0 /\ air.f > 1 /\ lastEnd <= t
                           THEN IF t - lastEnd > gap THEN t - lastEnd ELSE gap
                           ELSE gap
               /\ capCut' = (capCut \/ (air.f # 0 /\ Planned + s > Cap))
               /\ dev' = IF air.f = 0 THEN [f |-> 0, till |-> t]
                         ELSE [f |-> air.f,
                               till |-> t + (IF Planned + s > Cap THEN Cap ELSE Planned + s)]
          /\ started' = IF air.f # 0 THEN air.f ELSE started
          /\ air' = None
          /\ cpc' = IF cpc = "ack" THEN (IF ci = N THEN "done" ELSE "wait") ELSE cpc
          /\ UNCHANGED <<t, ci, sentAt, up, upl, rEnd, stopAt, lastEnd, held>>

\* The frame ends; during a refresh the note holds.
End == /\ dev.f # 0 /\ dev.till = t
       /\ IF upl = "refresh"
            THEN /\ dev' = [dev EXCEPT !.till = rEnd] /\ held' = TRUE
                 /\ UNCHANGED lastEnd
            ELSE /\ dev' = [f |-> 0, till |-> t] /\ lastEnd' = t
                 /\ UNCHANGED held
       /\ UNCHANGED <<t, cpc, ci, sentAt, air, up, upl, rEnd, stopAt, started, cut, gap, capCut>>

\* play sends the next frame when the planned length of the last one passed.
Send == /\ cpc = "wait" /\ t = sentAt + Planned /\ up
        /\ \E d \in 0..J : air' = [f |-> ci + 1, at |-> t + d]
        /\ cpc' = "ack" /\ ci' = ci + 1 /\ sentAt' = t
        /\ UNCHANGED <<t, dev, up, upl, rEnd, stopAt, lastEnd, started, cut, gap, held, capCut>>

\* Ctrl-C while play waits.
Cancel == /\ cpc \in {"ack", "wait"} /\ air = None
          /\ cpc' = "cancel"
          /\ IF StopOnCancel /\ up
               THEN \E d \in 0..J : air' = [f |-> 0, at |-> t + d]
               ELSE UNCHANGED air
          /\ stopAt' = IF up THEN t ELSE stopAt
          /\ UNCHANGED <<t, ci, sentAt, dev, up, upl, rEnd, lastEnd, started, cut, gap, held, capCut>>

\* The link drops: the frame in flight is lost, the client gets an error.
\* Nothing can stop the buzzer then, so SilentAfterStop no longer applies.
Drop == /\ up /\ cpc # "done"
        /\ up' = FALSE /\ air' = None /\ stopAt' = H + 1
        /\ cpc' = IF cpc \in {"ack", "wait"} THEN "fail" ELSE cpc
        /\ UNCHANGED <<t, ci, sentAt, dev, upl, rEnd, lastEnd, started, cut, gap, held, capCut>>

\* After buzz returns, serve runs the next call, an upload with a refresh.
Upload == /\ cpc \in {"done", "cancel", "fail"} /\ upl = "idle" /\ air = None
          /\ IF WaitForBuzz /\ dev.f # 0
               THEN upl' = "wait" /\ UNCHANGED <<rEnd, held>>
               ELSE /\ upl' = "refresh" /\ rEnd' = t + R
                    /\ held' = (held \/ dev.f # 0)
          /\ UNCHANGED <<t, cpc, ci, sentAt, air, dev, up, stopAt, lastEnd, started, cut, gap, capCut>>

Refresh == /\ upl = "wait" /\ dev.f = 0
           /\ upl' = "refresh" /\ rEnd' = t + R
           /\ UNCHANGED <<t, cpc, ci, sentAt, air, dev, up, stopAt, lastEnd, started, cut, gap, held, capCut>>

RefreshEnd == /\ upl = "refresh" /\ rEnd = t /\ upl' = "end"
              /\ UNCHANGED <<t, cpc, ci, sentAt, air, dev, up, rEnd, stopAt, lastEnd, started, cut, gap, held, capCut>>

\* Time moves on only when nothing is due now.
Due == \/ (air.at = t /\ up) \/ (dev.f # 0 /\ dev.till = t)
       \/ (cpc = "wait" /\ t = sentAt + Planned /\ up)
       \/ (upl = "refresh" /\ rEnd = t)
Tick == /\ t < H /\ ~Due /\ t' = t + 1
        /\ UNCHANGED <<cpc, ci, sentAt, air, dev, up, upl, rEnd, stopAt, lastEnd, started, cut, gap, held, capCut>>

Next == Arrive \/ End \/ Send \/ Cancel \/ Drop \/ Upload \/ Refresh \/ RefreshEnd \/ Tick
Spec == Init /\ [][Next]_vars

----------------------------------------------------------------------------
\* Frames play in order, each once.
InOrder == started <= ci
\* The client frame never stops the frame before it early.
NoCut == ~cut
\* The silence between two frames is at most one write delay.
GapBound == gap <= J
\* After Ctrl-C with the link up, the buzzer is silent within one write delay.
SilentAfterStop == (t > stopAt + J) => dev.f = 0
\* No note plays through a refresh.
NoHeldTone == ~held
\* The 30 s cap never stops a frame early.
NoCapCut == ~capCut
=============================================================================
