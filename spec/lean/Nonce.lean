/-!
Session nonces: no key seals two frames with one nonce. A repeat breaks AES-CCM:
it shows the difference of the two texts and lets an attacker forge frames.

Firmware 2.x: `session.seal` in session.go. One key for both directions. The
client counts from 2^63 (`authenticate`), and the display counts from 0
(`getCurrentNonce` in Firmware src/encryption.cpp).
SEC2: `sec2Session.wrap` in sec2.go, and `Nonce` and `PlainSet` in
internal/sec2wire. The display uses the same rule with its own key
(`od_sec2_seal` in Firmware_Unified shared/core/od_sec2.c).

Assumption for 2.x: at most 2^63 frames in each direction of one session. The
code has no check for this limit. At 1000 frames in a second it takes 292
million years. SEC2 needs no assumption: `wrap` refuses at its limit.

A new session has a new key from random numbers. This file does not prove that.
`TestNoncesMatchLean` runs `seal` and `wrap` on each row that `main` prints.
-/

namespace Nonce

/-- Byte `i` of `n`; byte 0 is the lowest. -/
def byte (n i : Nat) : Nat := n / 256 ^ i % 256

/-- `binary.BigEndian.AppendUint64`. -/
def be64 (n : Nat) : List Nat := [7, 6, 5, 4, 3, 2, 1, 0].map (byte n)

/-- `binary.LittleEndian.AppendUint32`. -/
def le32 (n : Nat) : List Nat := [0, 1, 2, 3].map (byte n)

/-- `session.seal`: the 13 CCM nonce bytes and the next counter. The 16 bytes in
the frame are the session ID and the counter; CCM takes the last 13. -/
def sealFrame (id : List Nat) (counter : Nat) : List Nat × Nat :=
  let nonce := id ++ be64 counter
  (nonce.drop 3, (counter + 1) % 2 ^ 64)

/-- The CCM nonces of `n` frames in a row. -/
def sealAll (id : List Nat) (counter : Nat) : Nat → List (List Nat)
  | 0 => []
  | n + 1 => (sealFrame id counter).1 :: sealAll id (sealFrame id counter).2 n

/-- The first counter of the client and of the display. -/
def clientStart : Nat := 2 ^ 63
def displayStart : Nat := 0

/-- `sec2wire.PlainSet`: the opcodes 0x00 op that go without a seal. -/
def plainSet (op : Nat) : Bool := [0x43, 0x44, 0x46, 0x50, 0x54, 0x55, 0x56].contains op

/-- `sec2wire.Nonce`: the direction, the counter and 8 zero bytes. -/
def nonce (dir ctr : Nat) : List Nat := dir :: (le32 ctr ++ List.replicate 8 0)

/-- The answer of `wrap`: the frame as it is, `ErrSessionLost`, or a sealed frame. -/
inductive Out where
  | plain
  | lost
  | sealed (nonce : List Nat)

/-- `sec2Session.wrap` for a frame with the opcode bytes `hi` and `lo`: the
answer and the next send counter. -/
def wrap (send hi lo : Nat) : Out × Nat :=
  if hi = 0x00 ∧ plainSet lo then (.plain, send)
  else if send ≥ 0xFFFFFFFE then (.lost, send)
  else (.sealed (nonce 0x48 ((send + 1) % 2 ^ 32)), (send + 1) % 2 ^ 32)

/-- The nonces of the sealed frames among the frames `ops`, in order. -/
def wrapAll (send : Nat) : List (Nat × Nat) → List (List Nat)
  | [] => []
  | (hi, lo) :: ops =>
    match wrap send hi lo with
    | (.sealed n, next) => n :: wrapAll next ops
    | (_, next) => wrapAll next ops

theorem be64_inj {a b : Nat} (ha : a < 2 ^ 64) (hb : b < 2 ^ 64) (h : be64 a = be64 b) : a = b := by
  simp [be64, byte] at h
  omega

theorem le32_inj {a b : Nat} (ha : a < 2 ^ 32) (hb : b < 2 ^ 32) (h : le32 a = le32 b) : a = b := by
  simp [le32, byte] at h
  omega

theorem seal_inj {id : List Nat} (len : id.length = 8) {a b : Nat} (ha : a < 2 ^ 64) (hb : b < 2 ^ 64)
    (h : (sealFrame id a).1 = (sealFrame id b).1) : a = b := by
  simp only [sealFrame] at h
  rw [List.drop_append_of_le_length (by omega), List.drop_append_of_le_length (by omega)] at h
  exact be64_inj ha hb (List.append_cancel_left h)

