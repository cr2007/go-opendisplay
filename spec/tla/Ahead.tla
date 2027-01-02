------------------------------ MODULE Ahead ------------------------------
(* The PNG reader with three or four threads: blocks that are read before their turn.

   Code: internal/fastpng ahead.go (help, step, claim, ahead, again, apply) and
   inflate.go (decodeMore, blocks, hand). A list goes from the channel free to a
   thread, to the channel queue in the order of the search, and then to the caller.
   The caller waits until the list is read. It takes the list only when its block
   starts where the block before it ended. Else the list goes back, and the search
   starts again at the place of the caller. After some wrong lists the caller reads
   alone. The caller, the thread of the rows and the helpers all read lists while they
   wait. Parts.tla has the parts of the rows; here they are only counted.

   Block i starts at place i, and 0 is each wrong place. Good is the set of blocks with
   a right guess of their end, and plain the blocks that only the caller can read. Cut is
   the block with a fault; 0 is no fault. TLC tries each choice. *)
EXTENDS Naturals, Sequences, FiniteSets, TLC

CONSTANTS H,      \* helpers, all equal
          N,      \* blocks of the file
          L,      \* lists, all equal; the code has up to 8
          P,      \* parts of the rows
          Trust,  \* wrong lists until the caller reads alone
          Check,  \* the caller compares the start of a list with its own place
          Return  \* a list that the caller does not take goes back to free

VARIABLES good, plain, cut,
          free, queue, done,             \* the channels; done is of each list
          going, next,                   \* the search, under the lock
          old, from,                     \* of each list: of an older search, and its block
          held, step,                    \* of each thread: its list, and "no", "claim", "read"
          pc, now, score, fresh, list,   \* the caller
          ok, written,                   \* its result, and the blocks in the output
          full, empty, over,             \* parts that wait, parts that are free, the end
          gone                           \* threads that ended

vars == <<good, plain, cut, free, queue, done, going, next, old, from,
          held, step, pc, now, score, fresh, list, ok, written, full, empty, over, gone>>
file == <<good, plain, cut>>
search == <<going, next>>
lists == <<old, from>>
hands == <<held, step>>
caller == <<pc, now, score, fresh, list, ok, written>>
rows == <<full, empty, over>>

None == 0    \* no list
Nothing == N + 1  \* the start of a list with no block
Threads == H \cup {"caller", "rows"}
Equal == Permutations(H) \cup Permutations(L)

Init == /\ good \in SUBSET (1..(N - 1)) /\ plain \in SUBSET (1..N) /\ cut \in 0..N
        /\ free = L /\ queue = <<>> /\ done = {}
        /\ going = FALSE /\ next = 0
        /\ old = {} /\ from = [b \in L |-> Nothing]
        /\ held = [t \in Threads |-> None] /\ step = [t \in Threads |-> "no"]
        /\ pc = "start" /\ now = 1 /\ score = Trust /\ fresh = FALSE /\ list = None
        /\ ok = FALSE /\ written = <<>>
        /\ full = 0 /\ empty = P - 1 /\ over = FALSE /\ gone = {}

(* A thread that can read a list while it waits. *)
Waits(t) == /\ step[t] = "no" /\ t \notin gone
            /\ t = "caller" => pc \in {"queue", "done"}

Get(t) == /\ Waits(t) /\ free # {}
          /\ \E b \in free : free' = free \ {b} /\ held' = [held EXCEPT ![t] = b]
          /\ step' = [step EXCEPT ![t] = "claim"]
          /\ UNCHANGED <<file, queue, done, search, lists, caller, rows, gone>>

(* The head of the next block and the search for its end, under the lock. A wrong
   place can look like the head of a block. *)
Claim(t) ==
  /\ step[t] = "claim" /\ Len(queue) < Cardinality(L)
  /\ \E found \in (IF ~going \/ next \in plain THEN {FALSE} ELSE IF next = 0 THEN BOOLEAN ELSE {TRUE}) :
       /\ from' = [from EXCEPT ![held[t]] = IF found THEN next ELSE Nothing]
       /\ going' = (found /\ next # N)
       /\ next' = IF going' /\ next \in good THEN next + 1 ELSE 0
  /\ queue' = Append(queue, held[t])
  /\ step' = [step EXCEPT ![t] = "read"]
  /\ UNCHANGED <<file, free, done, old, held, caller, rows, gone>>

Read(t) == /\ step[t] = "read"
           /\ done' = done \cup {held[t]}
           /\ held' = [held EXCEPT ![t] = None] /\ step' = [step EXCEPT ![t] = "no"]
           /\ UNCHANGED <<file, free, queue, search, lists, caller, rows, gone>>

(* The caller looks for the block at its place. *)
Start == /\ pc = "start"
         /\ pc' = IF score > 0 THEN "queue" ELSE "alone"
         /\ fresh' = FALSE
         /\ UNCHANGED <<file, free, queue, done, search, lists, hands, now, score, list, ok, written, rows, gone>>

