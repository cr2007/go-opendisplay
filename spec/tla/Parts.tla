------------------------------ MODULE Parts ------------------------------
(* The PNG reader with two threads, and the buffers that go round between them.

   Code: internal/fastpng inflate.go (decodeMore, blocks, flush, hand) and filter.go
   (write). The caller unpacks the file into a part, sends it in the channel
   full, takes the next part from the channel empty, and copies the window (the
   last 32 KiB) from the old part to the new one. The second goroutine makes
   the rows of each part and gives the part back. After a fault it makes no more
   rows, but it still takes and gives back each part. The caller closes full, waits,
   and then joins the two results.

   The model has N parts. Cut is the part in which the file has a fault, and Bad
   is the part with a bad filter; 0 is no fault. TLC tries each pair. *)
EXTENDS Naturals, Sequences

CONSTANTS N,      \* parts of the file
          P,      \* buffers
          Drain,  \* after a fault, the second goroutine still takes each part
          Wait    \* the caller waits for the second goroutine before it returns

VARIABLES cut, bad,
          cpc,     \* caller: "fill", "send", "get", "copy", "close", "wait", "returned"
          k,       \* the number of the part that the caller fills
          held,    \* its buffer
          old,     \* the buffer of the part before, for the window
          ok,      \* the result of the caller
          wpc,     \* second goroutine: "take", "write", "give", "gone"
          job,     \* its buffer, and the number of the part that it must be
          failed,
          rows,    \* the parts that became rows, in order
          full, empty, closed,
          data     \* the number of the part in each buffer

vars == <<cut, bad, cpc, k, held, old, ok, wpc, job, failed, rows, full, empty, closed, data>>
caller == <<cpc, k, held, old, ok, closed>>
second == <<wpc, job, failed, rows>>
fixed == <<cut, bad>>

Init == /\ cut \in 0..N /\ bad \in 0..N
        /\ cpc = "fill" /\ k = 1 /\ held = 1 /\ old = 0 /\ ok = FALSE
        /\ wpc = "take" /\ job = <<0, 0>> /\ failed = FALSE /\ rows = <<>>
        /\ full = <<>> /\ empty = [i \in 1..(P - 1) |-> i + 1] /\ closed = FALSE
        /\ data = [b \in 1..P |-> 0]

Fill == /\ cpc = "fill"
        /\ data' = [data EXCEPT ![held] = k]
        /\ cpc' = IF k = cut THEN "close" ELSE "send"
        /\ UNCHANGED <<fixed, k, held, old, ok, closed, second, full, empty>>

Send == /\ cpc = "send" /\ Len(full) < P
        /\ full' = Append(full, <<held, k>>)
        /\ old' = held /\ cpc' = "get"
        /\ UNCHANGED <<fixed, k, held, ok, closed, second, empty, data>>

Get == /\ cpc = "get" /\ empty # <<>>
       /\ empty' = Tail(empty)
       /\ cpc' = "copy" /\ held' = Head(empty)
       /\ UNCHANGED <<fixed, k, old, ok, closed, second, full, data>>

Copy == /\ cpc = "copy"
        /\ IF k = N
           THEN cpc' = "close" /\ ok' = TRUE /\ UNCHANGED k
           ELSE cpc' = "fill" /\ k' = k + 1 /\ UNCHANGED ok
        /\ UNCHANGED <<fixed, held, old, closed, second, full, empty, data>>

Close == /\ cpc = "close"
         /\ closed' = TRUE /\ cpc' = IF Wait THEN "wait" ELSE "returned"
         /\ UNCHANGED <<fixed, k, held, old, ok, second, full, empty, data>>

Return == /\ cpc = "wait" /\ wpc = "gone"
          /\ cpc' = "returned"
          /\ UNCHANGED <<fixed, k, held, old, ok, closed, second, full, empty, data>>

Take == /\ wpc = "take"
        /\ \/ /\ full # <<>>
              /\ job' = Head(full) /\ full' = Tail(full) /\ wpc' = "write"
           \/ /\ full = <<>> /\ closed
              /\ wpc' = "gone" /\ UNCHANGED <<job, full>>
        /\ UNCHANGED <<fixed, caller, failed, rows, empty, data>>

Write == /\ wpc = "write"
         /\ failed' = (failed \/ job[2] = bad)
         /\ rows' = IF failed' THEN rows ELSE Append(rows, job[2])
         /\ wpc' = IF failed' /\ ~Drain THEN "gone" ELSE "give"
         /\ UNCHANGED <<fixed, caller, job, full, empty, data>>

Give == /\ wpc = "give" /\ Len(empty) < P
        /\ empty' = Append(empty, job[1])
        /\ wpc' = "take"
        /\ UNCHANGED <<fixed, caller, job, failed, rows, full, data>>

Next == Fill \/ Send \/ Get \/ Copy \/ Close \/ Return \/ Take \/ Write \/ Give
Spec == Init /\ [][Next]_vars

(* The caller never writes to a part that waits for the second goroutine. *)
PartKept == /\ wpc = "write" => data[job[1]] = job[2]
            /\ \A i \in 1..Len(full) : data[full[i][1]] = full[i][2]
(* The window comes from the part before, and not from the same buffer. *)
WindowKept == cpc = "copy" => held # old /\ data[old] = k
InOrder == \A i \in 1..Len(rows) : rows[i] = i
(* No goroutine writes to the picture after the return. *)
NoLateWrite == cpc = "returned" => wpc = "gone"
TrueIsWhole == cpc = "returned" /\ ok /\ ~failed => Len(rows) = N /\ cut = 0 /\ bad = 0
FaultIsFalse == cpc = "returned" /\ cut + bad > 0 => ~ok \/ failed
(* Each state has a next step, or the call is over. *)
Ends == ENABLED Next \/ (cpc = "returned" /\ wpc = "gone")
=============================================================================
