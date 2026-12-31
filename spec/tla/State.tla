----------------------------- MODULE State -----------------------------
(* The -state file and the display etag.

   Client: partial.go Update and cmd/opendisplay upload.go run, loadState, send
   and saveState (safefile.Write). An upload scans, connects, reads
   the file and calls Update. Update sends a partial frame against the recorded
   frame or a full frame with a new etag and records the result (empty after any
   error). The CLI saves it with a temp file and a rename. The process can stop
   before the save. The device lock lets one process at a time use the display.

   FullAfter, FullShare, a display with no pipe and a refused partial only
   make Update send a full frame. Full(i) is always possible here, so the
   model holds these rules without the Partials count. A refused partial and
   the full frame after it in the same call are two steps: Partial, then Full.
   Before a frame with no END, dropOldEtag sends a partial START with a random
   etag: the display refuses it and clears its etag (ClearFirst). ADR 7 item 12
   names the uploads that cannot do this.
   When the connect has to scan again, the newer flag counts (Conn.Found). The
   time from the last advert to the connect stays (Gap).
   Device.etagLost also only makes Update send a full frame. It ends with the
   Device, and each upload here is a new process, so the model has no memory of
   it. serve and shell keep the link and the Rebooted value of its connect: that
   value can stay TRUE for longer, which only sends more full frames.

   Device: Firmware src/display_service.cpp, Firmware_Unified
   shared/core/od_xfer.c. A partial START needs old_etag = displayed_etag,
   else a NACK clears it. A full frame sets the new etag, or clears it when
   the frame has none. A partial that fails clears it, but a START with a bad
   header and a link that drops keep it. A full transfer that
   stops before the refresh keeps it, and the panel keeps its frame. A refresh
   that times out clears it only when the frame has an etag
   (directWriteFinishAndRefresh, od_xfer_pipe_refresh). An uncompressed full
   frame ends at its last byte with no END, so its etag never goes out. A boot
   draws the boot screen and sets displayed_etag to 0. A deep-sleep wake does
   neither; a wake from RTC power-off sets the etag to 0 and keeps the panel,
   which only sends more full frames. A link drop after the refresh leaves the
   new frame and etag on the device, but the client sees an error.

   Advert reboot flag (Firmware src/main.cpp rebootFlag): set on every boot
   but a deep-sleep wake, and by a config write. Cleared when any client
   connects, also for a command that sends no frame. The air copy can stay set
   for up to 60 s after the connect, so the client can read a stale TRUE. With
   Flag, Update does not skip an unchanged frame while the flag is set. With
   WriteAhead, the client empties the state file before it sends, so a stop
   leaves no state.

   Frames are 1..Imgs, the boot screen is 0. A partial frame on a wrong base
   leaves a mix of two frames: Mix. *)
EXTENDS Integers

CONSTANTS Imgs,   \* frames the user may send
          Etags,  \* new etags in a run (GenerateEtag: 32-bit random, no repeat here)
          Others, \* TRUE: another program also sends frames
          NoEnd,  \* this program also sends full frames with no END: "state" with -state,
                  \* "plain" without it
          Timeout, \* TRUE: the refresh of a frame that has no etag can time out
          Idle,   \* TRUE: a command that sends no frame (info, buzz) can connect
          Race,   \* TRUE: another upload with the same state file can run between
                  \* the read of the file and the connect
          Gap,    \* TRUE: the flag comes from the scan, and the display can restart
                  \* between the scan and the connect
          Crash,  \* TRUE: the process can stop between Update and saveState
          Power,  \* TRUE: the computer can lose its power
          Flag,   \* TRUE: Update reads the advert reboot flag
          WriteAhead, \* TRUE: the state file is emptied before a send
          Sync,   \* TRUE: saveState syncs the folder after the rename
          ClearFirst, \* TRUE: the client clears the etag of the display before a frame with no END
          Verify  \* TRUE: upload -verify, an unchanged frame goes as a small partial frame

Mix == -1

