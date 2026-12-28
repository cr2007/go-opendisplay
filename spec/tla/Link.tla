------------------------------ MODULE Link ------------------------------
(* Who may use the display, when several opendisplay processes run.

   Code: cmd/opendisplay serve.go (listenSocket, refuseWaiting, handle,
   forward), lock.go (holdDeviceLock) and main.go (find, open).

   A client first dials the serve socket. With no serve it takes the device
   lock, scans, connects and runs its command. serve binds the socket, takes
   the lock, scans, connects and then runs the calls in its queue. A process
   can stop (kill) at any step: the kernel then frees its lock and leaves its
   socket file, which nobody answers (Stale). Go removes the socket path on
   Close, also when another process made that path again.

   link holds the processes that use the display. BlueZ can keep the radio link
   of a killed process for some seconds, and the next process then uses that
   link (ADR 8 item 7): still one user. The scan command of the CLI asks for no
   display, takes no lock and scans on its own D-Bus connection, so it does not
   block the scan of another process (ADR 8 item 32) and is not here.

   The four switches are the rules of the code. FALSE gives the behaviour
   before the fix of 2026-12-20. *)
EXTENDS Naturals, Sequences, FiniteSets

CONSTANTS Servers, Clients, None, Stale,
          LockFirst,  \* the lock comes before the scan
          FreeOnFail, \* a failed serve frees the lock before it refuses its queue
          SkipGone,   \* serve skips a call whose client left
          LockBind    \* serve takes the lock before it binds the socket

Procs == Servers \cup Clients

VARIABLES pc,      \* step of each process
          lock,    \* holder of the device lock
          sock,    \* who made the socket file: None, Stale or a server
          up,      \* servers that listen
          queue,   \* calls that wait at each server
          left,    \* clients that were killed
          link,    \* processes with an open display link
          cut,     \* serves whose client left in the middle of a command, until the next connect
          sentBy,  \* the failed serve that sent a client on its own way
          ghost,   \* serve started the command of a client that had left
          untrue   \* a client got "busy" from the serve that sent it on

vars == <<pc, lock, sock, up, queue, left, link, cut, sentBy, ghost, untrue>>

Init == /\ pc = [p \in Procs |-> "start"] /\ lock = None /\ sock \in {None, Stale}
        /\ up = {} /\ queue = [s \in Servers |-> <<>>] /\ left = {} /\ link = {} /\ cut = {}
        /\ sentBy = [c \in Clients |-> None] /\ ghost = FALSE /\ untrue = FALSE

Go(p, step) == pc' = [pc EXCEPT ![p] = step]
Queued(s) == {queue[s][i] : i \in 1..Len(queue[s])}
\* The own way of a process to the display.
First == IF LockFirst THEN "lock" ELSE "scan"
Failed(p) == IF p \in Servers THEN "fail" ELSE "end"

----------------------------------------------------------------------------
\* serve: the socket

ServeStart(s) == /\ pc[s] = "start" /\ Go(s, IF LockBind THEN "lock" ELSE "bind")
                 /\ UNCHANGED <<lock, sock, up, queue, left, link, cut, sentBy, ghost, untrue>>

Bind(s) == /\ pc[s] \in {"bind", "rebind"}
           /\ IF sock = None
              THEN sock' = s /\ up' = up \cup {s} /\ Go(s, IF LockBind THEN "scan" ELSE First)
              ELSE Go(s, IF pc[s] = "bind" THEN "probe" ELSE "end") /\ UNCHANGED <<sock, up>>
           /\ UNCHANGED <<lock, queue, left, link, cut, sentBy, ghost, untrue>>

\* A socket that answers belongs to a running serve; else it is stale.
Probe(s) == /\ pc[s] = "probe"
            /\ Go(s, IF sock \in up \/ sock = None THEN "end" ELSE "unlink")
            /\ UNCHANGED <<lock, sock, up, queue, left, link, cut, sentBy, ghost, untrue>>

Unlink(s) == /\ pc[s] = "unlink" /\ sock' = None /\ Go(s, "rebind")
             /\ UNCHANGED <<lock, up, queue, left, link, cut, sentBy, ghost, untrue>>

