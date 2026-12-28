---------------------------- MODULE LinkTrace ----------------------------
(* Is a recorded run of the real CLI also a run of Link.tla?

   TraceData.tla comes from TestManyProcessesShareTheDisplay (trace.sh). It
   holds the events that the fake BlueZ and the test saw, in order: start and
   exit of a process, its signals, and its scan, notify (the link is in use)
   and unnotify. The steps that nobody saw, such as the lock and the socket,
   stay free: TLC looks for any run of the model that fits. The run is accepted when
   TLC reaches the last event, so "NotAtTheEnd is violated" is the good result. *)
EXTENDS Link, TraceData

VARIABLES at,  \* the next event
          on   \* the processes that run now

Ev == Trace[at]
Same == UNCHANGED vars
Who == Ev.who
\* A second Ctrl-C ends the process at once (main.go), with no disconnect.
Again == \E i \in 1..(at - 1) : Trace[i] = Ev

TraceInit == Init /\ at = 1 /\ on = {}

\* A step that nobody saw: a process that runs, with no change of the links.
Quiet(p) == \/ p \in Servers /\ (Bind(p) \/ Probe(p) \/ Unlink(p) \/ ServeStart(p) \/ Take(p) \/ Done(p)
                                 \/ Fail(p) \/ Refuse(p) \/ Stop(p) \/ Close(p))
            \/ p \in Clients /\ Dial(p)
            \/ Lock(p) \/ Scan(p) \/ Connect(p) \/ End(p)
Hidden == \E p \in on : Quiet(p) /\ link' = link /\ UNCHANGED <<at, on>>

Seen ==
  /\ at <= Len(Trace) /\ at' = at + 1
  /\ CASE Ev.what = "start"     -> on' = on \cup {Who} /\ Same
       [] Ev.what = "exit"      -> pc[Who] = "done" /\ on' = on \ {Who} /\ Same
       [] Ev.what = "scan"      -> lock = Who /\ Same /\ UNCHANGED on
       [] Ev.what = "notify"    -> Who \notin link /\ (\E p \in on : Quiet(p)) /\ link' = link \cup {Who} /\ UNCHANGED on
       [] Ev.what = "unnotify"  -> IF Who \in link THEN (\E p \in on : Quiet(p)) /\ link' = link \ {Who} /\ UNCHANGED on
                                                   ELSE Same /\ UNCHANGED on
       [] Ev.what = "killed"    -> IF pc[Who] = "done" THEN Same /\ UNCHANGED on ELSE Kill(Who) /\ UNCHANGED on
       [] Ev.what = "interrupt" -> UNCHANGED on /\ (Same \/ ((Who \in Clients \/ Again) /\ Kill(Who)))
       [] OTHER                 -> Same /\ UNCHANGED on

TraceSpec == TraceInit /\ [][Hidden \/ Seen]_<<vars, at, on>>

NotAtTheEnd == at <= Len(Trace)
=============================================================================
