------------------------------ MODULE Keys ------------------------------
(* The life of the device key: one key file path, and the displays that use it.

   Client: key.go SaveKey, SaveClaimedKey, OpenKeyFile and PromoteKey,
   sec2claim.go confirm, sec2key.go RotateKey and Unclaim,
   cmd/opendisplay/claim.go with its forgetKey. A command is a
   list of steps (todo). The device lock lets one command run at a time, but
   claim looks at a named FILE before it has that lock (CheckFirst).

   A step that fails ends the command, as Stop does. SaveKey can also fail after
   its rename, when the folder sync fails: FILE then holds the new key and claim
   sends ABORT. That is a Stop between "put" and "sync". On Windows, a file that
   another program holds makes a step wait for 2 s and then fail (untilFree).

   After a lost ROTATE_CONFIRM reply, RotateKey opens a session on the same link
   with the new key, or with the old one when the display refuses that. With the
   new key it goes on to PromoteKey, as Run does after a reply that came. With
   the old key it ends with FILE.new in place, as Stop does before "commit". So
   this changes the session, but no file and no order, and needs no step here.
   A FILE.new that another user made is not here: readStaged refuses it.

   A key change by write-config on a 2.x display is not here: the user changes
   the key file by hand, and the CLI says so before the write (warnKey).

   Display: firmware 3.x od_sec2_key_cmd, and claim_confirm of release 3.4.0.
   It stores a key change first and replies then. A key that it offered
   (NONCE or ROTATE) dies with the link. A factory reset removes its key.

   Files: FILE ("key"), FILE.new and FILE.old. SaveKey syncs the content
   before the rename, so a file always holds a whole key. A power loss can
   undo the renames and removes that no folder sync followed (log): none, some
   or all of them. A file system with an ordered journal undoes the last ones;
   POSIX permits any of them (Reorder).

   A stop of the program can occur between two steps, so an invariant that
   holds in each state also holds after a stop. Key 0 means no key. *)
EXTENDS Integers, Sequences

CONSTANTS Disp,     \* the displays that use this key file
          Explicit, \* TRUE: -key-file or $OPENDISPLAY_KEY_FILE; FALSE: the default path
          Same,     \* TRUE: all displays start with one key (a 2.x key, kept by firmware 3.x)
          MaxKey,   \* keys in a run
          Cmds,     \* commands that the user runs
          Order,    \* "today"; "late": claim saves after CONFIRM;
                    \* "early": rotate promotes before ROTATE_CONFIRM
          DirSync,  \* TRUE: SaveKey syncs the folder after the rename (not on Windows)
          Reorder,  \* TRUE: a power loss can keep a change and undo one before it
          CheckFirst, \* TRUE: claim looks at a named FILE before it has the device lock
          Fix       \* "claim": claim refuses an explicit FILE that exists, and
                    \* unclaim keeps an explicit FILE (the code since 2026-12-20);
                    \* "again": claim looks at a named FILE again before it saves,
                    \* and "retire": claim removes FILE.new before it saves FILE, and
                    \* unclaim removes the three default files (both since 2026-12-28);
                    \* "sync": SaveKey also syncs the folder before the rename (not in the code)

Files == {"key", "new", "old"}

VARIABLES disp, \* the key of each display
          pend, \* the key that each display offered in this session
          file, \* what a program reads in each file
          disk, \* what each file holds on the disk after the last folder sync
          log,  \* the changes after that sync, in order
          todo, \* the steps that the running command has left
          passed, \* a claim saw no named FILE, and waits for the lock
          used  \* the last key that a display made

vars == <<disp, pend, file, disk, log, todo, passed, used>>

NoPend == [d \in Disp |-> 0]

