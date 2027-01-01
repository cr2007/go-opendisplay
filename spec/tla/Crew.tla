------------------------------- MODULE Crew -------------------------------
(* The JPEG reader with several threads, and the lock that they share.

   Code: internal/fastjpeg crew.go (work, take, join). Each thread takes a part of
   the file, and reads it from a guessed start. The parts join in their order,
   under the lock: then the true start of the next part is known. A joined part with
   good units is painted by the next thread that comes. A thread waits when there is
   no part to paint and no buffer to read into. A thread that gives back a part joins
   what it can, and then wakes all the others.

   Good is the set of parts that agree with their guess; the others are read again
   during the join, and need no paint. Cut is a part with a fault; 0 is no fault. TLC
   tries each choice. *)
EXTENDS Naturals, Sequences, FiniteSets, TLC

CONSTANTS T,       \* threads, all equal
          C,       \* parts of the file
          Wake,    \* a thread that gives back a part wakes the others
          Ordered  \* only the next part can join

VARIABLES good, cut,
          pc,      \* of each thread: "take", "work", "wait", "gone"
          held,    \* its buffer, or 0
          state,   \* of each buffer: "free", "busy", "guessed", "joined"
          number,  \* the part in each buffer
          next,    \* the next part to read
          joins,   \* the parts that joined, in order
          paints,  \* how often each part was painted
          fault

vars == <<good, cut, pc, held, state, number, next, joins, paints, fault>>
Buffers == 1..(Cardinality(T) + 1)
Equal == Permutations(T)
First(set) == CHOOSE b \in set : \A c \in set : b <= c

Init == /\ good \in SUBSET (1..C) /\ cut \in 0..C
        /\ pc = [t \in T |-> "take"] /\ held = [t \in T |-> 0]
        /\ state = [b \in Buffers |-> "free"] /\ number = [b \in Buffers |-> 0]
        /\ next = 1 /\ joins = <<>> /\ paints = [n \in 1..C |-> 0] /\ fault = FALSE

(* Join all parts that can join now: gives the states, the order and the fault. *)
RECURSIVE Join(_, _, _)
Join(s, j, f) ==
  LET ready == {b \in Buffers : s[b] = "guessed" /\ (~Ordered \/ number[b] = Len(j) + 1)}
  IN IF f \/ ready = {} THEN <<s, j, f>>
     ELSE LET b == First(ready)
              n == number[b]
              to == IF n \in good /\ n # cut THEN "joined" ELSE "free"
          IN Join([s EXCEPT ![b] = to], Append(j, n), n = cut)

(* What a thread does with the lock: look for a part, or wait, or end. *)
Look(t, s, f) ==
  LET painted == {b \in Buffers : s[b] = "joined"}
      empty == {b \in Buffers : s[b] = "free"}
  IN IF f
     THEN /\ pc' = [pc EXCEPT ![t] = "gone"] /\ held' = [held EXCEPT ![t] = 0]
          /\ state' = s /\ UNCHANGED <<number, next>>
     ELSE IF painted # {}
     THEN \E b \in painted :
            /\ pc' = [pc EXCEPT ![t] = "work"] /\ held' = [held EXCEPT ![t] = b]
            /\ state' = [s EXCEPT ![b] = "busy"] /\ UNCHANGED <<number, next>>
     ELSE IF next > C
     THEN /\ pc' = [pc EXCEPT ![t] = "gone"] /\ held' = [held EXCEPT ![t] = 0]
          /\ state' = s /\ UNCHANGED <<number, next>>
     ELSE IF empty # {}
     THEN LET b == First(empty) IN
            /\ pc' = [pc EXCEPT ![t] = "work"] /\ held' = [held EXCEPT ![t] = b]
            /\ state' = [s EXCEPT ![b] = "busy"]
            /\ number' = [number EXCEPT ![b] = next] /\ next' = next + 1
     ELSE /\ pc' = [pc EXCEPT ![t] = "wait"] /\ held' = [held EXCEPT ![t] = 0]
          /\ state' = s /\ UNCHANGED <<number, next>>

Joined(b) == \E i \in 1..Len(joins) : joins[i] = number[b]

(* A thread comes for the first time, or after a wake-up. *)
Come(t) == /\ pc[t] = "take"
           /\ Look(t, state, fault)
           /\ UNCHANGED <<good, cut, joins, paints, fault>>

(* A thread is done with its part, and comes back. The others wake after its step. *)
Back(t) ==
  /\ pc[t] = "work"
  /\ LET b == held[t]
         was == Joined(b)
         r == Join([state EXCEPT ![b] = IF was THEN "free" ELSE "guessed"], joins, fault)
     IN /\ paints' = IF was THEN [paints EXCEPT ![number[b]] = @ + 1] ELSE paints
        /\ joins' = r[2] /\ fault' = r[3]
        /\ state' = r[1]
        /\ pc' = [u \in T |-> IF u = t \/ (Wake /\ pc[u] = "wait") THEN "take" ELSE pc[u]]
        /\ held' = [held EXCEPT ![t] = 0]
        /\ UNCHANGED <<good, cut, number, next>>

Next == \E t \in T : Come(t) \/ Back(t)
Spec == Init /\ [][Next]_vars

InOrder == \A i \in 1..Len(joins) : joins[i] = i
OwnBuffer == \A t, u \in T : t # u /\ held[t] # 0 => held[t] # held[u]
Gone == \A t \in T : pc[t] = "gone"
(* At the end, each good part before the fault is painted one time, and no other. *)
AllPainted == Gone /\ ~fault => /\ Len(joins) = C
                                /\ \A n \in 1..C : paints[n] = IF n \in good THEN 1 ELSE 0
FaultIsSeen == Gone => (fault <=> cut # 0)
(* Each state has a next step, or all threads are gone. *)
Ends == Gone \/ \E t \in T : pc[t] \in {"take", "work"}
=============================================================================