Take == /\ pc = "queue" /\ step["caller"] = "no" /\ queue # <<>>
        /\ list' = Head(queue) /\ queue' = Tail(queue) /\ pc' = "done"
        /\ UNCHANGED <<file, free, done, search, lists, hands, now, score, fresh, ok, written, rows, gone>>

Judge ==
  /\ pc = "done" /\ step["caller"] = "no" /\ list \in done
  /\ done' = done \ {list}
  /\ IF list \notin old /\ from[list] # Nothing /\ (Check => from[list] = now)
     THEN /\ pc' = "write" /\ score' = IF score < Trust THEN score + 1 ELSE score
          /\ fresh' = FALSE
          /\ UNCHANGED <<free, search, lists, list>>
     ELSE /\ free' = IF Return THEN free \cup {list} ELSE free
          /\ list' = None /\ from' = [from EXCEPT ![list] = Nothing]
          /\ IF list \in old
             THEN pc' = "queue" /\ old' = old \ {list} /\ UNCHANGED <<search, score, fresh>>
             ELSE /\ score' = score - 1
                  /\ pc' = IF fresh \/ score' = 0 THEN "alone" ELSE "queue"
                  /\ fresh' = (pc' = "queue")
                  /\ IF fresh THEN UNCHANGED <<search, old>>
                     ELSE /\ going' = TRUE /\ next' = now
                          /\ old' = {queue[i] : i \in 1..Len(queue)}
  /\ UNCHANGED <<file, queue, hands, now, ok, written, rows, gone>>

(* The block goes to the output, from the list or from the file. The caller gives a
   part to the rows, and waits for a free one. *)
Write == /\ pc \in {"write", "alone"} /\ full < P
         /\ written' = Append(written, IF pc = "write" THEN from[list] ELSE now)
         /\ full' = full + 1 /\ pc' = "part"
         /\ UNCHANGED <<file, free, queue, done, search, lists, hands, now, score, fresh, list, ok, empty, over, gone>>

Part == /\ pc = "part" /\ empty > 0
        /\ empty' = empty - 1
        /\ IF now = cut
           THEN pc' = "close" /\ UNCHANGED <<free, list, from, now, ok>>
           ELSE /\ free' = free \cup ({list} \ {None}) /\ list' = None
                /\ from' = [b \in L |-> IF b = list THEN Nothing ELSE from[b]]
                /\ now' = now + 1 /\ ok' = (now = N)
                /\ pc' = IF now = N THEN "close" ELSE "start"
        /\ UNCHANGED <<file, queue, done, search, old, hands, score, fresh, written, full, over, gone>>

Close == /\ pc = "close"
         /\ over' = TRUE /\ pc' = "wait"
         /\ UNCHANGED <<file, free, queue, done, search, lists, hands, now, score, fresh, list, ok, written, full, empty, gone>>

Leave == /\ pc = "wait" /\ gone = Threads \ {"caller"}
         /\ pc' = "returned" /\ gone' = Threads
         /\ UNCHANGED <<file, free, queue, done, search, lists, hands, now, score, fresh, list, ok, written, rows>>

Rows == /\ step["rows"] = "no" /\ "rows" \notin gone
        /\ \/ full > 0 /\ full' = full - 1 /\ empty' = empty + 1 /\ UNCHANGED gone
           \/ full = 0 /\ over /\ gone' = gone \cup {"rows"} /\ UNCHANGED <<full, empty>>
        /\ UNCHANGED <<file, free, queue, done, search, lists, hands, caller, over>>

End(t) == /\ over /\ step[t] = "no" /\ t \notin gone
          /\ gone' = gone \cup {t}
          /\ UNCHANGED <<file, free, queue, done, search, lists, hands, caller, rows>>

Next == \/ \E t \in Threads : Get(t) \/ Claim(t) \/ Read(t)
        \/ Start \/ Take \/ Judge \/ Write \/ Part \/ Close \/ Leave \/ Rows
        \/ \E t \in H : End(t)
Spec == Init /\ [][Next]_vars

InOrder == \A i \in 1..Len(written) : written[i] = i
(* A list in free has no reader and no old signal, so the next search starts clean. *)
FreeIsClean == \A b \in free : /\ b \notin done \cup old /\ b # list
                               /\ \A t \in Threads : held[t] # b
                               /\ \A i \in 1..Len(queue) : queue[i] # b
OneReader == \A t, u \in Threads : t # u /\ held[t] # None => held[t] # held[u]
(* No send waits: the channels have room for all lists. *)
Room == \A t \in Threads : step[t] = "claim" => Len(queue) < Cardinality(L)
Result == pc = "returned" => ok = (cut = 0) /\ (ok => Len(written) = N)
NoneLeft == pc = "returned" => \A t \in Threads : step[t] = "no"
(* Each state has a next step, or the call is over. *)
Ends == ENABLED Next \/ pc = "returned"
=============================================================================
