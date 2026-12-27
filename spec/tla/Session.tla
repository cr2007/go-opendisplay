---------------------------- MODULE Session ----------------------------
(* The firmware 2.x encrypted session, after the 0x0050 handshake.

   Both directions use one session key and the nonce session_id || counter.
   CCM reads nonce bytes 3..15, so two frames with the same counter have the
   same (key, nonce) in either direction.

   Client (session.go): its counter starts at ClientStart and grows by 1 per
   sealed frame. open() accepts a reply counter above the last accepted one. It
   refuses a counter of 2^63 or more: such a frame is a command that somebody
   sent back (RefuseOwn).

   Device (Firmware src/encryption.cpp, src/nonce_window.h): its counter
   starts at 0 and grows by 1 per reply. od_nonce_check() accepts a counter
   above last_seen, or one at most Window-1 behind that the bitmap has not
   marked. od_nonce_commit() marks it.

   The network keeps every frame, so the attacker can replay and reorder any
   frame at any time, and send it back to its sender: both directions have one
   key, so the tag of such a frame is good. It cannot forge a frame: the CCM tag
   stops that.

   A renew (Device.renewFor, also after a config save, which ends the session on
   a 2.x display) makes a new key from two new random nonces and starts both
   counters again. No key serves two sessions, so one session is enough here.

   Firmware 3.x (sec2.go) is not in this model: each direction has its own key
   and its own first nonce byte (sec2Nonce), so the two never share a nonce. *)
EXTENDS Integers, Sequences

CONSTANTS ClientStart, \* first client counter (2^63 in Go, 0 before the fix)
          RefuseOwn,   \* TRUE: open() refuses a counter of ClientStart or more
          Sends,       \* frames each side seals in a run
          Window       \* OD_NONCE_BACKWARD_BITS (256 in the firmware)

VARIABLES cc,      \* next client counter
          dc,      \* next device counter
          net,     \* all frames ever sent: [dir, ctr]
          used,    \* counters used as a nonce under the key, both directions
          reuse,   \* TRUE when a sender used a counter that was used before
          last,    \* device last_seen
          marks,   \* device bitmap: offsets behind last that are consumed
          devOK,   \* frames the device accepted, with repeats
          cliLast, \* client lastIn, or -1 before the first reply
          cliOK    \* frames the client accepted, with repeats

vars == <<cc, dc, net, used, reuse, last, marks, devOK, cliLast, cliOK>>

Init == /\ cc = ClientStart /\ dc = 0
        /\ net = {} /\ used = {} /\ reuse = FALSE
        /\ last = 0 /\ marks = {}
        /\ devOK = <<>> /\ cliLast = -1 /\ cliOK = <<>>

Seal(c) == /\ reuse' = (reuse \/ c \in used)
           /\ used' = used \cup {c}

ClientSend == /\ cc < ClientStart + Sends
              /\ Seal(cc)
              /\ net' = net \cup {[dir |-> "c", ctr |-> cc]}
              /\ cc' = cc + 1
              /\ UNCHANGED <<dc, last, marks, devOK, cliLast, cliOK>>

\* od_nonce_check: a fresh device treats last_seen = 0 as not yet consumed.
DevAccepts(c) == IF c = last THEN 0 \notin marks
                 ELSE IF c > last THEN TRUE
                 ELSE (last - c < Window /\ (last - c) \notin marks)

\* od_nonce_commit: a forward move shifts the bitmap and drops what falls out.
Commit(c) == IF c = last THEN /\ marks' = marks \cup {0} /\ last' = last
             ELSE IF c < last THEN /\ marks' = marks \cup {last - c} /\ last' = last
             ELSE /\ last' = c
                  /\ marks' = {0} \cup {m + (c - last) : m \in {x \in marks : x + (c - last) < Window}}

\* The device opens a command and seals one reply to it.
DeviceRecv == \E f \in net :
                /\ dc < Sends /\ DevAccepts(f.ctr)
                /\ Commit(f.ctr)
                /\ devOK' = Append(devOK, f)
                /\ Seal(dc)
                /\ net' = net \cup {[dir |-> "d", ctr |-> dc]}
                /\ dc' = dc + 1
                /\ UNCHANGED <<cc, cliLast, cliOK>>

\* session.go open(): only a counter above lastIn passes, and none of the client.
ClientRecv == \E f \in net :
                /\ f.ctr > cliLast /\ (RefuseOwn => f.ctr < ClientStart)
                /\ cliLast' = f.ctr
                /\ cliOK' = Append(cliOK, f)
                /\ UNCHANGED <<cc, dc, net, used, reuse, last, marks, devOK>>

Next == ClientSend \/ DeviceRecv \/ ClientRecv

Spec == Init /\ [][Next]_vars

NoRepeat(s) == \A i, j \in 1..Len(s) : i # j => s[i] # s[j]
From(dir, s) == \A i \in 1..Len(s) : s[i].dir = dir

\* No two frames under the session key share a nonce.
NoNonceReuse == ~reuse
\* A replayed command never runs twice, and a reply never runs as a command.
DeviceRunsOnce == NoRepeat(devOK) /\ From("c", devOK)
\* A replayed reply never counts twice.
ClientTakesOnce == NoRepeat(cliOK)
\* A command that somebody sent back never counts as a reply.
NoReflection == From("d", cliOK)

TypeOK == /\ cc \in Nat /\ dc \in Nat /\ last \in Nat
          /\ marks \subseteq 0..(Window - 1) /\ cliLast \in Int

=============================================================================
