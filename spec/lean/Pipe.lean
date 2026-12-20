/-!
PIPE_WRITE (0x0081): a chunk that the client marks as done is on the display.

`spec/tla/Pipe.tla` checks this for 9 chunks, 8 numbers and a window of 3.
This file proves it for the real sizes: 256 numbers, a mask of 32 bits, a
window of at most 32, and any count of chunks.

Client: `pipeSender` in upload.go and `AckedIndexes` in protocol/protocol.go.
Display: `handlePipeWriteData`, `pipeChunkReceived` and `pipeUpdateHighestSeen`
in Firmware src/display_service.cpp.

Assumption: data frames and ACKs can get lost, but they keep their order.
The fields `lo`, `top`, `e`, `H` and `held` of a frame or an ACK are notes for
the proof. The other side never reads them.
-/

namespace Pipe

/-- The chunk that the 8-bit number `h8` names, near the window base. -/
def place (h8 base : Nat) : Int :=
  let d : Int := ((h8 : Int) - ((base % 256 : Nat) : Int) + 256) % 256
  (base : Int) + (if d > 128 then d - 256 else d)

/-- `AckedIndexes` of the Go client: the chunks that an ACK names, in order. -/
def ackedIndexes (h8 : Nat) (mask : Nat → Bool) (base : Nat) : List Nat :=
  let h := place h8 base
  let below := (List.range 32).filterMap fun i =>
    if mask i && decide (h - 1 - i ≥ 0) then some (h - 1 - i).toNat else none
  if h ≥ 0 then h.toNat :: below else below

structure Frame where
  i : Nat
  lo : Nat
  top : Nat

structure Ack where
  h8 : Nat
  mask : Nat → Bool
  e : Nat
  H : Nat
  held : Nat → Prop

structure St where
  base : Nat
  next : Nat
  acked : Nat → Prop
  wire : List Frame
  acks : List Ack
  e : Nat
  q : Nat → Prop
  got : Prop
  H : Nat
  cell : Nat → Nat

/-- The display holds position `p`: in the stream, or in the reorder queue. -/
def St.held (s : St) (p : Nat) : Prop := p < s.e ∨ s.q p

def start : St :=
  { base := 0, next := 0, acked := fun _ => False, wire := [], acks := [],
    e := 0, q := fun _ => False, got := False, H := 0, cell := fun _ => 0 }

/-- The distance from the expected chunk, as the display computes it. -/
def fwd (i e : Nat) : Nat := (i % 256 + 256 - e % 256) % 256

/-- The highest chunk seen: forward by at most 32, else no change. -/
def newHigh (got : Prop) [Decidable got] (H i : Nat) : Nat :=
  if got then (if fwd i H ≠ 0 ∧ fwd i H ≤ 32 then H + fwd i H else H) else i

/-- `pipeChunkReceived` for the 8-bit number `c`. -/
def received (s : St) (c : Nat) : Prop :=
  (s.e % 256 + 511 - c) % 256 < min s.e 32 ∨ ∃ p, s.q p ∧ p % 256 = c