/-- Each nonce of a run comes from a counter of the run. -/
theorem mem_sealAll {id : List Nat} {x : List Nat} : ∀ n c, c + n ≤ 2 ^ 64 → x ∈ sealAll id c n →
    ∃ k, c ≤ k ∧ k < c + n ∧ x = (sealFrame id k).1 := by
  intro n
  induction n with
  | zero => intro c _ h; simp [sealAll] at h
  | succ n ih =>
    intro c hc h
    rcases List.mem_cons.mp h with h | h
    · exact ⟨c, by omega, by omega, h⟩
    · by_cases z : n = 0
      · subst z; simp [sealAll] at h
      · have next : (sealFrame id c).2 = c + 1 := Nat.mod_eq_of_lt (by omega)
        rw [next] at h
        obtain ⟨k, h1, h2, h3⟩ := ih (c + 1) (by omega) h
        exact ⟨k, by omega, by omega, h3⟩

theorem sealAll_nodup {id : List Nat} (len : id.length = 8) : ∀ n c, c + n ≤ 2 ^ 64 → (sealAll id c n).Nodup := by
  intro n
  induction n with
  | zero => intro c _; simp [sealAll]
  | succ n ih =>
    intro c hc
    unfold sealAll
    by_cases z : n = 0
    · subst z; simp [sealAll]
    · have next : (sealFrame id c).2 = c + 1 := Nat.mod_eq_of_lt (by omega)
      rw [next]
      refine List.nodup_cons.mpr ⟨fun h => ?_, ih (c + 1) (by omega)⟩
      obtain ⟨k, h1, h2, h3⟩ := mem_sealAll n (c + 1) (by omega) h
      have := seal_inj len (by omega) (by omega) h3
      omega

/-- **2.x: no nonce repeats.** In one session, all nonces of the commands and of
the replies are different, for each session ID and up to 2^63 frames in each
direction. -/
theorem v2_no_repeat {id : List Nat} (len : id.length = 8) {commands replies : Nat}
    (hc : commands ≤ 2 ^ 63) (hr : replies ≤ 2 ^ 63) :
    (sealAll id clientStart commands ++ sealAll id displayStart replies).Nodup := by
  unfold clientStart displayStart
  refine List.nodup_append.mpr ⟨sealAll_nodup len _ _ (by omega), sealAll_nodup len _ _ (by omega), ?_⟩
  intro a ha b hb e
  obtain ⟨j, j1, j2, j3⟩ := mem_sealAll _ _ (by omega) ha
  obtain ⟨k, k1, k2, k3⟩ := mem_sealAll _ _ (by omega) hb
  have := seal_inj len (by omega) (by omega) (j3 ▸ k3 ▸ e)
  omega

/-- The limit is exact: after 2^63 commands the client uses the first nonce of
the display. -/
example : (sealFrame [1, 2, 3, 4, 5, 6, 7, 8] ((clientStart + 2 ^ 63) % 2 ^ 64)).1 =
    (sealFrame [1, 2, 3, 4, 5, 6, 7, 8] displayStart).1 := by decide

/-- Each SEC2 nonce comes from a counter above the last one, 0xFFFFFFFE at most. -/
theorem mem_wrapAll {x : List Nat} : ∀ ops send, send ≤ 0xFFFFFFFE → x ∈ wrapAll send ops →
    ∃ k, send < k ∧ k ≤ 0xFFFFFFFE ∧ x = nonce 0x48 k := by
  intro ops
  induction ops with
  | nil => intro send _ h; simp [wrapAll] at h
  | cons op ops ih =>
    intro send hs h
    obtain ⟨hi, lo⟩ := op
    unfold wrapAll wrap at h
    by_cases p : hi = 0x00 ∧ plainSet lo
    · simp only [p, and_self, ite_true] at h
      exact ih send hs h
    · by_cases l : send ≥ 0xFFFFFFFE
      · simp only [p, l, ite_true, ite_false] at h
        exact ih send hs h
      · have next : (send + 1) % 2 ^ 32 = send + 1 := Nat.mod_eq_of_lt (by omega)
        simp only [p, l, ite_false, next] at h
        rcases List.mem_cons.mp h with h | h
        · exact ⟨send + 1, by omega, by omega, h⟩
        · obtain ⟨k, h1, h2, h3⟩ := ih (send + 1) (by omega) h
          exact ⟨k, by omega, h2, h3⟩

