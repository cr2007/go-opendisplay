/-!
Config read (0x0040): what the client joins from the parts of the reply is the
config of the display, or nothing.

Client: `ConfigReader.Add` and `keep` in protocol/protocol.go, and the loop of
`readConfigOnce` in device.go. The names of the steps are the same.
Display: `handleReadConfig` in Firmware src/communication.cpp.

The proof holds for any cut into parts, any order, any count of repeats, any
loss, and extra parts with a number that the config does not have.

Assumption: a frame that names a part of the config carries this part. The
session gives this (`acceptPlain` drops a config part with no seal). On a
link with no key, a wrong part with the right length stays possible.

`TestConfigReaderMatchesLean` runs `ConfigReader` on each row that `main` prints.
-/

namespace ConfigRead

abbrev Bytes := List UInt8

/-- `binary.LittleEndian.Uint16`. -/
def le16 (lo hi : UInt8) : Nat := lo.toNat + 256 * hi.toNat

/-- `ConfigReader`: the total, and the chunks by number. -/
structure Reader where
  total : Nat := 0
  chunks : List (Nat × Bytes) := []

/-- The map read `r.chunks[i]`. -/
def find : List (Nat × Bytes) → Nat → Option Bytes
  | [], _ => none
  | (k, d) :: l, i => if k = i then some d else find l i

/-- The answer of `Add`: more parts must come, the config, or an error. -/
inductive Out where
  | more
  | done (config : Bytes)
  | fail

/-- Steps 1 and 2 of `Add`: the chunk number, the total of chunk 0, and the
data. A refusal, another frame and a short frame give nothing. -/
def parse : Bytes → Option (Nat × Option Nat × Bytes)
  | s :: op :: lo :: hi :: rest =>
    if (s = 0x00 ∨ s = 0x80) ∧ op = 0x40 then
      if le16 lo hi = 0 then
        match rest with
        | tlo :: thi :: data => some (0, some (le16 tlo thi), data)
        | _ => none
      else some (le16 lo hi, none, rest)
    else none
  | _ => none

/-- `keep`: store a new chunk, drop an exact repeat, refuse all else. -/
def keep (r : Reader) (chunk total : Nat) (data : Bytes) : Option Reader :=
  match find r.chunks chunk with
  | some old => if old = data ∧ total = r.total then some r else none
  | none => if r.chunks.length ≥ 256 then none else some ⟨total, (chunk, data) :: r.chunks⟩

/-- The chunks from number `i` on, up to the first gap. -/
def run (l : List (Nat × Bytes)) : Nat → Nat → List Bytes
  | 0, _ => []
  | fuel + 1, i =>
    match find l i with
    | none => []
    | some d => d :: run l fuel (i + 1)

/-- `ConfigReader.Add`. A chunk number has 16 bits, so 65536 rounds of the loop
in step 4 are always enough. -/
def add (r : Reader) (frame : Bytes) : Reader × Out :=
  match parse frame with
  | none => (r, .fail)
  | some (chunk, head, data) =>
    -- Step 3: keep the chunk by number.
    match keep r chunk (head.getD r.total) data with
    | none => (r, .fail)
    | some r =>
      if find r.chunks 0 = none then (r, .more) else
      -- Step 4: count the bytes with no gap.
      let parts := run r.chunks 65536 0
      let n := (parts.map List.length).sum
      if n > r.total then (r, .fail)
      else if n < r.total then (r, .more)
      -- Step 5: join the chunks.
      else (r, .done parts.flatten)

/-- The loop of `readConfigOnce`: it stops at the config or at an error. With no
more frames, the read ends at its time limit. -/
def read (r : Reader) : List Bytes → Option Bytes
  | [] => none
  | f :: fs =>
    match add r f with
    | (r, .more) => read r fs
    | (_, .done b) => some b
    | (_, .fail) => none

/-- Two bytes, little-endian. -/
def u16 (n : Nat) : Bytes := [UInt8.ofNat n, UInt8.ofNat (n / 256)]