VARIABLES dEtag, panel,   \* device
          fEtag, fImg,    \* the state file (fEtag = 0: no state)
          back,           \* what the file can hold after a power loss: {} without Power
          hEtag, hImg,    \* the state that a waiting upload read before
          seen,           \* the flag that a waiting upload got from its scan: 0 none, 1 clear, 2 set
          used,           \* etags handed out so far
          asked, ok,      \* frame of the last Update, and whether it returned no error
          flag            \* the advert reboot flag as the client reads it

vars == <<dEtag, panel, fEtag, fImg, back, hEtag, hImg, seen, used, asked, ok, flag>>

Init == /\ dEtag = 0 /\ panel = 0 /\ fEtag = 0 /\ fImg = 0 /\ hEtag = 0 /\ hImg = 0
        /\ back = (IF Power THEN {<<0, 0>>} ELSE {}) /\ seen = 0
        /\ used = 0 /\ asked = 0 /\ ok = FALSE /\ flag = FALSE

\* The file gets the records s, last is the last one. Each holds a whole record:
\* safefile.Write syncs the content before the rename. With no folder sync, a power
\* loss can undo none, some or all of the renames.
Wrote(s, last) == back' = IF ~Power THEN {} ELSE IF Sync THEN {last} ELSE back \cup s

\* After a send: save the state, or stop before the save. A stop keeps the
\* old file, or no state with WriteAhead.
Save(e, i) == \/ /\ fEtag' = e /\ fImg' = i
                 /\ Wrote({<<e, i>>} \cup (IF WriteAhead THEN {<<0, 0>>} ELSE {}), <<e, i>>)
              \/ /\ Crash
                 /\ IF WriteAhead THEN fEtag' = 0 /\ fImg' = 0 /\ Wrote({<<0, 0>>}, <<0, 0>>)
                                  ELSE UNCHANGED <<fEtag, fImg, back>>

\* The display shows a frame that came with no etag, or its refresh times out.
Bare(i) == \/ dEtag' = 0 /\ panel' = i /\ ok' = TRUE
           \/ Timeout /\ dEtag' = (IF ClearFirst THEN 0 ELSE dEtag) /\ panel' \in {i, panel} /\ ok' = FALSE

\* Full frame with a new etag. Outcomes: the device refreshes and the client
\* gets the ACK; the link drops before the refresh; it drops after it; the
\* refresh times out. A frame with no END also ends as Bare says.
Full(i) == /\ used < Etags
           /\ LET t == used + 1 IN
              /\ used' = t /\ asked' = i
              /\ \/ /\ dEtag' = t /\ panel' = i /\ ok' = TRUE  /\ Save(t, i)
                 \/ /\ UNCHANGED <<dEtag, panel>> /\ ok' = FALSE /\ Save(0, 0)
                 \/ /\ dEtag' = t /\ panel' = i /\ ok' = FALSE /\ Save(0, 0)
                 \/ /\ dEtag' = 0 /\ panel' \in {i, panel} /\ ok' = FALSE /\ Save(0, 0)
                 \/ /\ "state" \in NoEnd /\ Bare(i) /\ Save(0, 0)

\* Partial frame against the recorded frame m with the etag e.
Partial(i, e, m) == /\ used < Etags
              /\ LET t == used + 1 IN
                 /\ used' = t /\ asked' = i
                 /\ IF dEtag = e
                    THEN \/ /\ dEtag' = t /\ ok' = TRUE /\ Save(t, i)
                            /\ panel' = IF panel = m THEN i ELSE Mix
                         \/ /\ dEtag' \in {0, dEtag} /\ UNCHANGED panel /\ ok' = FALSE /\ Save(0, 0)
                         \/ /\ dEtag' = t /\ ok' = FALSE /\ Save(0, 0)
                            /\ panel' = IF panel = m THEN i ELSE Mix
                    ELSE \* NACK: the display clears its etag; Update then sends a full frame
                         /\ dEtag' = 0 /\ UNCHANGED panel /\ ok' = FALSE /\ Save(0, 0)