theorem nonce_inj {d a b : Nat} (ha : a < 2 ^ 32) (hb : b < 2 ^ 32) (h : nonce d a = nonce d b) : a = b := by
  simp only [nonce, List.cons.injEq, true_and] at h
  exact le32_inj ha hb (List.append_cancel_right h)

/-- **SEC2: no nonce repeats.** In one session, all nonces of the sealed commands
are different, for each list of commands of any length. No limit is assumed:
after counter 0xFFFFFFFE, `wrap` seals nothing. -/
theorem sec2_no_repeat (ops : List (Nat × Nat)) : (wrapAll 0 ops).Nodup := by
  suffices ∀ (ops : List (Nat × Nat)) send, send ≤ 0xFFFFFFFE → (wrapAll send ops).Nodup from this ops 0 (by omega)
  intro ops
  induction ops with
  | nil => intro send _; simp [wrapAll]
  | cons op ops ih =>
    intro send hs
    obtain ⟨hi, lo⟩ := op
    unfold wrapAll wrap
    by_cases p : hi = 0x00 ∧ plainSet lo
    · simp only [p, and_self, ite_true]
      exact ih send hs
    · by_cases l : send ≥ 0xFFFFFFFE
      · simp only [p, l, ite_true, ite_false]
        exact ih send hs
      · have next : (send + 1) % 2 ^ 32 = send + 1 := Nat.mod_eq_of_lt (by omega)
        simp only [p, l, ite_false, next]
        refine List.nodup_cons.mpr ⟨fun h => ?_, ih (send + 1) (by omega)⟩
        obtain ⟨k, h1, h2, h3⟩ := mem_wrapAll ops (send + 1) (by omega) h
        have := nonce_inj (by omega) (by omega) h3
        omega

/-- **The claims are not empty.** Three commands and two replies of a 2.x session
have 5 nonces. Of four SEC2 commands, the two that need a seal have 2. -/
theorem some_run : (sealAll [1, 2, 3, 4, 5, 6, 7, 8] clientStart 3 ++ sealAll [1, 2, 3, 4, 5, 6, 7, 8] displayStart 2).length = 5 ∧
    (wrapAll 0 [(0, 0x43), (0, 0x71), (0, 0x54), (0, 0x72)]).length = 2 := by decide

def hex (b : List Nat) : String :=
  let digits := "0123456789abcdef".toList
  String.ofList (b.flatMap fun x => [digits[x / 16]!, digits[x % 16]!])

/-- The next pseudo-random number. -/
def rnd (x : Nat) : Nat := (x * 1103515245 + 12345) % 2147483648

/-- `count` pseudo-random numbers below `limit`. -/
def random (count seed limit : Nat) : List Nat := Id.run do
  let mut x := seed
  let mut out := []
  for _ in List.range count do
    let a := rnd x
    let b := rnd a
    x := rnd b
    out := (a * 2 ^ 62 + b * 2 ^ 31 + x) % limit :: out
  return out.reverse

/-- Rows for `TestNoncesMatchLean`. A 2.x row starts with 2: the counter, the CCM
nonce and the next counter, for the session ID a0 to a7. A SEC2 row starts with
3: the send counter, the opcode, the answer and the next send counter. The first
row of each kind has the first counter of a session. -/
def rows : List String :=
  let id := (List.range 8).map (0xA0 + ·)
  let edges (bits : Nat) := (List.range bits).flatMap fun k => [2 ^ k - 1, 2 ^ k, 2 ^ k + 1]
  let v2 (c : Nat) := s!"2 {c} {hex (sealFrame id c).1} {(sealFrame id c).2}"
  let v3 (send hi lo : Nat) :=
    let (o, next) := wrap send hi lo
    let answer := match o with
      | .plain => "plain"
      | .lost => "lost"
      | .sealed n => hex n
    s!"3 {send} {hex [hi, lo]} {answer} {next}"
  (clientStart :: edges 64 ++ [2 ^ 64 - 2, 2 ^ 64 - 1] ++ random 60 20261228 (2 ^ 64)).map v2 ++
  (0 :: edges 32 ++ [0xFFFFFFFC, 0xFFFFFFFD, 0xFFFFFFFE, 0xFFFFFFFF] ++ random 60 20261229 (2 ^ 32)).map (v3 · 0 0x71) ++
  (List.range 256).map (v3 7 0 ·) ++ [0x43, 0x44, 0x46, 0x50, 0x54, 0x55, 0x56].map (v3 7 1 ·)

end Nonce

#print axioms Nonce.v2_no_repeat
#print axioms Nonce.sec2_no_repeat
#print axioms Nonce.some_run

def main : IO Unit := Nonce.rows.forM IO.println
