----------------------------- MODULE Pipe -----------------------------
(* PIPE_WRITE data transfer (0x0081): selective repeat over 8-bit sequence
   numbers.

   Device: Firmware src/display_service.cpp handlePipeWriteData,
   pipeUpdateHighestSeen, pipeChunkReceived, pipeBuildAckPayload, and the same
   rules in Firmware_Unified shared/core/od_pipe.c. The real sequence space is
   256, the mask 32 bits, the window at most 32 and the reorder queue
   window + 1 slots. Here S, M, W and W + 1 are small, so a short transfer
   wraps the sequence space.

   Client: upload.go pipeSender (fill, repair, wait, probe, ack) and
   protocol.AckedIndexes. It sends new chunks inside the window, resends a
   chunk below the highest ACKed one, and probes with the window base on a
   timeout or at a short tail. The rewind is not here: it is only for a device
   with no selective repeat, and both firmwares always have it.

   Links: data frames keep their order but can get lost. ACKs can get lost.
   With AckFIFO FALSE they also come back repeated and in any order. The
   device may or may not send an ACK after each frame, which covers every
   cadence and rate limit. *)
EXTENDS Integers, Sequences, FiniteSets

CONSTANTS K,      \* chunks in the transfer
          S,      \* sequence space (256)
          W,      \* negotiated window (at most 32)
          M,      \* ACK mask bits (32)
          Budget, \* data frames the client may send, with resends
          AckFIFO, \* TRUE: ACKs keep their order (Linux, bluez_linux.go notify)
          Forge    \* TRUE: the client takes a plaintext ACK that anyone can send (before the fix)

Slots == W + 1   \* PIPE_REORDER_SLOTS
Mod(x) == ((x % S) + S) % S

VARIABLES base, next, acked, highest, sends, \* client
          c2d, acks,                         \* links
          e, queue, hasRx, hs, stream, fatal, collision \* device

vars == <<base, next, acked, highest, sends, c2d, acks, e, queue, hasRx, hs, stream, fatal, collision>>

Init == /\ base = 0 /\ next = 0 /\ acked = {} /\ highest = -1 /\ sends = 0
        /\ c2d = <<>> /\ acks = <<>>
        /\ e = 0 /\ queue = {} /\ hasRx = FALSE /\ hs = 0 /\ stream = <<>>
        /\ fatal = FALSE /\ collision = FALSE

----------------------------------------------------------------------------
\* Client

Put(i) == /\ sends < Budget
          /\ c2d' = Append(c2d, [seq |-> Mod(i), abs |-> i])
          /\ sends' = sends + 1

SendNew == /\ next < K /\ next - base < W /\ Put(next)
           /\ next' = next + 1
           /\ UNCHANGED <<base, acked, highest, acks, e, queue, hasRx, hs, stream, fatal, collision>>

Resend == \E m \in base..(next - 1) :
            /\ m < highest /\ m \notin acked /\ Put(m)
            /\ UNCHANGED <<base, next, acked, highest, acks, e, queue, hasRx, hs, stream, fatal, collision>>

Probe == \E m \in base..(next - 1) :
         /\ m \notin acked /\ Put(m)
         /\ UNCHANGED <<base, next, acked, highest, acks, e, queue, hasRx, hs, stream, fatal, collision>>

\* protocol.AckedIndexes: place the 8-bit highest_seen near the window base.
Place(h8) == LET d0 == Mod(h8 - base)
                 d  == IF d0 > S \div 2 THEN d0 - S ELSE d0
             IN base + d

RECURSIVE FirstGap(_, _)
FirstGap(b, a) == IF b < K /\ b \in a THEN FirstGap(b + 1, a) ELSE b

\* Reordered: any ACK sent so far, again and again. FIFO: the oldest, once.
TakeAck == \E k \in 1..Len(acks) :
             /\ AckFIFO => k = 1
             /\ LET a     == acks[k]
                    h     == Place(a.hs)
                    named == ({h} \cup {h - 1 - i : i \in a.mask}) \cap 0..(next - 1)
                    a2    == acked \cup named
                IN /\ acked' = a2
                   /\ highest' = IF named = {} THEN highest
                                 ELSE LET mx == CHOOSE x \in named : \A y \in named : y <= x
                                      IN IF mx > highest THEN mx ELSE highest
                   /\ base' = FirstGap(base, a2)
             /\ acks' = IF AckFIFO THEN Tail(acks) ELSE acks
             /\ UNCHANGED <<next, sends, c2d, e, queue, hasRx, hs, stream, fatal, collision>>

LoseAck == /\ AckFIFO /\ acks # <<>> /\ acks' = Tail(acks)
           /\ UNCHANGED <<base, next, acked, highest, sends, c2d, e, queue, hasRx, hs, stream, fatal, collision>>

----------------------------------------------------------------------------
\* Device