/-- The frame that the display sends for part `i`. -/
def frame (total i : Nat) (part : Bytes) : Bytes :=
  0x00 :: 0x40 :: (u16 i ++ (if i = 0 then u16 total else []) ++ part)

/-- Each frame that names a part of the config carries this part, and a first
frame carries the length of the config. All other frames are free. -/
def Honest (parts : List Bytes) (f : Bytes) : Prop :=
  ∀ i head data, parse f = some (i, head, data) → i < parts.length →
    parts[i]? = some data ∧ (i = 0 → head = some parts.flatten.length)

/-- What the reader knows is true. -/
structure Good (parts : List Bytes) (r : Reader) : Prop where
  data : ∀ i d, find r.chunks i = some d → i < parts.length → parts[i]? = some d
  total : find r.chunks 0 ≠ none → r.total = parts.flatten.length

theorem parse_head {f : Bytes} {i : Nat} {head : Option Nat} {data : Bytes}
    (h : parse f = some (i, head, data)) : i ≠ 0 → head = none := by
  unfold parse at h
  split at h
  · split at h
    · split at h
      · split at h
        · simp at h; omega
        · simp at h
      · simp at h; intro _; exact h.2.1.symm
    · simp at h
  · simp at h

theorem keep_good {parts : List Bytes} {r r' : Reader} {i : Nat} {head : Option Nat} {data : Bytes}
    (pos : 0 < parts.length) (g : Good parts r)
    (honest : i < parts.length → parts[i]? = some data ∧ (i = 0 → head = some parts.flatten.length))
    (nohead : i ≠ 0 → head = none) (h : keep r i (head.getD r.total) data = some r') : Good parts r' := by
  unfold keep at h
  split at h
  · split at h
    · simp at h; subst h; exact g
    · simp at h
  · rename_i new
    split at h
    · simp at h
    · simp at h
      subst h
      constructor
      · intro j d hj lt
        simp only [find] at hj
        split at hj
        · rename_i e; subst e
          simp at hj; subst hj
          exact (honest lt).1
        · exact g.data j d hj lt
      · intro h0
        by_cases e : i = 0
        · simp [(honest (by omega)).2 e]
        · simp only [find, ite_eq_right e] at h0
          simp [nohead e, g.total h0]

/-- The chunks with no gap are a start of the config, or the whole config and
then extra parts. -/
theorem run_start {parts : List Bytes} {l : List (Nat × Bytes)}
    (h : ∀ i d, find l i = some d → i < parts.length → parts[i]? = some d) :
    ∀ fuel i, ∃ t, (run l fuel i).flatten ++ t = (parts.drop i).flatten ∨
      (parts.drop i).flatten ++ t = (run l fuel i).flatten := by
  intro fuel
  induction fuel with
  | zero => intro i; exact ⟨_, .inl rfl⟩
  | succ fuel ih =>
    intro i
    unfold run
    split
    · exact ⟨_, .inl rfl⟩
    · rename_i d hd
      by_cases lt : i < parts.length
      · have e := h i d hd lt
        have cut : parts.drop i = d :: parts.drop (i + 1) := by
          rw [List.drop_eq_getElem_cons lt]
          rw [List.getElem?_eq_getElem lt] at e
          simp at e; rw [e]
        obtain ⟨t, ht⟩ := ih (i + 1)
        refine ⟨t, ?_⟩
        rw [cut]
        simp only [List.flatten_cons, List.append_assoc]
        rcases ht with ht | ht
        · left; rw [ht]
        · right; rw [ht]
      · rw [List.drop_eq_nil_of_le (by omega)]
        exact ⟨_, .inr rfl⟩

theorem done_is_config {parts : List Bytes} {l : List (Nat × Bytes)} {fuel : Nat}
    (h : ∀ i d, find l i = some d → i < parts.length → parts[i]? = some d)
    (n : ((run l fuel 0).map List.length).sum = parts.flatten.length) :
    (run l fuel 0).flatten = parts.flatten := by
  rw [← List.length_flatten] at n
  obtain ⟨t, ht⟩ := run_start h fuel 0
  rw [List.drop_zero] at ht
  have z : t = [] := by
    apply List.eq_nil_of_length_eq_zero
    rcases ht with ht | ht <;> have := congrArg List.length ht <;> rw [List.length_append] at this <;> omega
  subst z
  rcases ht with ht | ht
  · simpa using ht
  · simpa using ht.symm

/-- **The config or nothing.** Take a config in any cut. Frames come in any
order, with repeats, losses, extra parts and frames of other kinds. When the
read ends with a config, it is the config of the display, byte for byte. -/
theorem config_or_nothing {parts : List Bytes} (pos : 0 < parts.length) {fs : List Bytes}
    (honest : ∀ f ∈ fs, Honest parts f) {b : Bytes} (h : read {} fs = some b) : b = parts.flatten := by
  suffices ∀ (fs : List Bytes) (r : Reader), Good parts r → (∀ f ∈ fs, Honest parts f) →
      read r fs = some b → b = parts.flatten from
    this fs {} ⟨by simp [find], by simp [find]⟩ honest h
  intro fs
  induction fs with
  | nil => intro r _ _ h; simp [read] at h
  | cons f fs ih =>
    intro r g honest h
    unfold read add at h
    cases hp : parse f with
    | none => simp [hp] at h
    | some x =>
      obtain ⟨i, head, data⟩ := x
      simp only [hp] at h
      cases hk : keep r i (head.getD r.total) data with
      | none => simp [hk] at h
      | some r' =>
        have g' := keep_good pos g (honest f List.mem_cons_self i head data hp) (parse_head hp) hk
        have next := ih r' g' (fun f hf => honest f (List.mem_cons_of_mem _ hf))
        simp only [hk] at h
        by_cases h0 : find r'.chunks 0 = none
        · simp only [h0, ite_true] at h
          exact next h
        · simp only [ite_eq_right h0] at h
          split at h
          · rename_i heq
            split at heq
            · simp at heq
            · split at heq
              · simp at heq; subst heq; exact next h
              · simp at heq
          · rename_i heq
            split at heq
            · simp at heq
            · split at heq
              · simp at heq
              · simp only [Prod.mk.injEq, Out.done.injEq] at heq
                simp at h
                rw [← h, ← heq.2]
                exact done_is_config g'.data (by have := g'.total h0; omega)
          · simp at h

theorem le16_u16 {n : Nat} (h : n < 65536) : le16 (UInt8.ofNat n) (UInt8.ofNat (n / 256)) = n := by
  simp [le16, UInt8.toNat_ofNat']; omega

theorem parse_frame {total i : Nat} {p : Bytes} (hi : i < 65536) (ht : total < 65536) :
    parse (frame total i p) = some (i, if i = 0 then some total else none, p) := by
  by_cases h : i = 0
  · subst h
    have := le16_u16 ht
    simp only [le16] at this
    simp [frame, u16, parse, le16]
    simpa using this
  · have := le16_u16 hi
    simp [frame, u16, parse, this, h]

/-- The reader holds only true parts, each once. -/
structure Exact (parts : List Bytes) (r : Reader) : Prop where
  good : Good parts r
  known : ∀ k ∈ r.chunks.map Prod.fst, k < parts.length
  once : (r.chunks.map Prod.fst).Nodup

theorem find_none {l : List (Nat × Bytes)} {i : Nat} : find l i = none ↔ i ∉ l.map Prod.fst := by
  induction l with
  | nil => simp [find]
  | cons x l ih =>
    obtain ⟨k, d⟩ := x
    simp only [find, List.map_cons, List.mem_cons, not_or]
    split
    · rename_i e; simp [e]
    · rename_i e; rw [ih]; exact ⟨fun h => ⟨fun h' => e h'.symm, h⟩, fun h => h.2⟩

/-- A list of different numbers below `n` has at most `n` numbers. -/
theorem nodup_length : ∀ (n : Nat) (l : List Nat), l.Nodup → (∀ x ∈ l, x < n) → l.length ≤ n := by
  intro n
  induction n with
  | zero =>
    intro l _ h
    cases l with
    | nil => simp
    | cons x _ => exact absurd (h x List.mem_cons_self) (by omega)
  | succ n ih =>
    intro l nd h
    have small := ih (l.erase n) (nd.erase n) (fun x hx => by
      have ⟨ne, hx⟩ := (nd.mem_erase_iff).mp hx
      have := h x hx; omega)
    rw [List.length_erase] at small
    split at small <;> omega

theorem keep_exact {parts : List Bytes} {r : Reader} {i : Nat} {p : Bytes} (few : parts.length ≤ 256)
    (x : Exact parts r) (hi : parts[i]? = some p) :
    ∃ r', keep r i ((if i = 0 then some parts.flatten.length else none).getD r.total) p = some r' ∧
      Exact parts r' ∧ find r'.chunks i ≠ none ∧ ∀ j, find r.chunks j ≠ none → find r'.chunks j ≠ none := by
  have lt : i < parts.length := (List.getElem?_eq_some_iff.mp hi).1
  have good : ∀ r', keep r i ((if i = 0 then some parts.flatten.length else none).getD r.total) p = some r' →
      Good parts r' := fun r' h =>
    keep_good (by omega) x.good (fun _ => ⟨hi, fun e => by simp [e]⟩) (fun e => by simp [e]) h
  cases hf : find r.chunks i with
  | some old =>
    have e : old = p := by have := x.good.data i old hf lt; rw [hi] at this; exact (Option.some.inj this).symm
    refine ⟨r, ?_, x, by simp [hf], fun _ h => h⟩
    unfold keep
    simp only [hf]
    rw [ite_eq_left]
    refine ⟨e, ?_⟩
    split
    · rename_i z; subst z; simp [x.good.total (by simp [hf])]
    · simp
  | none =>
    have new := find_none.mp hf
    have size : (r.chunks.map Prod.fst).length + 1 ≤ parts.length :=
      nodup_length parts.length (i :: r.chunks.map Prod.fst) (List.nodup_cons.mpr ⟨new, x.once⟩)
        (fun y hy => by rcases List.mem_cons.mp hy with h | h
                        · omega
                        · exact x.known y h)
    rw [List.length_map] at size
    have hk : keep r i ((if i = 0 then some parts.flatten.length else none).getD r.total) p =
        some ⟨(if i = 0 then some parts.flatten.length else none).getD r.total, (i, p) :: r.chunks⟩ := by
      unfold keep
      simp only [hf]
      rw [ite_eq_right (by omega)]
    refine ⟨_, hk, ⟨good _ hk, ?_, ?_⟩, by simp [find], ?_⟩
    · intro k h
      rcases List.mem_cons.mp h with h | h
      · simp at h; omega
      · exact x.known k h
    · exact List.nodup_cons.mpr ⟨new, x.once⟩
    · intro j hj
      simp only [find]
      split
      · simp
      · exact hj

theorem run_all {parts : List Bytes} {r : Reader} (x : Exact parts r)
    (all : ∀ i, i < parts.length → find r.chunks i ≠ none) :
    ∀ fuel i, parts.length ≤ fuel + i → run r.chunks fuel i = parts.drop i := by
  intro fuel
  induction fuel with
  | zero => intro i h; rw [List.drop_eq_nil_of_le (by omega)]; rfl
  | succ fuel ih =>
    intro i h
    unfold run
    split
    · rename_i hf
      rcases Nat.lt_or_ge i parts.length with lt | ge
      · exact absurd hf (all i lt)
      · rw [List.drop_eq_nil_of_le ge]
    · rename_i d hd
      have lt : i < parts.length := by
        rcases Nat.lt_or_ge i parts.length with lt | ge
        · exact lt
        · have := find_none.mpr (fun m => absurd (x.known i m) (by omega))
          rw [hd] at this; simp at this
      have e := x.good.data i d hd lt
      rw [List.getElem?_eq_getElem lt] at e
      rw [ih (i + 1) (by omega), List.drop_eq_getElem_cons lt, Option.some.inj e]

theorem run_short {parts : List Bytes} {r : Reader} (x : Exact parts r) :
    ∀ fuel i, (run r.chunks fuel i).flatten.length ≤ (parts.drop i).flatten.length := by
  intro fuel
  induction fuel with
  | zero => intro i; simp [run]
  | succ fuel ih =>
    intro i
    unfold run
    split
    · simp
    · rename_i d hd
      have lt : i < parts.length := by
        rcases Nat.lt_or_ge i parts.length with lt | ge
        · exact lt
        · have := find_none.mpr (fun m => absurd (x.known i m) (by omega))
          rw [hd] at this; simp at this
      have e := x.good.data i d hd lt
      rw [List.getElem?_eq_getElem lt] at e
      have := ih (i + 1)
      rw [List.drop_eq_getElem_cons lt, Option.some.inj e]
      simp only [List.flatten_cons, List.length_append]
      omega

/-- **All parts give the config.** Take a config of less than 65536 bytes in at
most 256 parts. When each part arrives at least once, in any order and with any
count of repeats, the read ends with the config and gives no error. -/
theorem all_parts_give_config {parts : List Bytes} (pos : 0 < parts.length) (few : parts.length ≤ 256)
    (small : parts.flatten.length < 65536) {fs : List Bytes}
    (true_ : ∀ f ∈ fs, ∃ i p, parts[i]? = some p ∧ f = frame parts.flatten.length i p)
    (all : ∀ i p, parts[i]? = some p → frame parts.flatten.length i p ∈ fs) :
    read {} fs = some parts.flatten := by
  suffices ∀ (fs : List Bytes) (r : Reader), Exact parts r →
      (∀ f ∈ fs, ∃ i p, parts[i]? = some p ∧ f = frame parts.flatten.length i p) →
      (∀ i p, parts[i]? = some p → find r.chunks i ≠ none ∨ frame parts.flatten.length i p ∈ fs) →
      (∃ i, i < parts.length ∧ find r.chunks i = none) → read r fs = some parts.flatten from
    this fs {} ⟨⟨by simp [find], by simp [find]⟩, by simp, by simp⟩ true_ (fun i p h => .inr (all i p h))
      ⟨0, pos, rfl⟩
  intro fs
  induction fs with
  | nil =>
    intro r _ _ hall ⟨i, lt, hn⟩
    rcases hall i _ (List.getElem?_eq_getElem lt) with h | h
    · exact absurd hn h
    · simp at h
  | cons f fs ih =>
    intro r x htrue hall _
    obtain ⟨i, p, hi, hf⟩ := htrue f List.mem_cons_self
    have lt : i < parts.length := (List.getElem?_eq_some_iff.mp hi).1
    obtain ⟨r', hk, x', hin, grow⟩ := keep_exact few x hi
    have next : (∃ j, j < parts.length ∧ find r'.chunks j = none) → read r' fs = some parts.flatten :=
      ih r' x' (fun f h => htrue f (List.mem_cons_of_mem _ h)) (fun j q hj => by
        rcases hall j q hj with h | h
        · exact .inl (grow j h)
        · rcases List.mem_cons.mp h with h | h
          · left
            rw [hf] at h
            have a := parse_frame (p := q) (i := j) (by have := (List.getElem?_eq_some_iff.mp hj).1; omega) small
            rw [h, parse_frame (by omega) small] at a
            simp at a
            rw [← a.1]; exact hin
          · exact .inr h)
    have step : add r f = if find r'.chunks 0 = none then (r', .more) else
        if ((run r'.chunks 65536 0).map List.length).sum > r'.total then (r', .fail)
        else if ((run r'.chunks 65536 0).map List.length).sum < r'.total then (r', .more)
        else (r', .done (run r'.chunks 65536 0).flatten) := by
      unfold add
      rw [hf, parse_frame (by omega) small]
      simp only [hk]
    unfold read
    rw [step]
    by_cases h0 : find r'.chunks 0 = none
    · rw [ite_eq_left h0]; exact next ⟨0, pos, h0⟩
    · have ht := x'.good.total h0
      have le := run_short x' 65536 0
      rw [List.drop_zero, List.length_flatten] at le
      rw [ite_eq_right h0, ite_eq_right (by omega)]
      by_cases less : ((run r'.chunks 65536 0).map List.length).sum < r'.total
      · rw [ite_eq_left less]
        apply next
        apply Classical.byContradiction
        intro none_missing
        have e := run_all x' (fun j lt hn => none_missing ⟨j, lt, hn⟩) 65536 0 (by omega)
        rw [e, List.drop_zero, ← List.length_flatten] at less
        omega
      · rw [ite_eq_right less]
        simp only [Option.some.injEq]
        exact done_is_config x'.good.data (by omega)

/-- The loop of `handleReadConfig` after its first part: at most `n` bytes in
each part. `fuel` is the count of rounds. -/
def split (n : Nat) : Nat → Bytes → List Bytes
  | 0, _ => []
  | fuel + 1, b => if b = [] then [] else b.take n :: split n fuel (b.drop n)

/-- The parts of a config: 100 bytes in a frame, so 94 bytes of data in the
first part and 96 in each other part. -/
def cut (config : Bytes) : List Bytes := config.take 94 :: split 96 config.length (config.drop 94)

/-- The frames of `handleReadConfig`, in order. -/
def displayFrames (config : Bytes) : List Bytes :=
  (cut config).zipIdx.map fun (p, i) => frame config.length i p

theorem split_flatten {n : Nat} (hn : 0 < n) : ∀ fuel b, b.length ≤ fuel → (split n fuel b).flatten = b := by
  intro fuel
  induction fuel with
  | zero => intro b h; simp [split, List.eq_nil_of_length_eq_zero (Nat.le_zero.mp h)]
  | succ fuel ih =>
    intro b h
    unfold split
    split
    · rename_i e; simp [e]
    · rename_i e
      have : 0 < b.length := List.length_pos_iff.mpr e
      rw [List.flatten_cons, ih _ (by rw [List.length_drop]; omega), List.take_append_drop]

theorem split_length : ∀ fuel b, (split 96 fuel b).length * 96 < b.length + 96 := by
  intro fuel
  induction fuel with
  | zero => intro b; simp [split]
  | succ fuel ih =>
    intro b
    unfold split
    split
    · simp
    · rename_i e
      have : 0 < b.length := List.length_pos_iff.mpr e
      have := ih (b.drop 96)
      rw [List.length_drop] at this
      rw [List.length_cons]
      omega

/-- **The claim is not empty.** For each config that the display can hold (1 to
4096 bytes), its frames in any order and with any repeats give the config. -/
theorem display_config_arrives (config : Bytes) (size : 0 < config.length ∧ config.length ≤ 4096) {fs : List Bytes}
    (same : ∀ f, f ∈ fs ↔ f ∈ displayFrames config) : read {} fs = some config := by
  have whole : (cut config).flatten = config := by
    unfold cut
    rw [List.flatten_cons, split_flatten (by decide) _ _ (by rw [List.length_drop]; omega), List.take_append_drop]
  have few : (cut config).length ≤ 256 := by
    have := split_length config.length (config.drop 94)
    unfold cut
    rw [List.length_cons]
    rw [List.length_drop] at this
    omega
  have member : ∀ f, f ∈ fs ↔ ∃ i p, (cut config)[i]? = some p ∧ f = frame (cut config).flatten.length i p := by
    intro f
    rw [same, whole]
    unfold displayFrames
    rw [List.mem_map]
    constructor
    · rintro ⟨⟨p, i⟩, h, e⟩
      exact ⟨i, p, List.mem_zipIdx_iff_getElem?.mp h, e.symm⟩
    · rintro ⟨i, p, h, e⟩
      exact ⟨(p, i), List.mem_zipIdx_iff_getElem?.mpr h, e.symm⟩
  have := all_parts_give_config (parts := cut config) (by simp [cut]) few (by rw [whole]; omega)
    (fun f h => (member f).mp h) (fun i p h => (member _).mpr ⟨i, p, h, rfl⟩)
  rw [whole] at this
  exact this

/-- The next pseudo-random number. -/
def rnd (x : Nat) : Nat := (x * 1103515245 + 12345) % 2147483648

def hex (b : Bytes) : String :=
  if b = [] then "-" else
  let digits := "0123456789abcdef".toList
  String.ofList (b.flatMap fun x => [digits[x.toNat / 16]!, digits[x.toNat % 16]!])

/-- A row: the count of calls of `Add`, the total, the end, and the frames. -/
def row (fs : List Bytes) : String := Id.run do
  let mut r : Reader := {}
  let mut n := 0
  let mut last := "more"
  for f in fs do
    if last = "more" then
      let (r', o) := add r f
      r := r'
      n := n + 1
      last := match o with
        | .more => "more"
        | .done b => hex b
        | .fail => "fail"
  return s!"{n} {r.total} {last} : {" ".intercalate (fs.map hex)}"

/-- A config of 1 to 6 parts that arrives in a random order. `kind` chooses what
else happens: repeats, a loss, extra parts, other data or a wrong total. -/
def delivery (kind seed : Nat) : List Bytes := Id.run do
  let mut x := rnd seed
  let mut parts : List Bytes := []
  for _ in List.range (1 + x / 16 % 6) do
    let mut p : Bytes := []
    x := rnd x
    for _ in List.range (x / 16 % 5) do
      x := rnd x
      p := UInt8.ofNat (x / 16) :: p
    parts := parts ++ [p]
  x := rnd x
  let n := parts.length
  let size := parts.flatten.length
  let total := if kind = 7 then [size + 1, size - 1, size + 256, 0][x / 16 % 4]! else size
  let mut left := List.range n
  let mut out : List Bytes := []
  while left ≠ [] do
    x := rnd x
    let i := left[x / 16 % left.length]!
    left := left.erase i
    if kind = 3 && left = [] then break
    out := out ++ [frame total i parts[i]!]
    x := rnd x
    if x / 16 % 2 = 0 then
      x := rnd x
      let j := x / 16 % n
      x := rnd x
      let extra := (List.range (x / 16 % 3)).map UInt8.ofNat
      if kind = 1 || kind = 2 then out := out ++ [frame total j parts[j]!]
      if kind = 4 then out := out ++ [frame total (n + j) extra]
      if kind = 5 then out := out ++ [frame total (j + 256 * (1 + x / 64 % 255)) extra]
      if kind = 6 then out := out ++ [frame total j (parts[j]! ++ extra)]
  return if seed % 5 = 0 then out.map fun f => 0x80 :: f.drop 1 else out

/-- Rows for `TestConfigReaderMatchesLean`. -/
def rows : List String :=
  let config (n : Nat) : Bytes := (List.range n).map fun i => UInt8.ofNat (7 * i + 3)
  let each (n : Nat) := (List.range n).map fun i => frame n i [UInt8.ofNat i]
  let first := frame 3 0 [1, 2]
  let single : List Bytes := [[], [0x00], [0x00, 0x40], [0x00, 0x40, 1], [0x00, 0x40, 1, 0], [0x00, 0x40, 1, 0, 9],
    [0x00, 0x40, 0, 0], [0x00, 0x40, 0, 0, 3], [0x00, 0x40, 0, 0, 3, 0], [0x00, 0x40, 0, 1, 9], [0xFF, 0x40],
    [0xFF, 0x40, 0, 0], [0x01, 0x40, 1, 0, 9], [0x80, 0x40, 1, 0, 9], [0x00, 0x41, 1, 0, 9], [0x80, 0xC0, 1, 0, 9]]
  (List.range 400).map (fun k => row (delivery (k % 8) (20261228 + k))) ++
  single.map (fun f => row [f]) ++ single.map (fun f => row [first, f]) ++ [row [frame 0 0 []]] ++
  [1, 93, 94, 95, 96, 97, 189, 190, 191, 192, 286, 287, 300].map (fun n => row (displayFrames (config n)).reverse) ++
  [row (each 256).reverse, row (each 257).reverse]

end ConfigRead

#print axioms ConfigRead.config_or_nothing
#print axioms ConfigRead.all_parts_give_config
#print axioms ConfigRead.display_config_arrives

def main : IO Unit := ConfigRead.rows.forM IO.println