\* Key 1 is the key from before the run. A dead key 1 can be in FILE.
Init == /\ disp \in IF Same THEN {[d \in Disp |-> 1]}
                    ELSE {NoPend} \cup {[NoPend EXCEPT ![d] = 1] : d \in Disp}
        /\ \E k \in {0, 1} : /\ (disp # NoPend => k = 1)
                             /\ file = [key |-> k, new |-> 0, old |-> 0]
        /\ disk = file /\ log = <<>>
        /\ pend = NoPend /\ todo = <<>> /\ passed = FALSE /\ used = 1

----------------------------------------------------------------------------
\* The steps of the commands

Step(op, f, d, k) == <<[op |-> op, f |-> f, d |-> d, k |-> k]>>
Offer(d, k)  == Step("offer", "", d, k)    \* NONCE or ROTATE: the display gives key k
Commit(d, k) == Step("commit", "", d, k)   \* CONFIRM, ROTATE_CONFIRM, or UNCLAIM (k = 0)
Remove(f)    == Step("put", f, 0, 0)       \* os.Remove: no folder sync
Sync(on)     == IF on THEN Step("sync", "", 0, 0) ELSE <<>>
Save(f, k)   == Sync("sync" \in Fix) \o Step("put", f, 0, k) \o Sync(DirSync)

Promote(new, old) == Save("old", old) \o Save("key", new) \o Remove("new")

Retire(fs) == IF "retire" \in Fix THEN fs ELSE <<>>
SaveClaimed(k) == (IF "again" \in Fix /\ Explicit THEN Step("check", "key", 0, 0) ELSE <<>>)
                  \o Retire(Remove("new")) \o Save("key", k)

Claim(d, k) == Offer(d, k) \o IF Order = "late" THEN Commit(d, k) \o SaveClaimed(k)
                              ELSE SaveClaimed(k) \o Commit(d, k)

Rotate(d, k, old) == Offer(d, k) \o Save("new", k) \o
                     IF Order = "early" THEN Promote(k, old) \o Commit(d, k)
                     ELSE Commit(d, k) \o Promote(k, old)

Unclaim(d) == Commit(d, 0) \o IF "claim" \in Fix /\ Explicit THEN <<>>
                              ELSE Retire(Remove("new") \o Remove("old")) \o Remove("key")

\* The command after the display d opened with key k.
Body(c, d, k) == CASE c = "rotate"  -> Rotate(d, used + 1, k)
                   [] c = "unclaim" -> Unclaim(d)
                   [] OTHER         -> <<>>   \* open; a claimed display refuses claim

\* claim looks for a named FILE (checkNewKeyFile). Another command can run before
\* this one gets the lock.
Look == /\ CheckFirst /\ Explicit /\ "claim" \in Fix /\ file["key"] = 0
        /\ passed' = TRUE /\ UNCHANGED <<disp, pend, file, disk, log, todo, used>>

\* OpenKeyFile, then the command. A missing explicit FILE is an error. With
\* no FILE the client does not try FILE.new. Only claim goes on with an
\* unclaimed display.
Start(c, d) ==
  /\ todo = <<>> /\ c \in Cmds
  /\ c \in {"claim", "rotate"} => used < MaxKey
  /\ \/ /\ disp[d] = 0 /\ c = "claim"
        /\ Explicit => passed \/ (file["key"] = 0) = ("claim" \in Fix)
        /\ passed' = FALSE /\ todo' = Claim(d, used + 1)
     \/ /\ disp[d] # 0 /\ file["key"] = disp[d]
        /\ todo' = Body(c, d, disp[d]) /\ UNCHANGED passed
     \/ /\ disp[d] # 0 /\ file["key"] \notin {0, disp[d]} /\ file["new"] = disp[d]
        /\ todo' = Promote(disp[d], file["key"]) \o Body(c, d, disp[d]) /\ UNCHANGED passed
  /\ used' = IF \E i \in 1..Len(todo') : todo'[i].op = "offer" THEN used + 1 ELSE used
  /\ UNCHANGED <<disp, pend, file, disk, log>>