----------------------------------------------------------------------------
\* A client dials; then every process takes the same way to the display.

Dial(c) == /\ pc[c] = "start"
           /\ IF sock \in up THEN Go(c, "queued") /\ queue' = [queue EXCEPT ![sock] = Append(@, c)]
                             ELSE Go(c, First) /\ UNCHANGED queue
           /\ UNCHANGED <<lock, sock, up, left, link, cut, sentBy, ghost, untrue>>

Lock(p) == /\ pc[p] = "lock"
           /\ IF lock \in {None, p}
              THEN /\ lock' = p /\ UNCHANGED untrue
                   /\ Go(p, IF p \in Servers /\ LockBind THEN "bind" ELSE IF LockFirst THEN "scan" ELSE "connect")
              ELSE /\ Go(p, IF p \in up THEN "fail" ELSE "end") /\ UNCHANGED lock
                   /\ untrue' = (untrue \/ (p \in Clients /\ sentBy[p] = lock))
           /\ UNCHANGED <<sock, up, queue, left, link, cut, sentBy, ghost>>

Scan(p) == /\ pc[p] = "scan"
           /\ \/ Go(p, IF LockFirst THEN "connect" ELSE "lock")
              \/ Go(p, Failed(p))
           /\ UNCHANGED <<lock, sock, up, queue, left, link, cut, sentBy, ghost, untrue>>

Connect(p) == /\ pc[p] = "connect"
              /\ \/ link' = link \cup {p} /\ Go(p, IF p \in Servers THEN "serve" ELSE "run")
                 \/ UNCHANGED link /\ Go(p, Failed(p))
              /\ UNCHANGED <<lock, sock, up, queue, left, cut, sentBy, ghost, untrue>>

\* The end of a process frees the lock and the link.
End(p) == /\ pc[p] \in {"run", "end"} /\ Go(p, "done")
          /\ lock' = (IF lock = p THEN None ELSE lock) /\ link' = link \ {p}
          /\ UNCHANGED <<sock, up, queue, left, cut, sentBy, ghost, untrue>>

----------------------------------------------------------------------------
\* serve: the queue

\* The next call runs, after a reconnect when the link is down.
Take(s) == /\ pc[s] = "serve" /\ queue[s] # <<>>
           /\ LET c == Head(queue[s]) IN
              /\ queue' = [queue EXCEPT ![s] = Tail(@)]
              /\ IF c \in left
                 THEN /\ UNCHANGED <<pc, cut>>
                      /\ IF SkipGone THEN UNCHANGED <<link, ghost>> ELSE ghost' = TRUE /\ link' = link \ {s}
                 ELSE /\ UNCHANGED ghost
                      /\ cut' = IF s \in link THEN cut ELSE cut \ {s}
                      /\ \/ link' = link \cup {s} /\ pc' = [pc EXCEPT ![s] = "cmd", ![c] = "served"]
                         \/ s \notin link /\ UNCHANGED link /\ Go(c, "end")
           /\ UNCHANGED <<lock, sock, up, left, sentBy, untrue>>

\* The command ends. A client that left meanwhile is a Ctrl-C: it drops the link.
Done(s) == /\ pc[s] = "cmd"
           /\ pc' = [p \in Procs |-> IF p = s THEN "serve" ELSE IF pc[p] = "served" THEN "end" ELSE pc[p]]
           /\ IF \E c \in Clients : pc[c] = "served" THEN UNCHANGED <<link, cut>>
                                                   ELSE link' = link \ {s} /\ cut' = cut \cup {s}
           /\ UNCHANGED <<lock, sock, up, queue, left, sentBy, ghost, untrue>>

\* The radio link of serve drops, or a write that BlueZ holds for 35 s closes it
\* (ADR 8 item 34). The next call connects again.
Drop(s) == /\ pc[s] \in {"serve", "cmd"} /\ s \in link /\ link' = link \ {s}
           /\ UNCHANGED <<pc, lock, sock, up, queue, left, cut, sentBy, ghost, untrue>>

