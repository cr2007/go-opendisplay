/-!
Buzzer pitch: `HzToIndex` in payload/buzzer.go gives the nearest buzzer pitch
for each whole frequency in Hz.

Index k plays 55/4 * 2^(k/24) Hz (`indexHz` in cmd/opendisplay/buzz.go).
Two pitches are near when their ratio is near 1, so the distance from h Hz to
index k is h / f(k) or f(k) / h, whichever is at least 1.
All facts here are on 48th powers, so they hold in whole numbers:
h Hz becomes `X h = (4h)^48`, and index k becomes `P k = 55^48 * 4^k`.

`TestHzToIndexMatchesLean` reads the table that `main` prints: for each
index, the lowest whole Hz that maps to it.
-/

namespace Pitch

/-- 55^48: the pitch scale of the index table. -/
def C : Nat := 55 ^ 48

/-- The 48th power of index k, times 4^48. -/
def P (k : Nat) : Nat := C * 4 ^ k

/-- The 48th power of h Hz, times 4^48. -/
def X (h : Nat) : Nat := (4 * h) ^ 48

/-- The edge between index k and k + 1: the geometric mean of their pitches. -/
def edge (k : Nat) : Nat := C * 2 ^ (2 * k + 1)

theorem edge_sq (k : Nat) : P k * P (k + 1) = edge k * edge k := by
  unfold P edge
  have h4 : ∀ n, (4 : Nat) ^ n = 2 ^ (2 * n) := fun n => by
    rw [Nat.pow_mul]
  rw [h4, h4, show 2 * (k + 1) = (2 * k + 1) + 1 by omega,
      show 2 * k + 1 = 2 * k + 1 by rfl, Nat.pow_succ, Nat.pow_succ]
  grind

/-- Between two neighbour indexes, h is nearer to the lower one (x / P k is
less than P (k + 1) / x) exactly when x is below the edge. -/
theorem nearer_lower_iff (x k : Nat) :
    x * x < P k * P (k + 1) ↔ x < edge k := by
  rw [edge_sq]
  exact Nat.mul_self_lt_mul_self_iff

/-- An index further up is never nearer than the next one up. -/
theorem further_up (k j : Nat) (h : k + 1 ≤ j) : P (k + 1) ≤ P j :=
  Nat.mul_le_mul_left C (Nat.pow_le_pow_right (by decide) h)

/-- An index further down is never nearer than the next one down. -/
theorem further_down (k j : Nat) (h : j ≤ k) : P j ≤ P k :=
  Nat.mul_le_mul_left C (Nat.pow_le_pow_right (by decide) h)

theorem C_odd : C % 2 = 1 := by decide

theorem pow48_odd (a : Nat) (h : a % 2 = 1) : a ^ 48 % 2 = 1 := by
  rw [Nat.pow_mod, h]

/-- No 48th power equals C times a power of 2 whose exponent is not a multiple
of 48. -/
theorem no_power (m a : Nat) (hm : m % 48 ≠ 0) : a ^ 48 ≠ C * 2 ^ m := by
  induction a using Nat.strongRecOn generalizing m with
  | _ a ih =>
    intro heq
    have hC : 0 < C := by decide
    have m0 : 0 < m := by omega
    have hd := Nat.div_add_mod a 2
    rcases Nat.mod_two_eq_zero_or_one a with h0 | h1
    · -- Step 1: a = 2b. Take 2^48 out of both sides.
      have hab : a = 2 * (a / 2) := by omega
      rw [hab, Nat.mul_pow] at heq
      by_cases hlt : m < 48
      · -- Step 1.1: m < 48 leaves an even number equal to the odd C.
        have split : (2 : Nat) ^ 48 = 2 ^ m * 2 ^ (48 - m) := by
          rw [← Nat.pow_add]; congr 1; omega
        rw [split, Nat.mul_assoc, Nat.mul_comm C] at heq
        have := Nat.eq_of_mul_eq_mul_left (Nat.pow_pos (by decide)) heq
        have hev : (2 ^ (48 - m) * (a / 2) ^ 48) % 2 = 0 := by
          have : 48 - m = (48 - m - 1) + 1 := by omega
          rw [this, Nat.pow_succ, Nat.mul_comm (2 ^ (48 - m - 1)) 2, Nat.mul_assoc,
            Nat.mul_mod_right]
        rw [this, C_odd] at hev
        exact absurd hev (by decide)
      · -- Step 1.2: m ≥ 48. Cancel 2^48 and use the smaller a / 2.
        have split : (2 : Nat) ^ m = 2 ^ 48 * 2 ^ (m - 48) := by
          rw [← Nat.pow_add]; congr 1; omega
        rw [split, Nat.mul_left_comm] at heq
        have := Nat.eq_of_mul_eq_mul_left (by decide : 0 < 2 ^ 48) heq
        have hb : a / 2 < a := by
          rcases Nat.eq_zero_or_pos (a / 2) with z | z
          · rw [z, Nat.zero_pow (by decide)] at this
            exact absurd this (Nat.ne_of_lt (Nat.mul_pos hC (Nat.pow_pos (by decide))))
          · omega
        exact ih (a / 2) hb (m - 48) (by omega) this
    · -- Step 2: a is odd, so a^48 is odd, but C * 2^m is even.
      have hodd := pow48_odd a h1
      rw [heq] at hodd
      have : (C * 2 ^ m) % 2 = 0 := by
        have : m = (m - 1) + 1 := by omega
        rw [this, Nat.pow_succ, ← Nat.mul_assoc, Nat.mul_mod_left]
      omega

/-- No whole frequency sits on an edge, so "nearest" never has a tie and the
round-half-to-even rule of `HzToIndex` never decides. -/
theorem no_tie (h k : Nat) : X h ≠ edge k :=
  no_power (2 * k + 1) (4 * h) (by omega)

/-- The exact index of h Hz: the first k whose upper edge is above h, at most
256. -/
def exact (h : Nat) : Nat :=
  ((List.range 256).find? fun k => decide (X h < edge k)).getD 256

/-- `HzToIndex`: 0 for 0 Hz, else the exact index kept in 1 to 255. -/
def index (h : Nat) : Nat := if h = 0 then 0 else max 1 (min 255 (exact h))

/-- Rows for `TestHzToIndexMatchesLean`: index, then the lowest Hz with at least
that index. -/
def rows : List String := Id.run do
  let mut out := []
  let mut k := 1
  for h in List.range 30000 do
    while k ≤ 255 && index h ≥ k do
      out := s!"{k} {h}" :: out
      k := k + 1
  return out.reverse

end Pitch

#print axioms Pitch.nearer_lower_iff
#print axioms Pitch.no_tie
#print axioms Pitch.further_up

def main : IO Unit := Pitch.rows.forM IO.println
