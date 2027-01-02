------------------------------ MODULE Bands ------------------------------
(* Shrink and dither at the same time: bands of rows that other threads make ahead.

   Code: internal/par par.go (Ahead) and dither bands.go (maker, space, user). A thread
   takes the next bands with one step on a counter: 2 the first time, and then 4. It
   writes each band into a buffer and sends on the channel ready of the band. The caller
   uses the bands in order. While the next one is not ready, it makes one band itself.
   When no band is left to take, it waits. It gives a used buffer back to the list free.
   At the end, also after a panic in a use, it sets the counter to the end and waits for
   all threads.

   A use can have a panic at each band. *)
EXTENDS Naturals, Sequences, FiniteSets, TLC

CONSTANTS T,      \* the other threads, all equal
          N,      \* bands
          Many,   \* bands that a thread takes after its first time
          After,  \* a thread sends on ready after it wrote the band, not before
          Wait    \* the caller waits for all threads before it returns

VARIABLES panic,              \* a use had a panic
          next,               \* the counter: the next band that nobody has
          ready,              \* bands whose channel got its value
          pc, at, last, take, \* of each thread: its step, its band, the end of its group, its next count
          buf,                \* of each thread: the buffer that it writes
          of,                 \* of each band: its buffer
          data,               \* of each buffer: the band in it, or 0
          free,               \* buffers that can be used again
          cpc, i, used        \* the caller: its step, its band, the bands that it used

vars == <<panic, next, ready, pc, at, last, take, buf, of, data, free, cpc, i, used>>
threads == <<pc, at, last, take, buf>>
caller == <<cpc, i, used>>

Makers == T \cup {"caller"}
Buffers == 1..N
Equal == Permutations(T)
Min(a, b) == IF a < b THEN a ELSE b

Init == /\ panic = FALSE /\ next = 1 /\ ready = {}
        /\ pc = [t \in Makers |-> IF t = "caller" THEN "no" ELSE "take"]
        /\ at = [t \in Makers |-> 0] /\ last = [t \in Makers |-> 0]
        /\ take = [t \in Makers |-> IF t = "caller" THEN 1 ELSE 2]
        /\ buf = [t \in Makers |-> 0] /\ of = [b \in 1..N |-> 0]
        /\ data = [b \in Buffers |-> N + 1] /\ free = {}
        /\ cpc = "look" /\ i = 1 /\ used = <<>>

(* One step on the counter. A group can end after the last band. *)
Group(t, none) ==
  /\ next' = Min(next + take[t], N + 1)
  /\ IF next > N
     THEN pc' = [pc EXCEPT ![t] = none] /\ UNCHANGED <<at, last, take>>
     ELSE /\ pc' = [pc EXCEPT ![t] = "get"]
          /\ at' = [at EXCEPT ![t] = next]
          /\ last' = [last EXCEPT ![t] = next + take[t] - 1]
          /\ take' = [take EXCEPT ![t] = IF t = "caller" THEN 1 ELSE Many]
  /\ UNCHANGED <<panic, ready, buf, of, data, free>>

Take(t) == pc[t] = "take" /\ Group(t, "gone") /\ UNCHANGED caller

(* A buffer that is free, or a new one. A new buffer has data N + 1. *)
Get(t) == /\ pc[t] = "get"
          /\ LET new == {b \in Buffers : data[b] = N + 1}
             IN /\ free \cup new # {}
                /\ \E b \in IF free # {} THEN {CHOOSE x \in free : TRUE} ELSE {CHOOSE x \in new : TRUE} :
                     /\ buf' = [buf EXCEPT ![t] = b]
                     /\ data' = [data EXCEPT ![b] = 0]
                     /\ free' = free \ {b}
                     /\ of' = [of EXCEPT ![at[t]] = b]
          /\ ready' = IF After THEN ready ELSE ready \cup {at[t]}
          /\ pc' = [pc EXCEPT ![t] = "write"]
          /\ UNCHANGED <<panic, next, at, last, take, caller>>

Write(t) == /\ pc[t] = "write"
            /\ data' = [data EXCEPT ![buf[t]] = at[t]]
            /\ ready' = ready \cup {at[t]}
            /\ buf' = [buf EXCEPT ![t] = 0]
            /\ LET more == at[t] < Min(last[t], N)
                   over == last[t] >= N
               IN /\ pc' = [pc EXCEPT ![t] = IF more THEN "get" ELSE IF t = "caller" THEN "no" ELSE IF over THEN "gone" ELSE "take"]
                  /\ at' = [at EXCEPT ![t] = IF more THEN @ + 1 ELSE 0]
                  /\ last' = [last EXCEPT ![t] = IF more THEN @ ELSE 0]
                  /\ cpc' = IF t = "caller" THEN IF over THEN "wait" ELSE "look" ELSE cpc
            /\ UNCHANGED <<panic, next, take, of, free, i, used>>

(* The caller needs band i: it uses it, makes another one, or waits. *)
Look == /\ cpc = "look"
        /\ IF i \in ready
           THEN cpc' = "use" /\ UNCHANGED <<panic, next, ready, threads, of, data, free>>
           ELSE Group("caller", "no") /\ cpc' = IF next > N THEN "wait" ELSE "help"
        /\ UNCHANGED <<i, used>>

Waited == /\ cpc = "wait" /\ i \in ready
          /\ cpc' = "use"
          /\ UNCHANGED <<panic, next, ready, threads, of, data, free, i, used>>

Use == /\ cpc = "use"
       /\ used' = Append(used, data[of[i]])
       /\ \/ panic' = TRUE /\ cpc' = "stop" /\ UNCHANGED <<of, data, free, i>>
          \/ /\ free' = free \cup {of[i]}
             /\ of' = [of EXCEPT ![i] = 0] /\ data' = [data EXCEPT ![of[i]] = 0]
             /\ i' = i + 1 /\ cpc' = IF i = N THEN "stop" ELSE "look"
             /\ UNCHANGED panic
       /\ UNCHANGED <<next, ready, threads>>

Stop == /\ cpc = "stop"
        /\ next' = N + 1 /\ cpc' = IF Wait THEN "join" ELSE "returned"
        /\ UNCHANGED <<panic, ready, threads, of, data, free, i, used>>

Return == /\ cpc = "join" /\ \A t \in T : pc[t] = "gone"
          /\ cpc' = "returned"
          /\ UNCHANGED <<panic, next, ready, threads, of, data, free, i, used>>

Next == \/ \E t \in Makers : Take(t) \/ Get(t) \/ Write(t)
        \/ Look \/ Waited \/ Use \/ Stop \/ Return
Spec == Init /\ [][Next]_vars

(* The caller reads whole bands, each one time, from top to bottom. *)
InOrder == \A k \in 1..Len(used) : used[k] = k
(* A buffer has one writer at most, and it is not free and not in a band that waits. *)
OwnBuffer == \A t \in Makers : pc[t] = "write" =>
               /\ buf[t] \notin free
               /\ \A u \in Makers : u # t /\ pc[u] = "write" => buf[u] # buf[t]
               /\ \A b \in ready : (b >= i /\ After) => of[b] # buf[t]
(* No buffer is made above the count of bands, so the list free has room for all. *)
Room == \A t \in Makers : pc[t] = "get" => free # {} \/ \E b \in Buffers : data[b] = N + 1
All == cpc = "returned" => Len(used) = N \/ panic
NoneLeft == cpc = "returned" => \A t \in T : pc[t] = "gone"
(* Each state has a next step, or the call is over. *)
Ends == ENABLED Next \/ cpc = "returned"
=============================================================================