\* The connect of serve failed: free the lock, then send the queue on its way.
Fail(s) == /\ pc[s] = "fail" /\ Go(s, "refuse")
           /\ lock' = IF FreeOnFail /\ lock = s THEN None ELSE lock
           /\ UNCHANGED <<sock, up, queue, left, link, cut, sentBy, ghost, untrue>>

Refuse(s) == /\ pc[s] = "refuse"
             /\ pc' = [p \in Procs |-> IF p = s THEN "close" ELSE IF p \in Queued(s) \ left THEN First ELSE pc[p]]
             /\ sentBy' = [c \in Clients |-> IF c \in Queued(s) THEN s ELSE sentBy[c]]
             /\ queue' = [queue EXCEPT ![s] = <<>>]
             /\ UNCHANGED <<lock, sock, up, left, link, cut, ghost, untrue>>

\* Ctrl-C of serve. A command that runs is interrupted, and its client gets an error.
Stop(s) == /\ pc[s] \in {"serve", "cmd"}
           /\ pc' = [p \in Procs |-> IF p = s THEN "close" ELSE IF pc[p] = "served" THEN "end" ELSE pc[p]]
           /\ UNCHANGED <<lock, sock, up, queue, left, link, cut, sentBy, ghost, untrue>>

\* Close ends the calls that still wait, and removes the socket path.
Close(s) == /\ pc[s] = "close" /\ up' = up \ {s} /\ sock' = None
            /\ pc' = [p \in Procs |-> IF p = s \/ p \in Queued(s) \ left THEN "end" ELSE pc[p]]
            /\ queue' = [queue EXCEPT ![s] = <<>>]
            /\ UNCHANGED <<lock, left, link, cut, sentBy, ghost, untrue>>

----------------------------------------------------------------------------
Kill(p) == /\ pc[p] # "done"
           /\ pc' = [q \in Procs |-> IF q = p THEN "done"
                                     ELSE IF p \in Servers /\ (q \in Queued(p) \ left \/ (pc[p] = "cmd" /\ pc[q] = "served")) THEN "end"
                                     ELSE pc[q]]
           /\ lock' = (IF lock = p THEN None ELSE lock) /\ link' = link \ {p}
           /\ up' = up \ {p} /\ sock' = (IF sock = p THEN Stale ELSE sock)
           /\ left' = IF p \in Clients THEN left \cup {p} ELSE left
           /\ queue' = IF p \in Servers THEN [queue EXCEPT ![p] = <<>>] ELSE queue
           /\ UNCHANGED <<cut, sentBy, ghost, untrue>>

Work == \/ \E s \in Servers : ServeStart(s) \/ Bind(s) \/ Probe(s) \/ Unlink(s) \/ Take(s) \/ Done(s) \/ Fail(s) \/ Refuse(s) \/ Close(s)
        \/ \E c \in Clients : Dial(c)
        \/ \E p \in Procs : Lock(p) \/ Scan(p) \/ Connect(p) \/ End(p)

Next == Work \/ (\E s \in Servers : Stop(s) \/ Drop(s)) \/ (\E p \in Procs : Kill(p))

Spec == Init /\ [][Next]_vars /\ WF_vars(Work)

----------------------------------------------------------------------------
\* Two processes never use the display at the same time.
OneLink == Cardinality(link) <= 1
\* A command that wants the display scans only with the lock, so two of them never block each other.
ScanHasLock == \A p \in Procs : pc[p] = "scan" => lock = p
\* A process that ended holds no lock.
LockLives == \A p \in Procs : pc[p] = "done" => lock # p
\* The late replies of a command that was cut never reach the next command.
CutDropsLink == cut \cap link = {}
\* serve never starts the command of a client that left.
NoGhost == ~ghost
\* A serve that gave up never makes the calls that it sent on fail as "busy".
BusyIsTrue == ~untrue
\* A serve that holds the display can be reached on the socket.
Reachable == \A s \in Servers : pc[s] \in {"serve", "cmd"} => sock = s
\* Every call ends: it runs, or it gets an error.
CallsEnd == \A c \in Clients : <>(pc[c] = "done")
=============================================================================
