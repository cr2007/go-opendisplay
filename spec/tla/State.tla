----------------------------- MODULE State -----------------------------
(* The -state file and the display etag.

   Client: partial.go Update and cmd/opendisplay upload.go loadState and
   saveState. Update loads the file, sends a partial frame against the
   recorded frame or a full frame with a new etag, records the result (empty
   after any error) and saves it with a temp file and a rename. The process
   can stop before the save.

   Device: Firmware src/display_service.cpp. A partial START needs
   old_etag = displayed_etag, else a NACK clears it. A full frame sets the
   new etag, or clears it when the frame has none. A failed or incomplete
   transfer clears it. A boot draws the boot screen; displayed_etag is
   RTC_DATA_ATTR, set to 0 on every boot but a deep-sleep wake, and a wake
   skips initDisplay. A link drop after the refresh leaves the new frame and
   etag on the device, but the client sees an error.

   Advert reboot flag (Firmware src/main.cpp rebootFlag): set on every boot
   but a deep-sleep wake, cleared when a client connects. The air copy can
   stay set for up to 60 s after the connect, so the client can read a stale
   TRUE, never a stale FALSE after a boot it did not see. Another client
   that connects after the boot clears it. With Flag, Update does not skip an
   unchanged frame while the flag is set. With WriteAhead, the client
   empties the state file before it sends, so a stop leaves no state.

   Frames are 1..Imgs, the boot screen is 0. A partial frame on a wrong base
   leaves a mix of two frames: Mix. *)
EXTENDS Integers

CONSTANTS Imgs,   \* frames the user may send
          Etags,  \* new etags in a run (GenerateEtag: 32-bit random, no repeat here)
          Others, \* TRUE: another program also sends frames, without the state file
          Crash,  \* TRUE: the process can stop between Update and saveState
          Flag,   \* TRUE: Update reads the advert reboot flag
          WriteAhead \* TRUE: the state file is emptied before a send

Mix == -1

VARIABLES dEtag, panel,   \* device
          fEtag, fImg,    \* the state file (fEtag = 0: no state)
          used,           \* etags handed out so far
          asked, ok,      \* frame of the last Update, and whether it returned no error
          flag            \* the advert reboot flag as the client reads it

vars == <<dEtag, panel, fEtag, fImg, used, asked, ok, flag>>

Init == /\ dEtag = 0 /\ panel = 0 /\ fEtag = 0 /\ fImg = 0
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

\* Partial frame against the recorded frame fImg.
Partial(i) == /\ used < Etags
              /\ LET t == used + 1 IN
                 /\ used' = t /\ asked' = i
                 /\ IF dEtag = fEtag
                    THEN \/ /\ dEtag' = t /\ ok' = TRUE /\ Save(t, i)
                            /\ panel' = IF panel = fImg THEN i ELSE Mix
                         \/ /\ dEtag' = 0 /\ UNCHANGED panel /\ ok' = FALSE /\ Save(0, 0)
                         \/ /\ dEtag' = t /\ ok' = FALSE /\ Save(0, 0)
                            /\ panel' = IF panel = fImg THEN i ELSE Mix
                    ELSE \* NACK: the display clears its etag; Update then sends a full frame
                         /\ dEtag' = 0 /\ UNCHANGED panel /\ ok' = FALSE /\ Save(0, 0)

\* The connect clears the flag; its air copy can stay set (stale TRUE).
Update(i) == /\ \/ /\ fEtag # 0 /\ fImg = i /\ ~(Flag /\ flag) \* Unchanged: nothing is sent
                   /\ asked' = i /\ ok' = TRUE
                   /\ UNCHANGED <<dEtag, panel, fEtag, fImg, used>>
                \/ /\ fEtag # 0 /\ fImg # i /\ Partial(i)
                \/ /\ Full(i)
             /\ flag' \in {FALSE, flag}

\* Another program sends a full frame without an etag.
\* Its connect clears the flag.
Other(i) == /\ Others /\ dEtag' = 0 /\ panel' = i /\ ok' = FALSE /\ flag' = FALSE
            /\ UNCHANGED <<fEtag, fImg, used, asked>>

\* A reboot (od reboot, od volume -set) or a power cycle.
Boot == /\ dEtag' = 0 /\ panel' = 0 /\ ok' = FALSE /\ flag' = TRUE
        /\ UNCHANGED <<fEtag, fImg, used, asked>>

Next == \/ \E i \in 1..Imgs : Update(i) \/ Other(i)
        \/ Boot

Spec == Init /\ [][Next]_vars

\* The display takes a partial frame only on the base it was made for.
NoMix == panel # Mix
\* Whenever the file etag matches the display, the file frame is on the panel.
FileTrue == (fEtag # 0 /\ fEtag = dEtag) => panel = fImg
\* Right after an Update with no error, the panel shows the asked frame.
ShowsAsked == ok => panel = asked
=============================================================================