inductive Step (W : Nat) : St → St → Prop
  /-- Send a new chunk, or send one again that is not below the base. -/
  | send (s : St) (i n : Nat) (h1 : s.base ≤ i) (h2 : i < n) (h3 : s.next ≤ n)
      (h4 : n ≤ s.next + 1) (h5 : n ≤ s.base + W) :
      Step W s { s with next := n, wire := s.wire ++ [⟨i, s.base, n⟩] }
  | loseFrame (s : St) (f : Frame) (r : List Frame) (h : s.wire = f :: r) :
      Step W s { s with wire := r }
  | loseAck (s : St) (a : Ack) (r : List Ack) (h : s.acks = a :: r) :
      Step W s { s with acks := r }
  /-- The expected chunk: take it, and all that wait directly behind it. -/
  | inOrder (s : St) (f : Frame) (r : List Frame) (e' H' : Nat) (h : s.wire = f :: r)
      (h0 : fwd f.i s.e = 0) (h1 : s.e < e') (h2 : ∀ p, s.e < p → p < e' → s.q p) (h3 : ¬ s.q e')
      (hH : (s.got ∧ H' = newHigh True s.H f.i) ∨ (¬ s.got ∧ H' = newHigh False s.H f.i)) :
      Step W s { s with wire := r, e := e', q := fun p => s.q p ∧ e' < p, got := True, H := H',
                        cell := fun p => if p = s.e then f.i else s.cell p }
  /-- A chunk ahead of the expected one waits in the queue. -/
  | ahead (s : St) (f : Frame) (r : List Frame) (H' : Nat) (h : s.wire = f :: r)
      (h0 : fwd f.i s.e ≠ 0) (h1 : fwd f.i s.e < W)
      (hH : (s.got ∧ H' = newHigh True s.H f.i) ∨ (¬ s.got ∧ H' = newHigh False s.H f.i)) :
      Step W s { s with wire := r, q := fun p => s.q p ∨ p = s.e + fwd f.i s.e, got := True, H := H',
                        cell := fun p => if p = s.e + fwd f.i s.e then f.i else s.cell p }
  /-- Any other chunk is old: the display drops it. -/
  | old (s : St) (f : Frame) (r : List Frame) (h : s.wire = f :: r) (h1 : W ≤ fwd f.i s.e) :
      Step W s { s with wire := r }
  /-- The display sends an ACK at any time after its first chunk. -/
  | ack (s : St) (mask : Nat → Bool) (h : s.got)
      (hm : ∀ i, i < 32 → (mask i = true ↔ received s ((s.H % 256 + 255 - i) % 256))) :
      Step W s { s with acks := s.acks ++ [⟨s.H % 256, mask, s.e, s.H, s.held⟩] }
  /-- The client takes the oldest ACK and moves its base over done chunks. -/
  | takeAck (s : St) (a : Ack) (r : List Ack) (b : Nat) (h : s.acks = a :: r) (h1 : s.base ≤ b)
      (h2 : ∀ p, p < b → s.acked p ∨ (p ∈ ackedIndexes a.h8 a.mask s.base ∧ p < s.next)) :
      Step W s { s with acks := r, base := b,
                        acked := fun p => s.acked p ∨ (p ∈ ackedIndexes a.h8 a.mask s.base ∧ p < s.next) }

inductive Reachable (W : Nat) : St → Prop
  | start : Reachable W start
  | step {s t : St} : Reachable W s → Step W s t → Reachable W t

theorem place_exact (H base : Nat) (h1 : base ≤ H + 1) (h2 : H < base + 32) :
    place (H % 256) base = H := by
  unfold place
  simp only
  split <;> omega

theorem mem_ackedIndexes {h8 base p : Nat} {mask : Nat → Bool} (h : p ∈ ackedIndexes h8 mask base) :
    (p : Int) = place h8 base ∨ ∃ i, i < 32 ∧ mask i = true ∧ (p : Int) = place h8 base - 1 - i := by
  unfold ackedIndexes at h
  simp only at h
  have low : p ∈ (List.range 32).filterMap (fun i =>
      if mask i && decide (place h8 base - 1 - i ≥ 0) then some (place h8 base - 1 - i).toNat else none) →
      ∃ i, i < 32 ∧ mask i = true ∧ (p : Int) = place h8 base - 1 - i := by
    intro hp
    obtain ⟨i, hi, hs⟩ := List.mem_filterMap.mp hp
    refine ⟨i, List.mem_range.mp hi, ?_⟩
    split at hs
    · rename_i hc
      simp only [Bool.and_eq_true, decide_eq_true_eq] at hc
      refine ⟨hc.1, ?_⟩
      have := Option.some.inj hs
      omega
    · exact absurd hs (by simp)
  split at h
  · rcases List.mem_cons.mp h with h | h
    · left; omega
    · right; exact low h
  · right; exact low h

/-- What a frame on its way to the display tells about it. -/
structure FrameOk (W : Nat) (s : St) (f : Frame) : Prop where
  lo_i : f.lo ≤ f.i
  i_top : f.i < f.top
  top_lo : f.top ≤ f.lo + W
  top_next : f.top ≤ s.next
  lo_base : f.lo ≤ s.base
  e_top : s.e ≤ f.top
  H_top : s.got → s.H < f.top

/-- What an ACK on its way to the client tells about the display. -/
structure AckOk (s : St) (a : Ack) : Prop where
  h8 : a.h8 = a.H % 256
  high : a.held a.H
  mask : ∀ i, i < 32 → a.mask i = true → ∀ p : Nat, (p : Int) = a.H - 1 - i → a.held p
  e_H : a.e ≤ a.H + 1
  H_next : a.H < s.next
  gap : ¬ a.held a.e
  acked : ∀ p, s.acked p → a.held p
  now : ∀ p, a.held p → s.held p

structure Inv (W : Nat) (s : St) : Prop where
  next_lo : s.base ≤ s.next
  next_hi : s.next ≤ s.base + W
  below : ∀ p, p < s.base → s.acked p
  frames : ∀ f ∈ s.wire, FrameOk W s f
  order : s.wire.Pairwise (fun f g => f.top ≤ g.top)
  e_next : s.e ≤ s.next
  quiet : ¬ s.got → s.e = 0 ∧ ∀ p, ¬ s.q p
  H_next : s.got → s.H < s.next
  H_held : s.got → s.held s.H
  H_e : s.got → s.H < s.e + W
  e_H : s.got → s.e ≤ s.H + 1
  q_lo : ∀ p, s.q p → s.e < p
  q_hi : ∀ p, s.q p → p ≤ s.H
  cells : ∀ p, s.held p → s.cell p = p
  acksOk : ∀ a ∈ s.acks, AckOk s a
  chain : s.acks.Pairwise (fun a b => ∀ p, a.held p → b.held p)
  done : ∀ p, s.acked p → s.held p

theorem Inv.base_e {W : Nat} {s : St} (v : Inv W s) : s.base ≤ s.e := by
  rcases Nat.lt_or_ge s.e s.base with h | h
  · rcases v.done _ (v.below _ h) with h' | h'
    · omega
    · have := v.q_lo _ h'; omega
  · exact h

theorem Inv.held_next {W : Nat} {s : St} (v : Inv W s) {p : Nat} (h : s.held p) : p < s.next := by
  rcases h with h | h
  · have := v.e_next; omega
  · by_cases g : s.got
    · have := v.q_hi _ h; have := v.H_next g; omega
    · exact absurd h ((v.quiet g).2 p)

theorem newHigh_true (H i : Nat) (h1 : i < H + 33) (h2 : H < i + 200) : newHigh True H i = max H i := by
  unfold newHigh fwd
  simp only [ite_true]
  split <;> omega

theorem high_eq {W : Nat} {s : St} (v : Inv W s) (hW : W ≤ 32) {i H' : Nat} (h1 : i < s.e + W) (h2 : s.e ≤ i + W)
    (hH : (s.got ∧ H' = newHigh True s.H i) ∨ (¬ s.got ∧ H' = newHigh False s.H i)) :
    (s.got ∧ H' = max s.H i) ∨ (¬ s.got ∧ H' = i) := by
  rcases hH with ⟨g, h⟩ | ⟨g, h⟩
  · left
    refine ⟨g, ?_⟩
    have a := v.e_H g
    have b := v.H_e g
    rw [h, newHigh_true] <;> omega
  · right
    exact ⟨g, by simpa [newHigh] using h⟩

theorem inv_start (W : Nat) : Inv W start := by
  constructor <;> simp [start, St.held]

theorem inv_step {W : Nat} (hW : W ≤ 32) {s t : St} (v : Inv W s) (h : Step W s t) : Inv W t := by
  cases h with
  | send i n h1 h2 h3 h4 h5 =>
    refine { v with
      next_lo := Nat.le_trans v.next_lo h3, next_hi := h5, e_next := Nat.le_trans v.e_next h3
      H_next := fun g => Nat.lt_of_lt_of_le (v.H_next g) h3
      frames := ?_, order := ?_
      acksOk := fun a ha => { v.acksOk a ha with H_next := Nat.lt_of_lt_of_le (v.acksOk a ha).H_next h3 } }
    · intro f hf
      rcases List.mem_append.mp hf with hf | hf
      · exact { v.frames f hf with top_next := Nat.le_trans (v.frames f hf).top_next h3 }
      · have : f = ⟨i, s.base, n⟩ := by simpa using hf
        subst this
        exact ⟨h1, h2, h5, Nat.le_refl _, Nat.le_refl _, Nat.le_trans v.e_next h3,
          fun g => Nat.lt_of_lt_of_le (v.H_next g) h3⟩
    · refine List.pairwise_append.mpr ⟨v.order, by simp, ?_⟩
      intro a ha b hb
      have : b = ⟨i, s.base, n⟩ := by simpa using hb
      subst this
      exact Nat.le_trans (v.frames a ha).top_next h3
  | loseFrame f r h =>
    have o := v.order
    rw [h] at o
    exact { v with
      frames := fun g hg => by
        have k := v.frames g (by rw [h]; exact List.mem_cons_of_mem _ hg)
        exact ⟨k.lo_i, k.i_top, k.top_lo, k.top_next, k.lo_base, k.e_top, k.H_top⟩
      acksOk := fun a ha => by
        have k := v.acksOk a ha
        exact ⟨k.h8, k.high, k.mask, k.e_H, k.H_next, k.gap, k.acked, k.now⟩
      order := (List.pairwise_cons.mp o).2 }
  | old f r h _ =>
    have o := v.order
    rw [h] at o
    exact { v with
      frames := fun g hg => by
        have k := v.frames g (by rw [h]; exact List.mem_cons_of_mem _ hg)
        exact ⟨k.lo_i, k.i_top, k.top_lo, k.top_next, k.lo_base, k.e_top, k.H_top⟩
      acksOk := fun a ha => by
        have k := v.acksOk a ha
        exact ⟨k.h8, k.high, k.mask, k.e_H, k.H_next, k.gap, k.acked, k.now⟩
      order := (List.pairwise_cons.mp o).2 }
  | loseAck a r h =>
    have c := v.chain
    rw [h] at c
    exact { v with
      frames := fun f hf => by
        have k := v.frames f hf
        exact ⟨k.lo_i, k.i_top, k.top_lo, k.top_next, k.lo_base, k.e_top, k.H_top⟩
      acksOk := fun b hb => by
        have k := v.acksOk b (by rw [h]; exact List.mem_cons_of_mem _ hb)
        exact ⟨k.h8, k.high, k.mask, k.e_H, k.H_next, k.gap, k.acked, k.now⟩
      chain := (List.pairwise_cons.mp c).2 }
  | inOrder f r e' H' h h0 h1 h2 h3 hH =>
    have F := v.frames f (by rw [h]; exact List.mem_cons_self)
    have be := v.base_e
    have o := v.order
    rw [h] at o
    have tops := (List.pairwise_cons.mp o).1
    obtain ⟨F1, F2, F3, F4, F5, F6, F7⟩ := F
    have fi : f.i = s.e := by unfold fwd at h0; omega
    have hi := high_eq v hW (by omega) (by omega) hH
    have top : H' < f.top := by
      rcases hi with ⟨g, hi⟩ | ⟨_, hi⟩
      · have := F7 g; omega
      · omega
    have eH : e' ≤ H' + 1 := by
      rcases Nat.lt_or_ge (s.e + 1) e' with hlt | hge
      · have q := h2 (e' - 1) (by omega) (by omega)
        rcases hi with ⟨g, hi⟩ | ⟨g, hi⟩
        · have := v.q_hi _ q; omega
        · exact absurd q ((v.quiet g).2 _)
      · rcases hi with ⟨_, hi⟩ | ⟨_, hi⟩ <;> omega
    have grow : ∀ p, s.held p → p < e' ∨ (s.q p ∧ e' < p) := by
      intro p hp
      rcases hp with hp | hp
      · left; omega
      · rcases Nat.lt_trichotomy p e' with c | c | c
        · exact Or.inl c
        · subst c; exact absurd hp h3
        · exact Or.inr ⟨hp, c⟩
    exact {
      next_lo := v.next_lo, next_hi := v.next_hi, below := v.below
      frames := fun g hg => by
        have k := v.frames g (by rw [h]; exact List.mem_cons_of_mem _ hg)
        have := tops g hg
        exact ⟨k.lo_i, k.i_top, k.top_lo, k.top_next, k.lo_base, by show e' ≤ g.top; omega, fun _ => by show H' < g.top; omega⟩
      order := (List.pairwise_cons.mp o).2
      e_next := by show e' ≤ s.next; omega
      quiet := fun g => absurd trivial g
      H_next := fun _ => by show H' < s.next; omega
      H_held := fun _ => by
        rcases hi with ⟨g, hi⟩ | ⟨_, hi⟩
        · rcases Nat.le_total s.H f.i with c | c
          · left; show H' < e'; omega
          · have : H' = s.H := by omega
            rw [this]; exact grow _ (v.H_held g)
        · left; show H' < e'; omega
      H_e := fun _ => by
        show H' < e' + W
        rcases hi with ⟨g, hi⟩ | ⟨_, hi⟩
        · have := v.H_e g; omega
        · omega
      e_H := fun _ => eH
      q_lo := fun p hp => hp.2
      q_hi := fun p hp => by
        show p ≤ H'
        rcases hi with ⟨_, hi⟩ | ⟨g, _⟩
        · have := v.q_hi _ hp.1; omega
        · exact absurd hp.1 ((v.quiet g).2 _)
      cells := fun p hp => by
        show (if p = s.e then f.i else s.cell p) = p
        split
        · omega
        · rename_i ne
          apply v.cells
          rcases hp with hp | hp
          · rcases Nat.lt_or_ge p s.e with c | c
            · exact Or.inl c
            · exact Or.inr (h2 p (by omega) hp)
          · exact Or.inr hp.1
      acksOk := fun a ha => by
        have k := v.acksOk a ha
        exact ⟨k.h8, k.high, k.mask, k.e_H, k.H_next, k.gap, k.acked, fun p hp => grow p (k.now p hp)⟩
      chain := v.chain
      done := fun p hp => grow p (v.done p hp) }
  | ahead f r H' h h0 h1 hH =>
    have F := v.frames f (by rw [h]; exact List.mem_cons_self)
    have be := v.base_e
    have o := v.order
    rw [h] at o
    have tops := (List.pairwise_cons.mp o).1
    obtain ⟨F1, F2, F3, F4, F5, F6, F7⟩ := F
    have pos : s.e + fwd f.i s.e = f.i ∧ s.e < f.i := by unfold fwd at h0 h1 ⊢; omega
    have hi := high_eq v hW (by omega) (by omega) hH
    have grow : ∀ p, s.held p → p < s.e ∨ (s.q p ∨ p = s.e + fwd f.i s.e) := by
      intro p hp
      rcases hp with hp | hp
      · exact Or.inl hp
      · exact Or.inr (Or.inl hp)
    exact {
      next_lo := v.next_lo, next_hi := v.next_hi, below := v.below
      frames := fun g hg => by
        have k := v.frames g (by rw [h]; exact List.mem_cons_of_mem _ hg)
        have := tops g hg
        refine ⟨k.lo_i, k.i_top, k.top_lo, k.top_next, k.lo_base, k.e_top, fun _ => ?_⟩
        show H' < g.top
        rcases hi with ⟨g', hi⟩ | ⟨_, hi⟩
        · have := F7 g'; omega
        · omega
      order := (List.pairwise_cons.mp o).2
      e_next := v.e_next
      quiet := fun g => absurd trivial g
      H_next := fun _ => by
        show H' < s.next
        rcases hi with ⟨g', hi⟩ | ⟨_, hi⟩
        · have := v.H_next g'; omega
        · omega
      H_held := fun _ => by
        rcases hi with ⟨g, hi⟩ | ⟨_, hi⟩
        · rcases Nat.le_total s.H f.i with c | c
          · right; right; show H' = _; omega
          · have : H' = s.H := by omega
            rw [this]; exact grow _ (v.H_held g)
        · right; right; show H' = _; omega
      H_e := fun _ => by
        show H' < s.e + W
        rcases hi with ⟨g, hi⟩ | ⟨_, hi⟩
        · have := v.H_e g; omega
        · omega
      e_H := fun _ => by
        show s.e ≤ H' + 1
        rcases hi with ⟨_, hi⟩ | ⟨_, hi⟩ <;> omega
      q_lo := fun p hp => by
        show s.e < p
        rcases hp with hp | hp
        · exact v.q_lo _ hp
        · omega
      q_hi := fun p hp => by
        show p ≤ H'
        rcases hp with hp | hp
        · rcases hi with ⟨_, hi⟩ | ⟨g, _⟩
          · have := v.q_hi _ hp; omega
          · exact absurd hp ((v.quiet g).2 _)
        · rcases hi with ⟨_, hi⟩ | ⟨_, hi⟩ <;> omega
      cells := fun p hp => by
        show (if p = s.e + fwd f.i s.e then f.i else s.cell p) = p
        split
        · omega
        · rename_i ne
          apply v.cells
          rcases hp with hp | hp | hp
          · exact Or.inl hp
          · exact Or.inr hp
          · exact absurd hp ne
      acksOk := fun a ha => by
        have k := v.acksOk a ha
        exact ⟨k.h8, k.high, k.mask, k.e_H, k.H_next, k.gap, k.acked, fun p hp => grow p (k.now p hp)⟩
      chain := v.chain
      done := fun p hp => grow p (v.done p hp) }
  | ack mask g hm =>
    have e1 := v.e_H g
    have e2 := v.H_e g
    have ok : AckOk s ⟨s.H % 256, mask, s.e, s.H, s.held⟩ := {
      h8 := rfl, high := v.H_held g, e_H := e1, H_next := v.H_next g
      gap := fun c => by
        rcases c with c | c
        · exact absurd c (Nat.lt_irrefl _)
        · exact absurd (v.q_lo _ c) (Nat.lt_irrefl _)
      acked := v.done, now := fun _ c => c
      mask := fun i hi m p hp => by
        rcases (hm i hi).mp m with c | ⟨p', c, d⟩
        · left
          have hp : (p : Int) = s.H - 1 - i := hp
          omega
        · right
          have := v.q_lo _ c
          have := v.q_hi _ c
          have hp : (p : Int) = s.H - 1 - i := hp
          have : p = p' := by omega
          rw [this]; exact c }
    exact { v with
      frames := fun f hf => by
        have k := v.frames f hf
        exact ⟨k.lo_i, k.i_top, k.top_lo, k.top_next, k.lo_base, k.e_top, k.H_top⟩
      acksOk := fun a ha => by
        rcases List.mem_append.mp ha with ha | ha
        · have k := v.acksOk a ha
          exact ⟨k.h8, k.high, k.mask, k.e_H, k.H_next, k.gap, k.acked, k.now⟩
        · have : a = ⟨s.H % 256, mask, s.e, s.H, s.held⟩ := by simpa using ha
          subst this
          exact ⟨ok.h8, ok.high, ok.mask, ok.e_H, ok.H_next, ok.gap, ok.acked, ok.now⟩
      chain := by
        refine List.pairwise_append.mpr ⟨v.chain, by simp, ?_⟩
        intro a ha b hb
        have : b = ⟨s.H % 256, mask, s.e, s.H, s.held⟩ := by simpa using hb
        subst this
        exact (v.acksOk a ha).now }
  | takeAck a r b h h1 h2 =>
    have A := v.acksOk a (by rw [h]; exact List.mem_cons_self)
    have c := v.chain
    rw [h] at c
    have later := (List.pairwise_cons.mp c).1
    have be : s.base ≤ a.e := by
      rcases Nat.lt_or_ge a.e s.base with x | x
      · exact absurd (A.acked _ (v.below _ x)) A.gap
      · exact x
    have pl : place a.h8 s.base = a.H := by
      rw [A.h8]
      have := A.e_H; have := A.H_next; have := v.next_hi
      exact place_exact _ _ (by omega) (by omega)
    have named : ∀ p, (s.acked p ∨ (p ∈ ackedIndexes a.h8 a.mask s.base ∧ p < s.next)) → a.held p := by
      intro p hp
      rcases hp with hp | ⟨hp, _⟩
      · exact A.acked p hp
      · rcases mem_ackedIndexes hp with x | ⟨i, hi, m, x⟩
        · rw [pl] at x
          have : p = a.H := by omega
          rw [this]; exact A.high
        · rw [pl] at x
          exact A.mask i hi m p x
    exact { v with
      next_lo := by
        show b ≤ s.next
        rcases Nat.lt_or_ge s.next b with x | x
        · exact absurd (v.held_next (A.now _ (named _ (h2 _ x)))) (Nat.lt_irrefl _)
        · exact x
      next_hi := by show s.next ≤ b + W; have := v.next_hi; omega
      below := h2
      frames := fun f hf => by
        have k := v.frames f hf
        exact ⟨k.lo_i, k.i_top, k.top_lo, k.top_next, Nat.le_trans k.lo_base h1, k.e_top, k.H_top⟩
      acksOk := fun d hd => by
        have k := v.acksOk d (by rw [h]; exact List.mem_cons_of_mem _ hd)
        exact ⟨k.h8, k.high, k.mask, k.e_H, k.H_next, k.gap, fun p hp => later d hd p (named p hp), k.now⟩
      chain := (List.pairwise_cons.mp c).2
      done := fun p hp => A.now p (named p hp) }

theorem inv_reachable {W : Nat} (hW : W ≤ 32) {s : St} (r : Reachable W s) : Inv W s := by
  induction r with
  | start => exact inv_start W
  | step _ h ih => exact inv_step hW ih h

/-- Each chunk that the client marks as done is on the display, at its own place. -/
theorem acked_is_held {W : Nat} (hW : W ≤ 32) {s : St} (r : Reachable W s) {i : Nat} (h : s.acked i) :
    s.held i ∧ s.cell i = i :=
  have v := inv_reachable hW r
  ⟨v.done i h, v.cells i (v.done i h)⟩

/-- When the base reaches the end of the image, the display has the whole image in order. -/
theorem done_means_all {W : Nat} (hW : W ≤ 32) {s : St} (r : Reachable W s) {k : Nat} (h : k ≤ s.base) :
    ∀ i, i < k → i < s.e ∧ s.cell i = i := by
  intro i hi
  have v := inv_reachable hW r
  have b := v.base_e
  exact ⟨by omega, v.cells i (Or.inl (by omega))⟩

/-- The claim is not empty: the client can reach base 1 with a window of 32. -/
theorem some_run : ∃ s, Reachable 32 s ∧ s.base = 1 := by
  have r0 := Reachable.start (W := 32)
  have r1 := r0.step (.send _ 0 1 (by decide) (by decide) (by decide) (by decide) (by decide))
  have r2 := r1.step (.inOrder _ ⟨0, 0, 1⟩ [] 1 0 rfl (by decide) (by decide)
    (fun p a b => by simp only [start] at a; omega) (fun h => h) (.inr ⟨fun h => h, rfl⟩))
  have r3 := r2.step (.ack _ (fun _ => false) trivial (fun i hi => by
    simp [received, start]; omega))
  exact ⟨_, r3.step (.takeAck _ _ [] 1 rfl (by decide)
    (fun p h => .inr ⟨by have : p = 0 := by omega
                         subst this; decide, h⟩)), rfl⟩

/-- Why the order matters: an ACK for chunk 100 that comes when the base is 300
names chunk 356, which the display may not have. -/
example : place (100 % 256) 300 = 356 := by decide

/-- Rows for `TestAckedIndexesMatchesLean`: number, mask, base, and the chunks. -/
def rows : List String := Id.run do
  let mut x := 20261220
  let mut out := []
  for k in List.range 400 do
    x := (x * 1103515245 + 12345) % 2147483648
    let h8 := x / 8 % 256
    x := (x * 1103515245 + 12345) % 2147483648
    let mask := if k % 4 = 0 then 4294967295 else x * 2 + k % 2
    x := (x * 1103515245 + 12345) % 2147483648
    let base := if k % 3 = 0 then x / 16 % 40 else x / 16 % 2000
    let got := ackedIndexes h8 (fun i => mask.testBit i) base
    out := s!"{h8} {mask} {base}: {" ".intercalate (got.map toString)}" :: out
  return out.reverse

end Pipe

#print axioms Pipe.acked_is_held
#print axioms Pipe.done_means_all
#print axioms Pipe.some_run

def main : IO Unit := Pipe.rows.forM IO.println
