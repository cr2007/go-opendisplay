----------------------------- MODULE State -----------------------------
(* The -state file and the display etag.

   Client: partial.go Update and cmd/opendisplay upload.go run, loadState, send
   and saveState. An upload reads the file, then connects, then calls Update.
   Update sends a partial frame against the recorded frame or a full frame
   with a new etag and records the result (empty after any error). The CLI
   saves it with a temp file and a rename. The process can stop before the
   save. The device lock lets one process at a time use the display.

   FullAfter, FullShare, a display with no pipe and a refused partial only
   make Update send a full frame. Full(i) is always possible here, so the
   model holds these rules without the Partials count. A refused partial and
   the full frame after it in the same call are two steps: Partial, then Full.

   Device: Firmware src/display_service.cpp, Firmware_Unified
   shared/core/od_xfer.c. A partial START needs old_etag = displayed_etag,
   else a NACK clears it. A full frame sets the new etag, or clears it when
   the frame has none. A partial that fails clears it. A full transfer that
   stops before the refresh keeps it, and the panel keeps its frame. A refresh
   that times out clears it only when the frame has an etag
   (directWriteFinishAndRefresh, od_xfer_pipe_refresh). A boot draws the boot
   screen and sets displayed_etag to 0. A deep-sleep wake does neither. A link
   drop after the refresh leaves the new frame and etag on the device, but the
   client sees an error.

   Advert reboot flag (Firmware src/main.cpp rebootFlag): set on every boot
   but a deep-sleep wake, cleared when any client connects, also for a command
   that sends no frame. The air copy can stay set for up to 60 s after the
   connect, so the client can read a stale TRUE. With Flag, Update does not
   skip an unchanged frame while the flag is set. With WriteAhead, the client
   empties the state file before it sends, so a stop leaves no state.

   Frames are 1..Imgs, the boot screen is 0. A partial frame on a wrong base
   leaves a mix of two frames: Mix. *)
EXTENDS Integers

CONSTANTS Imgs,   \* frames the user may send
          Etags,  \* new etags in a run (GenerateEtag: 32-bit random, no repeat here)
          Others, \* TRUE: another program, or upload without -state, also sends frames
          Timeout, \* TRUE: the refresh of such a frame, with no etag, can time out
          Idle,   \* TRUE: a command that sends no frame (info, buzz) can connect
          Race,   \* TRUE: another upload with the same state file can run between
                  \* the read of the file and the connect
          Crash,  \* TRUE: the process can stop between Update and saveState
          Flag,   \* TRUE: Update reads the advert reboot flag
          WriteAhead \* TRUE: the state file is emptied before a send

Mix == -1

VARIABLES dEtag, panel,   \* device
          fEtag, fImg,    \* the state file (fEtag = 0: no state)
          hEtag, hImg,    \* the state that a waiting upload read before
          used,           \* etags handed out so far
          asked, ok,      \* frame of the last Update, and whether it returned no error
          flag            \* the advert reboot flag as the client reads it

vars == <<dEtag, panel, fEtag, fImg, hEtag, hImg, used, asked, ok, flag>>

Init == /\ dEtag = 0 /\ panel = 0 /\ fEtag = 0 /\ fImg = 0 /\ hEtag = 0 /\ hImg = 0
        /\ used = 0 /\ asked = 0 /\ ok = FALSE /\ flag = FALSE

\* After a send: save the state, or stop before the save. A stop keeps the
\* old file, or no state with WriteAhead.
Save(e, i) == \/ /\ fEtag' = e /\ fImg' = i
              \/ /\ Crash
                 /\ IF WriteAhead THEN fEtag' = 0 /\ fImg' = 0 ELSE UNCHANGED <<fEtag, fImg>>

\* Full frame with a new etag. Outcomes: the device refreshes and the client
\* gets the ACK; the link drops before the refresh; it drops after it.
Full(i) == /\ used < Etags
           /\ LET t == used + 1 IN
              /\ used' = t /\ asked' = i
              /\ \/ /\ dEtag' = t /\ panel' = i /\ ok' = TRUE  /\ Save(t, i)
                 \/ /\ UNCHANGED <<dEtag, panel>> /\ ok' = FALSE /\ Save(0, 0)
                 \/ /\ dEtag' = t /\ panel' = i /\ ok' = FALSE /\ Save(0, 0)

\* Partial frame against the recorded frame m with the etag e.
Partial(i, e, m) == /\ used < Etags
              /\ LET t == used + 1 IN
                 /\ used' = t /\ asked' = i
                 /\ IF dEtag = e
                    THEN \/ /\ dEtag' = t /\ ok' = TRUE /\ Save(t, i)
                            /\ panel' = IF panel = m THEN i ELSE Mix
                         \/ /\ dEtag' = 0 /\ UNCHANGED panel /\ ok' = FALSE /\ Save(0, 0)
                         \/ /\ dEtag' = t /\ ok' = FALSE /\ Save(0, 0)
                            /\ panel' = IF panel = m THEN i ELSE Mix
                    ELSE \* NACK: the display clears its etag; Update then sends a full frame
                         /\ dEtag' = 0 /\ UNCHANGED panel /\ ok' = FALSE /\ Save(0, 0)

\* An upload that read the state (e, m). The connect clears the flag; its air
\* copy can stay set (stale TRUE).
Update(i, e, m) == /\ \/ /\ e # 0 /\ m = i /\ ~(Flag /\ flag) \* Unchanged: nothing is sent
                         /\ asked' = i /\ ok' = TRUE /\ Save(e, m)
                         /\ UNCHANGED <<dEtag, panel, used>>
                      \/ /\ e # 0 /\ m # i /\ Partial(i, e, m)
                      \/ /\ Full(i)
                   /\ flag' \in {FALSE, flag}
                   /\ UNCHANGED <<hEtag, hImg>>

\* An upload reads the file, then waits before its connect.
Read == /\ Race /\ hEtag' = fEtag /\ hImg' = fImg
        /\ UNCHANGED <<dEtag, panel, fEtag, fImg, used, asked, ok, flag>>

\* Another program sends a full frame without an etag.
\* Its connect clears the flag.
Other(i) == /\ Others /\ panel' = i /\ ok' = FALSE /\ flag' = FALSE
            /\ dEtag' \in IF Timeout THEN {0, dEtag} ELSE {0}
            /\ UNCHANGED <<fEtag, fImg, hEtag, hImg, used, asked>>

\* A command that sends no frame: its connect clears the flag.
Connect == /\ Idle /\ flag' = FALSE
           /\ UNCHANGED <<dEtag, panel, fEtag, fImg, hEtag, hImg, used, asked, ok>>

\* A reboot (od reboot, od volume -set) or a power cycle.
Boot == /\ dEtag' = 0 /\ panel' = 0 /\ ok' = FALSE /\ flag' = TRUE
        /\ UNCHANGED <<fEtag, fImg, hEtag, hImg, used, asked>>

Next == \/ \E i \in 1..Imgs : \/ Update(i, fEtag, fImg) \/ Other(i)
                              \/ Race /\ Update(i, hEtag, hImg)
        \/ Read \/ Connect \/ Boot

Spec == Init /\ [][Next]_vars

\* The display takes a partial frame only on the base it was made for.
NoMix == panel # Mix
\* Whenever the file etag matches the display, the file frame is on the panel.
FileTrue == (fEtag # 0 /\ fEtag = dEtag) => panel = fImg
\* Right after an Update with no error, the panel shows the asked frame.
ShowsAsked == ok => panel = asked
=============================================================================