\* One step. A lost reply, or a refusal after a reset, ends the command.
Run ==
  /\ todo # <<>> /\ UNCHANGED <<used, passed>>
  /\ LET s == Head(todo) IN
     CASE s.op = "put"   -> /\ file' = [file EXCEPT ![s.f] = s.k]
                            /\ log' = IF file[s.f] = s.k THEN log ELSE Append(log, [f |-> s.f, k |-> s.k])
                            /\ todo' = Tail(todo) /\ UNCHANGED <<disp, pend, disk>>
       [] s.op = "sync"  -> /\ disk' = file /\ log' = <<>>
                            /\ todo' = Tail(todo) /\ UNCHANGED <<disp, pend, file>>
       [] s.op = "offer" -> /\ pend' = [pend EXCEPT ![s.d] = s.k]
                            /\ todo' = Tail(todo) /\ UNCHANGED <<disp, file, disk, log>>
       [] s.op = "check" -> /\ UNCHANGED <<disp, file, disk, log>>
                            /\ IF file[s.f] = 0 THEN todo' = Tail(todo) /\ UNCHANGED pend
                                               ELSE todo' = <<>> /\ pend' = NoPend
       [] OTHER          -> /\ UNCHANGED <<file, disk, log>> /\ pend' = NoPend
                            /\ IF IF s.k = 0 THEN disp[s.d] # 0 ELSE pend[s.d] = s.k
                               THEN disp' = [disp EXCEPT ![s.d] = s.k] /\ todo' \in {Tail(todo), <<>>}
                               ELSE UNCHANGED disp /\ todo' = <<>>

\* The program stops, or the link drops before the display gets the frame.
Stop == /\ todo # <<>> /\ todo' = <<>> /\ pend' = NoPend
        /\ UNCHANGED <<disp, file, disk, log, passed, used>>

RECURSIVE Apply(_, _, _)
Apply(d, kept, i) == IF i > Len(log) THEN d
                     ELSE Apply(IF i \in kept THEN [d EXCEPT ![log[i].f] = log[i].k] ELSE d, kept, i + 1)

PowerLoss == /\ \E kept \in IF Reorder THEN SUBSET (1..Len(log)) ELSE {1..n : n \in 0..Len(log)} :
                  disk' = Apply(disk, kept, 1)
             /\ file' = disk' /\ log' = <<>>
             /\ todo' = <<>> /\ passed' = FALSE /\ pend' = NoPend /\ UNCHANGED <<disp, used>>

Reset(d) == /\ disp' = [disp EXCEPT ![d] = 0] /\ pend' = [pend EXCEPT ![d] = 0]
            /\ UNCHANGED <<file, disk, log, todo, passed, used>>

\* The user deletes FILE when no display has a key.
Delete == /\ todo = <<>> /\ disp = NoPend /\ file["key"] # 0
          /\ file' = [file EXCEPT !["key"] = 0] /\ log' = Append(log, [f |-> "key", k |-> 0])
          /\ UNCHANGED <<disp, pend, disk, todo, passed, used>>

Next == \/ \E c \in Cmds, d \in Disp : Start(c, d)
        \/ Look \/ Run \/ Stop \/ PowerLoss \/ Delete
        \/ \E d \in Disp : Reset(d)

Spec == Init /\ [][Next]_vars

----------------------------------------------------------------------------
\* Rule 1: FILE, or FILE.new after a refusal of FILE, opens each claimed display.
Opens == \A d \in Disp : disp[d] # 0 => file["key"] # 0 /\ disp[d] \in {file["key"], file["new"]}
\* Rule 2: some file, FILE.old included, holds the key of each claimed display.
Kept == \A d \in Disp : disp[d] # 0 => \E f \in Files : file[f] = disp[d]
\* Rule 3: a rotation replaces the key in FILE only when FILE.old holds that key.
Rotated == /\ file["key"] # 0 /\ file'["key"] \notin {0, file["key"]}
           /\ \E d \in Disp : disp[d] = file'["key"]
OldStays == [][Rotated => file["old"] = file["key"]]_vars
\* Rule 4: FILE.new, which the client tries after a refusal of FILE, never holds a
\* key of an older generation than FILE. A display makes the keys in rising order.
\* A rotation leaves the last key in FILE until the promote: FILE can lag behind.
NoRetired == file["key"] # 0 => file["new"] = 0 \/ file["new"] >= file["key"]
\* Rule 5: unclaim removes FILE last, so no older key stays behind it, also after a stop.
Removes == todo # <<>> /\ todo' = Tail(todo) /\ file["key"] # 0 /\ file'["key"] = 0
Forgets == [][Removes => file["new"] = 0 /\ file["old"] = 0]_vars
=============================================================================