\* An upload that read the state (e, m) and the flag rb. The connect clears the
\* flag; its air copy can stay set (stale TRUE).
Update(i, e, m, rb) ==
                   /\ LET same == e # 0 /\ m = i /\ ~(Flag /\ rb) IN
                      \/ /\ same /\ ~Verify \* Unchanged: nothing is sent
                         /\ asked' = i /\ ok' = TRUE /\ Save(e, m)
                         /\ UNCHANGED <<dEtag, panel, used>>
                      \/ /\ same /\ Verify /\ Partial(i, e, m)
                      \/ /\ e # 0 /\ m # i /\ Partial(i, e, m)
                      \/ /\ Full(i)
                   /\ flag' \in {FALSE, flag} /\ seen' = 0
                   /\ UNCHANGED <<hEtag, hImg>>

\* The scan, the connect and the read of the file follow each other at once.
Upload(i) == seen = 0 /\ Update(i, fEtag, fImg, flag)
\* The connect comes some time after the scan.
UploadAfterScan(i) == seen # 0 /\ Update(i, fEtag, fImg, seen = 2)
\* The connect comes some time after the read of the file.
UploadAfterRead(i) == Race /\ Update(i, hEtag, hImg, flag)

\* An upload scans, then waits before its connect.
Scan == /\ Gap /\ seen = 0 /\ seen' = (IF flag THEN 2 ELSE 1)
        /\ UNCHANGED <<dEtag, panel, fEtag, fImg, back, hEtag, hImg, used, asked, ok, flag>>

\* An upload reads the file, then waits before its connect.
Read == /\ Race /\ hEtag' = fEtag /\ hImg' = fImg
        /\ UNCHANGED <<dEtag, panel, fEtag, fImg, back, seen, used, asked, ok, flag>>

\* Another program sends a full frame without an etag.
\* Its connect clears the flag.
Other(i) == /\ Others /\ panel' = i /\ ok' = FALSE /\ flag' = FALSE
            /\ dEtag' \in IF Timeout THEN {0, dEtag} ELSE {0}
            /\ UNCHANGED <<fEtag, fImg, back, hEtag, hImg, seen, used, asked>>

\* This program sends a full frame with no END and with no -state.
Raw(i) == /\ "plain" \in NoEnd /\ seen = 0 /\ (Bare(i) /\ asked' = i) /\ flag' = FALSE
          /\ UNCHANGED <<fEtag, fImg, back, hEtag, hImg, seen, used>>

\* A command that sends no frame: its connect clears the flag.
Connect == /\ Idle /\ flag' = FALSE
           /\ UNCHANGED <<dEtag, panel, fEtag, fImg, back, hEtag, hImg, seen, used, asked, ok>>

\* A reboot (od reboot) or a power cycle. A config save (od volume -set) is a weaker case: it sets only the flag.
Boot == /\ dEtag' = 0 /\ panel' = 0 /\ ok' = FALSE /\ flag' = TRUE
        /\ UNCHANGED <<fEtag, fImg, back, hEtag, hImg, seen, used, asked>>

\* The computer loses its power. The display keeps its own power.
PowerLoss == /\ \E b \in back : fEtag' = b[1] /\ fImg' = b[2] /\ back' = {b}
             /\ hEtag' = 0 /\ hImg' = 0 /\ seen' = 0
             /\ UNCHANGED <<dEtag, panel, used, asked, ok, flag>>

Next == \/ \E i \in 1..Imgs : Upload(i) \/ UploadAfterScan(i) \/ UploadAfterRead(i) \/ Other(i) \/ Raw(i)
        \/ Scan \/ Read \/ Connect \/ Boot \/ PowerLoss

Spec == Init /\ [][Next]_vars

\* The display takes a partial frame only on the base it was made for.
NoMix == panel # Mix
\* Whenever the file etag matches the display, the file frame is on the panel.
FileTrue == (fEtag # 0 /\ fEtag = dEtag) => panel = fImg
\* Right after an Update with no error, the panel shows the asked frame.
ShowsAsked == ok => panel = asked
=============================================================================