InQueue(c) == \E q \in queue : q.seq = c
\* pipeChunkReceived: below expected within the accepted depth, or queued.
Received(c) == LET below == Mod(Mod(e) - 1 - c)
                   depth == IF e < M THEN e ELSE M
               IN below < depth \/ InQueue(c)

AckNow == [hs |-> IF hasRx THEN hs ELSE Mod(e - 1),
           mask |-> {i \in 0..(M - 1) : Received(Mod((IF hasRx THEN hs ELSE Mod(e - 1)) - 1 - i))}]

NewHs(c) == IF ~hasRx THEN c
            ELSE LET f == Mod(c - hs) IN IF f # 0 /\ f <= M THEN c ELSE hs

\* The drain loop after an in-order frame.
RECURSIVE Drain(_, _, _)
Drain(x, q, st) == IF \E r \in q : r.seq = Mod(x)
                   THEN LET r == CHOOSE r \in q : r.seq = Mod(x)
                        IN Drain(x + 1, q \ {r}, Append(st, r.abs))
                   ELSE [e |-> x, q |-> q, st |-> st]

Lose == /\ c2d # <<>> /\ c2d' = Tail(c2d)
        /\ UNCHANGED <<base, next, acked, highest, sends, acks, e, queue, hasRx, hs, stream, fatal, collision>>

\* Process the head frame; then send an ACK or not.
Deliver == /\ c2d # <<>> /\ ~fatal
           /\ LET f    == Head(c2d)
                  fwd  == Mod(f.seq - e)
                  back == Mod(e - f.seq)
                  slot == f.seq % Slots
                  old  == {q \in queue : q.seq % Slots = slot}
              IN \/ /\ fwd = 0
                    /\ LET d == Drain(e + 1, queue, Append(stream, f.abs))
                       IN /\ e' = d.e /\ queue' = d.q /\ stream' = d.st
                    /\ hs' = NewHs(f.seq) /\ hasRx' = TRUE
                    /\ UNCHANGED <<fatal, collision>>
                 \/ /\ fwd # 0 /\ fwd < W
                    /\ collision' = (collision \/ \E q \in old : q.seq # f.seq)
                    /\ queue' = (queue \ old) \cup {[seq |-> f.seq, abs |-> f.abs]}
                    /\ fatal' = (Cardinality(queue') >= Slots) \* overflow NACK 0x03
                    /\ hs' = NewHs(f.seq) /\ hasRx' = TRUE
                    /\ UNCHANGED <<e, stream>>
                 \/ /\ fwd >= W /\ back <= W   \* stale or repeated: drop it
                    /\ UNCHANGED <<e, queue, hs, hasRx, stream, fatal, collision>>
                 \/ /\ fwd >= W /\ back > W    \* NACK 0x04, fatal
                    /\ fatal' = TRUE
                    /\ UNCHANGED <<e, queue, hs, hasRx, stream, collision>>
           /\ c2d' = Tail(c2d)
           /\ \/ acks' = acks
              \/ acks' = Append(acks, [hs |-> IF hasRx' THEN hs' ELSE Mod(e' - 1),
                                     mask |-> LET h8 == IF hasRx' THEN hs' ELSE Mod(e' - 1)
                                                  dep == IF e' < M THEN e' ELSE M
                                              IN {i \in 0..(M - 1) :
                                                    LET c == Mod(h8 - 1 - i)
                                                    IN Mod(Mod(e') - 1 - c) < dep \/ \E q \in queue' : q.seq = c}])
           /\ UNCHANGED <<base, next, acked, highest, sends>>

\* A 7-byte plaintext 00 81 frame. Before the fix, device.go read gave it to the
\* pipe also in a session. Now acceptPlain (session.go, sec2.go) refuses it.
ForgeAck == /\ Forge /\ Len(acks) < 3
            /\ \E h8 \in 0..(S - 1), m \in SUBSET (0..(M - 1)) :
                 acks' = Append(acks, [hs |-> h8, mask |-> m])
            /\ UNCHANGED <<base, next, acked, highest, sends, c2d, e, queue, hasRx, hs, stream, fatal, collision>>

Next == ForgeAck \/ SendNew \/ Resend \/ Probe \/ TakeAck \/ LoseAck \/ Lose \/ Deliver

Spec == Init /\ [][Next]_vars

----------------------------------------------------------------------------
\* The panel gets chunk 0, 1, 2, ... in order, each once.
StreamInOrder == \A j \in 1..Len(stream) : stream[j] = j - 1
\* The client marks a chunk done only when the device holds it.
AckedTrue == \A i \in acked : i < e \/ [seq |-> Mod(i), abs |-> i] \in queue
\* A correct client never draws a fatal NACK.
NoFatal == ~fatal
\* Two live chunks never share a reorder slot.
NoCollision == ~collision
\* When the client is done, the device has every chunk.
DoneMeansAll == base >= K => e = K
=============================================================================
