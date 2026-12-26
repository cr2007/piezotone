/-!
# Integer facts of the piezotone output

A Lean 4 model of the integer parts of the Go code, with proofs. Core Lean only (no Mathlib).
Check: `lean docs/lean/Piezotone.lean`. It must give no output. `lean --run docs/lean/Piezotone.lean`
writes the test vectors of section 7.

Each definition has the name of its Go function and cites the Go file.
The model uses unbounded `Int`. Go uses 64-bit `int`, so the model ignores overflow.
-/

namespace Piezotone

/-! ## 1. Weighted median -/

/-- Models the current Go code.
A pitched note as the weighted median sees it: `(value, weight)`.
Go: `Pitch{Value, Weight}` in `internal/octaverule/octaverule.go`, after the loop that drops
the rests. -/
abbrev Item := Int × Int

/-- Models the current Go code.
One step of a stable insertion sort by value: `x` goes before the first element whose value
is not smaller. -/
def insertByValue (x : Item) : List Item → List Item
  | [] => [x]
  | y :: ys => if x.1 ≤ y.1 then x :: y :: ys else y :: insertByValue x ys

/-- Models the current Go code.
`slices.SortStableFunc(pitched, func(a, b) int { return a.Value - b.Value })`.
A stable sort has exactly one result, so this insertion sort gives the same list as the Go sort. -/
def sortStable : List Item → List Item
  | [] => []
  | x :: xs => insertByValue x (sortStable xs)

/-- Models the current Go code.
The sum of the weights of the items whose value satisfies `p`.
With `p = fun _ => true` it is `total` of `weightedMedian` (`total += p.Weight`). -/
def weightOf (p : Int → Bool) : List Item → Int
  | [] => 0
  | (v, w) :: rest => (if p v then w else 0) + weightOf p rest

/-- Models the current Go code.
`total` in `weightedMedian`. -/
def totalWeight (xs : List Item) : Int := weightOf (fun _ => true) xs

/-- Models the current Go code.
The loop of `weightedMedian` (`internal/octaverule/octaverule.go`):
`for _, p := range pitched { if acc += p.Weight; 2*acc >= total { return p.Value, true } }; return 0, false`.
`none` is `ok == false`. -/
def scan (total : Int) : Int → List Item → Option Int
  | _, [] => none
  | acc, (v, w) :: rest => if 2 * (acc + w) ≥ total then some v else scan total (acc + w) rest

/-- Models the current Go code.
`weightedMedian` in `internal/octaverule/octaverule.go`, from the list of pitched notes. -/
def weightedMedian (ps : List Item) : Option Int := scan (totalWeight ps) 0 (sortStable ps)

/-- Proof helper, not Go code.
The list is in order of value, from low to high. -/
def Sorted : List Item → Prop
  | [] => True
  | x :: xs => (∀ y ∈ xs, x.1 ≤ y.1) ∧ Sorted xs

theorem mem_insertByValue (x y : Item) (ys : List Item) :
    y ∈ insertByValue x ys ↔ y = x ∨ y ∈ ys := by
  induction ys with
  | nil => simp [insertByValue]
  | cons z zs ih =>
    simp only [insertByValue]
    split
    · simp
    · simp only [List.mem_cons, ih]
      constructor
      · rintro (h | h | h) <;> simp [h]
      · rintro (h | h | h) <;> simp [h]

theorem mem_sortStable (y : Item) (xs : List Item) : y ∈ sortStable xs ↔ y ∈ xs := by
  induction xs with
  | nil => simp [sortStable]
  | cons x xs ih => simp [sortStable, mem_insertByValue, ih]

theorem sorted_insertByValue (x : Item) (ys : List Item) (h : Sorted ys) :
    Sorted (insertByValue x ys) := by
  induction ys with
  | nil => simp [insertByValue, Sorted]
  | cons y ys ih =>
    simp only [Sorted] at h
    simp only [insertByValue]
    split
    · refine ⟨?_, h⟩
      intro z hz
      simp only [List.mem_cons] at hz
      rcases hz with rfl | hz
      · assumption
      · have := h.1 z hz
        omega
    · refine ⟨?_, ih h.2⟩
      intro z hz
      rcases (mem_insertByValue x z ys).1 hz with rfl | hz
      · omega
      · exact h.1 z hz

theorem sorted_sortStable (xs : List Item) : Sorted (sortStable xs) := by
  induction xs with
  | nil => simp [sortStable, Sorted]
  | cons x xs ih => exact sorted_insertByValue x _ ih

theorem weightOf_insertByValue (p : Int → Bool) (x : Item) (ys : List Item) :
    weightOf p (insertByValue x ys) = weightOf p (x :: ys) := by
  induction ys with
  | nil => rfl
  | cons y ys ih =>
    obtain ⟨u, a⟩ := x
    obtain ⟨v, b⟩ := y
    simp only [insertByValue]
    split
    · rfl
    · simp only [weightOf] at ih ⊢
      rw [ih]
      omega

theorem weightOf_sortStable (p : Int → Bool) (xs : List Item) :
    weightOf p (sortStable xs) = weightOf p xs := by
  induction xs with
  | nil => rfl
  | cons x xs ih =>
    obtain ⟨u, a⟩ := x
    simp only [sortStable, weightOf_insertByValue, weightOf, ih]

theorem weightOf_nonneg (p : Int → Bool) (xs : List Item) (hw : ∀ x ∈ xs, 0 ≤ x.2) :
    0 ≤ weightOf p xs := by
  induction xs with
  | nil => simp [weightOf]
  | cons x xs ih =>
    obtain ⟨v, w⟩ := x
    have h0 := hw (v, w) (by simp)
    have h1 := ih (fun y hy => hw y (by simp [hy]))
    simp only [weightOf]
    split <;> omega

theorem weightOf_eq_zero (p : Int → Bool) (xs : List Item) (h : ∀ x ∈ xs, p x.1 = false) :
    weightOf p xs = 0 := by
  induction xs with
  | nil => rfl
  | cons x xs ih =>
    obtain ⟨v, w⟩ := x
    have h0 : p v = false := h (v, w) (by simp)
    simp only [weightOf, h0, ih (fun y hy => h y (by simp [hy]))]
    simp

theorem weightOf_le (p q : Int → Bool) (xs : List Item) (hpq : ∀ v, p v = true → q v = true)
    (hw : ∀ x ∈ xs, 0 ≤ x.2) : weightOf p xs ≤ weightOf q xs := by
  induction xs with
  | nil => simp [weightOf]
  | cons x xs ih =>
    obtain ⟨v, w⟩ := x
    have h0 := hw (v, w) (by simp)
    have h1 := ih (fun y hy => hw y (by simp [hy]))
    have h2 := hpq v
    simp only [weightOf]
    cases hp : p v <;> cases hq : q v <;> simp_all <;> omega

theorem weightOf_add_le_total (p q : Int → Bool) (xs : List Item)
    (hpq : ∀ v, p v = true → q v = true → False) (hw : ∀ x ∈ xs, 0 ≤ x.2) :
    weightOf p xs + weightOf q xs ≤ totalWeight xs := by
  unfold totalWeight
  induction xs with
  | nil => simp [weightOf]
  | cons x xs ih =>
    obtain ⟨v, w⟩ := x
    have h0 := hw (v, w) (by simp)
    have h1 := ih (fun y hy => hw y (by simp [hy]))
    have h2 := hpq v
    simp only [weightOf] at h1 ⊢
    cases hp : p v <;> cases hq : q v <;> simp_all <;> omega

theorem scan_mem (total acc v : Int) (ys : List Item) (h : scan total acc ys = some v) :
    ∃ w, (v, w) ∈ ys := by
  induction ys generalizing acc with
  | nil => simp [scan] at h
  | cons y ys ih =>
    obtain ⟨u, a⟩ := y
    simp only [scan] at h
    split at h
    · simp only [Option.some.injEq] at h
      exact ⟨a, by simp [h]⟩
    · obtain ⟨w, hw⟩ := ih (acc + a) h
      exact ⟨w, by simp [hw]⟩

/-- The scan does not stop below `lo` while the weight below `lo` stays under half. -/
theorem scan_ge_lo (total acc lo v : Int) (ys : List Item) (hs : Sorted ys)
    (hw : ∀ x ∈ ys, 0 ≤ x.2)
    (hlow : 2 * (acc + weightOf (fun u => decide (u < lo)) ys) < total)
    (h : scan total acc ys = some v) : lo ≤ v := by
  induction ys generalizing acc with
  | nil => simp [scan] at h
  | cons y ys ih =>
    obtain ⟨u, a⟩ := y
    simp only [Sorted] at hs
    have ha := hw (u, a) (by simp)
    have hrest := weightOf_nonneg (fun u => decide (u < lo)) ys (fun x hx => hw x (by simp [hx]))
    simp only [weightOf] at hlow
    simp only [scan] at h
    split at h
    · simp only [Option.some.injEq] at h
      subst h
      by_cases hu : u < lo
      · simp [hu] at hlow
        omega
      · omega
    · refine ih (acc + a) hs.2 (fun x hx => hw x (by simp [hx])) ?_ h
      by_cases hu : u < lo
      · simp [hu] at hlow
        omega
      · have hz := weightOf_eq_zero (fun u => decide (u < lo)) ys (fun x hx => by
          have := hs.1 x hx
          simp only [decide_eq_false_iff_not]
          omega)
        omega

/-- The scan stops at or below `hi` when the weight at or below `hi` reaches half. -/
theorem scan_le_hi (total acc hi : Int) (ys : List Item) (hs : Sorted ys)
    (hw : ∀ x ∈ ys, 0 ≤ x.2) (hacc : 2 * acc < total)
    (hhigh : total ≤ 2 * (acc + weightOf (fun u => decide (u ≤ hi)) ys)) :
    ∃ v, scan total acc ys = some v ∧ v ≤ hi := by
  induction ys generalizing acc with
  | nil => simp [weightOf] at hhigh; omega
  | cons y ys ih =>
    obtain ⟨u, a⟩ := y
    simp only [Sorted] at hs
    simp only [weightOf] at hhigh
    simp only [scan]
    by_cases hu : u ≤ hi
    · simp only [hu, decide_true, ite_true] at hhigh
      split
      · exact ⟨u, rfl, hu⟩
      · exact ih (acc + a) hs.2 (fun x hx => hw x (by simp [hx])) (by omega) (by omega)
    · have hz := weightOf_eq_zero (fun u => decide (u ≤ hi)) ys (fun x hx => by
        have := hs.1 x hx
        simp only [decide_eq_false_iff_not]
        omega)
      simp only [hu, decide_false] at hhigh
      simp at hhigh
      omega

/-- Theorem 1 (GitHub issue 3). If the notes with a value in `[lo, hi]` carry more than half of
the total weight, the weighted median is in `[lo, hi]`. The weights must not be negative. -/
theorem weightedMedian_mem_interval (ps : List Item) (lo hi : Int)
    (hw : ∀ x ∈ ps, 0 ≤ x.2)
    (hmaj : totalWeight ps < 2 * weightOf (fun v => decide (lo ≤ v ∧ v ≤ hi)) ps) :
    ∃ v, weightedMedian ps = some v ∧ lo ≤ v ∧ v ≤ hi := by
  have hws : ∀ x ∈ sortStable ps, 0 ≤ x.2 := fun x hx => hw x ((mem_sortStable x ps).1 hx)
  have hsplit := weightOf_add_le_total (fun v => decide (v < lo))
    (fun v => decide (lo ≤ v ∧ v ≤ hi)) ps (fun v h1 h2 => by simp at h1 h2; omega) hw
  have hle := weightOf_le (fun v => decide (lo ≤ v ∧ v ≤ hi)) (fun v => decide (v ≤ hi)) ps
    (fun v h => by simp at h ⊢; omega) hw
  have hlow0 := weightOf_nonneg (fun v => decide (v < lo)) ps hw
  obtain ⟨v, hv, hvhi⟩ := scan_le_hi (totalWeight ps) 0 hi (sortStable ps) (sorted_sortStable ps)
    hws (by omega) (by rw [weightOf_sortStable]; omega)
  refine ⟨v, hv, ?_, hvhi⟩
  exact scan_ge_lo (totalWeight ps) 0 lo v (sortStable ps) (sorted_sortStable ps) hws
    (by rw [weightOf_sortStable]; omega) hv

/-- Theorem 1, second part: the weighted median is the value of one of the notes. -/
theorem weightedMedian_mem (ps : List Item) (v : Int) (h : weightedMedian ps = some v) :
    ∃ w, (v, w) ∈ ps := by
  obtain ⟨w, hw⟩ := scan_mem _ _ v _ h
  exact ⟨w, (mem_sortStable _ ps).1 hw⟩

/-! ## 2. Octave fold -/

/-- Models the current Go code.
`MinIndex` in `opendisplay/opendisplay.go`. -/
def MinIndex : Int := 117

/-- Models the current Go code.
`MaxIndex` in `opendisplay/opendisplay.go`. -/
def MaxIndex : Int := 234

/-- Old loop (before the closed form `octavesInto`), kept as the specification of the closed form.
The first loop on `octaves` in `shiftIntoRange` (`opendisplay/opendisplay.go`):
`for med+indexesPerOctave*octaves < MinIndex { octaves++ }`. Go uses `lo = MinIndex`.
Lean accepts this definition only with a proof that the measure goes down, so the loop ends. -/
def shiftIntoRangeOctavesUp (lo med octaves : Int) : Int :=
  if h : med + 24 * octaves < lo then shiftIntoRangeOctavesUp lo med (octaves + 1) else octaves
termination_by (lo - med - 24 * octaves).toNat

/-- Old loop (before the closed form `octavesInto`), kept as the specification of the closed form.
The second loop on `octaves` in `shiftIntoRange`:
`for med+indexesPerOctave*octaves > MaxIndex { octaves-- }`. Go uses `hi = MaxIndex`. -/
def shiftIntoRangeOctavesDown (hi med octaves : Int) : Int :=
  if h : med + 24 * octaves > hi then shiftIntoRangeOctavesDown hi med (octaves - 1) else octaves
termination_by (med + 24 * octaves - hi).toNat

/-- Old loop (before the closed form `octavesInto`), kept as the specification of the closed form.
`octaves` in `shiftIntoRange`: 0 when `weightedMedian` gives no median. -/
def shiftIntoRangeOctaves (lo hi : Int) : Option Int → Int
  | none => 0
  | some med => shiftIntoRangeOctavesDown hi med (shiftIntoRangeOctavesUp lo med 0)

/-- Old loop (before the closed form `octavesInto`), kept as the specification of the closed form.
The note loop `for ; n.Index < MinIndex; n.Index += indexesPerOctave {}` in `shiftIntoRange`. -/
def shiftIntoRangeFoldUp (lo x : Int) : Int :=
  if h : x < lo then shiftIntoRangeFoldUp lo (x + 24) else x
termination_by (lo - x).toNat

/-- Old loop (before the closed form `octavesInto`), kept as the specification of the closed form.
The note loop `for ; n.Index > MaxIndex; n.Index -= indexesPerOctave {}` in `shiftIntoRange`. -/
def shiftIntoRangeFoldDown (hi x : Int) : Int :=
  if h : x > hi then shiftIntoRangeFoldDown hi (x - 24) else x
termination_by (x - hi).toNat

/-- Old loop (before the closed form `octavesInto`), kept as the specification of the closed form.
The new `Index` of one note in `shiftIntoRange`: `n.Index += indexesPerOctave * octaves`, then
the two fold loops. -/
def shiftIntoRangeNote (lo hi octaves x : Int) : Int :=
  shiftIntoRangeFoldDown hi (shiftIntoRangeFoldUp lo (x + 24 * octaves))

theorem shiftIntoRangeFoldUp_spec (lo x : Int) :
    lo ≤ shiftIntoRangeFoldUp lo x ∧ (shiftIntoRangeFoldUp lo x = x ∨ shiftIntoRangeFoldUp lo x < lo + 24) ∧
      24 ∣ shiftIntoRangeFoldUp lo x - x := by
  rw [shiftIntoRangeFoldUp]
  split
  · have ih := shiftIntoRangeFoldUp_spec lo (x + 24)
    omega
  · omega
termination_by (lo - x).toNat

theorem shiftIntoRangeFoldDown_spec (hi x : Int) :
    shiftIntoRangeFoldDown hi x ≤ hi ∧ (shiftIntoRangeFoldDown hi x = x ∨ hi - 24 < shiftIntoRangeFoldDown hi x) ∧
      24 ∣ shiftIntoRangeFoldDown hi x - x := by
  rw [shiftIntoRangeFoldDown]
  split
  · have ih := shiftIntoRangeFoldDown_spec hi (x - 24)
    omega
  · omega
termination_by (x - hi).toNat

/-- Theorem 2 (opendisplay). For any octave shift and any index, the folded index is in `[lo, hi]`
and differs from the shifted input by whole octaves (24 indexes). It needs `hi - lo ≥ 23`. -/
theorem shiftIntoRangeNote_range (lo hi octaves x : Int) (hw : hi - lo ≥ 23) :
    lo ≤ shiftIntoRangeNote lo hi octaves x ∧ shiftIntoRangeNote lo hi octaves x ≤ hi ∧
      24 ∣ shiftIntoRangeNote lo hi octaves x - x := by
  unfold shiftIntoRangeNote
  have h1 := shiftIntoRangeFoldUp_spec lo (x + 24 * octaves)
  have h2 := shiftIntoRangeFoldDown_spec hi (shiftIntoRangeFoldUp lo (x + 24 * octaves))
  omega

/-- Theorem 2 with the Go constants: `MaxIndex - MinIndex = 117 ≥ 23`. -/
theorem shiftIntoRangeNote_range_go (octaves x : Int) :
    MinIndex ≤ shiftIntoRangeNote MinIndex MaxIndex octaves x ∧
      shiftIntoRangeNote MinIndex MaxIndex octaves x ≤ MaxIndex ∧
      24 ∣ shiftIntoRangeNote MinIndex MaxIndex octaves x - x :=
  shiftIntoRangeNote_range MinIndex MaxIndex octaves x (by decide)

/-- The precondition `hi - lo ≥ 23` is necessary: with `lo = 0` and `hi = 22`, the index 23 folds
to -1. -/
theorem shiftIntoRangeNote_needs_width : shiftIntoRangeNote 0 22 0 23 = -1 := by
  simp [shiftIntoRangeNote, shiftIntoRangeFoldUp, shiftIntoRangeFoldDown]

theorem shiftIntoRangeOctavesUp_spec (lo med o : Int) :
    lo ≤ med + 24 * shiftIntoRangeOctavesUp lo med o ∧
      (lo ≤ med + 24 * o → shiftIntoRangeOctavesUp lo med o = o) ∧
      (med + 24 * o < lo → med + 24 * shiftIntoRangeOctavesUp lo med o < lo + 24) := by
  rw [shiftIntoRangeOctavesUp]
  split
  · have ih := shiftIntoRangeOctavesUp_spec lo med (o + 1)
    omega
  · omega
termination_by (lo - med - 24 * o).toNat

theorem shiftIntoRangeOctavesDown_spec (hi med o : Int) :
    med + 24 * shiftIntoRangeOctavesDown hi med o ≤ hi ∧
      (med + 24 * o ≤ hi → shiftIntoRangeOctavesDown hi med o = o) ∧
      (hi < med + 24 * o → hi - 24 < med + 24 * shiftIntoRangeOctavesDown hi med o) := by
  rw [shiftIntoRangeOctavesDown]
  split
  · have ih := shiftIntoRangeOctavesDown_spec hi med (o - 1)
    omega
  · omega
termination_by (med + 24 * o - hi).toNat

/-- The octave shift puts the median in `[lo, hi]`, and it is the fewest whole octaves that do
so: any other shift `k` that puts the median in range has the same sign and is not smaller.
It needs `hi - lo ≥ 23`. -/
theorem shiftIntoRangeOctaves_spec (lo hi med : Int) (hw : hi - lo ≥ 23) :
    let o := shiftIntoRangeOctaves lo hi (some med)
    lo ≤ med + 24 * o ∧ med + 24 * o ≤ hi ∧
      ∀ k, lo ≤ med + 24 * k → med + 24 * k ≤ hi → o = 0 ∨ (0 < o ∧ o ≤ k) ∨ (o < 0 ∧ k ≤ o) := by
  simp only [shiftIntoRangeOctaves]
  have h1 := shiftIntoRangeOctavesUp_spec lo med 0
  have h2 := shiftIntoRangeOctavesDown_spec hi med (shiftIntoRangeOctavesUp lo med 0)
  refine ⟨by omega, by omega, fun k hk1 hk2 => by omega⟩

/-- Theorem 1 applied to `Fit` (GitHub issue 3): if the notes in `[MinIndex, MaxIndex]` carry more
than half of the pitched time, `shiftIntoRange` does not move the melody. Notes outside the range
fold one by one. -/
theorem shiftIntoRange_no_shift (ps : List Item) (hw : ∀ x ∈ ps, 0 ≤ x.2)
    (hmaj : totalWeight ps < 2 * weightOf (fun v => decide (MinIndex ≤ v ∧ v ≤ MaxIndex)) ps) :
    shiftIntoRangeOctaves MinIndex MaxIndex (weightedMedian ps) = 0 := by
  obtain ⟨v, hv, hlo, hhi⟩ := weightedMedian_mem_interval ps MinIndex MaxIndex hw hmaj
  rw [hv]
  have h := shiftIntoRangeOctaves_spec MinIndex MaxIndex v (by decide)
  simp only at h
  have h3 := h.2.2 0 (by omega) (by omega)
  omega

/-- Models the current Go code.
`octave` in `rtttl/rtttl.go`: `midi/12 - 1`. Go integer division truncates toward zero, so the
model uses `Int.tdiv`. -/
def octave (midi : Int) : Int := midi.tdiv 12 - 1

/-- Models the current Go code.
`MinOctave` in `rtttl/rtttl.go`. -/
def MinOctave : Int := 4

/-- Models the current Go code.
`MaxOctave` in `rtttl/rtttl.go`. -/
def MaxOctave : Int := 7

theorem tdiv_twelve (f : Int) : f.tdiv 12 = if 0 ≤ f then f / 12 else -((-f) / 12) := by
  split
  · exact Int.tdiv_eq_ediv_of_nonneg (by assumption)
  · have h := Int.neg_tdiv (-f) 12
    rw [Int.neg_neg] at h
    rw [h, Int.tdiv_eq_ediv_of_nonneg (by omega)]

theorem octave_lt_min (f : Int) : octave f < MinOctave ↔ f < 60 := by
  unfold octave MinOctave
  rw [tdiv_twelve]
  split <;> omega

theorem octave_gt_max (f : Int) : octave f > MaxOctave ↔ 108 ≤ f := by
  unfold octave MaxOctave
  rw [tdiv_twelve]
  split <;> omega

/-- Old loop (before the closed form `octavesInto`), kept as the specification of the closed form.
The note loop `for ; octave(f) < MinOctave; f += 12 {}` in `Encode` (`rtttl/rtttl.go`). -/
def encodeFoldUp (f : Int) : Int :=
  if h : octave f < MinOctave then encodeFoldUp (f + 12) else f
termination_by (60 - f).toNat
decreasing_by have := (octave_lt_min f).1 h; omega

/-- Old loop (before the closed form `octavesInto`), kept as the specification of the closed form.
The note loop `for ; octave(f) > MaxOctave; f -= 12 {}` in `Encode`. -/
def encodeFoldDown (f : Int) : Int :=
  if h : octave f > MaxOctave then encodeFoldDown (f - 12) else f
termination_by (f - 107).toNat
decreasing_by have := (octave_gt_max f).1 h; omega

/-- Old loop (before the closed form `octavesInto`), kept as the specification of the closed form.
The new MIDI value of one note in `Encode`: `m += 12 * shift; f := m`, then the two fold loops. -/
def encodeNote (shift m : Int) : Int := encodeFoldDown (encodeFoldUp (m + 12 * shift))

theorem encodeFoldUp_spec (f : Int) :
    60 ≤ encodeFoldUp f ∧ (encodeFoldUp f = f ∨ encodeFoldUp f < 72) ∧ 12 ∣ encodeFoldUp f - f := by
  rw [encodeFoldUp]
  split
  · rename_i h
    have hf := (octave_lt_min f).1 h
    have ih := encodeFoldUp_spec (f + 12)
    omega
  · rename_i h
    have := mt (octave_lt_min f).2 h
    omega
termination_by (60 - f).toNat

theorem encodeFoldDown_spec (f : Int) :
    encodeFoldDown f ≤ 107 ∧ (encodeFoldDown f = f ∨ 95 < encodeFoldDown f) ∧
      12 ∣ encodeFoldDown f - f := by
  rw [encodeFoldDown]
  split
  · rename_i h
    have hf := (octave_gt_max f).1 h
    have ih := encodeFoldDown_spec (f - 12)
    omega
  · rename_i h
    have := mt (octave_gt_max f).2 h
    omega
termination_by (f - 107).toNat

/-- Theorem 2 (rtttl). For any shift and any MIDI value, also a negative one, the folded note is in
octaves `MinOctave` to `MaxOctave` and differs from the shifted input by whole octaves. -/
theorem encodeNote_range (shift m : Int) :
    MinOctave ≤ octave (encodeNote shift m) ∧ octave (encodeNote shift m) ≤ MaxOctave ∧
      12 ∣ encodeNote shift m - m := by
  unfold encodeNote
  have h1 := encodeFoldUp_spec (m + 12 * shift)
  have h2 := encodeFoldDown_spec (encodeFoldUp (m + 12 * shift))
  have h3 := mt (octave_lt_min (encodeFoldDown (encodeFoldUp (m + 12 * shift)))).1
  have h4 := mt (octave_gt_max (encodeFoldDown (encodeFoldUp (m + 12 * shift)))).1
  refine ⟨?_, ?_, ?_⟩
  · have := h3 (by omega)
    omega
  · have := h4 (by omega)
    omega
  · omega

/-- Old loop (before the closed form `octavesInto`), kept as the specification of the closed form.
The first loop of `bestOctaveShift` (`rtttl/rtttl.go`):
`for ; octave(med+12*shift) < MinOctave; shift++ {}`. -/
def bestOctaveShiftUp (med shift : Int) : Int :=
  if h : octave (med + 12 * shift) < MinOctave then bestOctaveShiftUp med (shift + 1) else shift
termination_by (60 - med - 12 * shift).toNat
decreasing_by have := (octave_lt_min (med + 12 * shift)).1 h; omega

/-- Old loop (before the closed form `octavesInto`), kept as the specification of the closed form.
The second loop of `bestOctaveShift`: `for ; octave(med+12*shift) > MaxOctave; shift-- {}`. -/
def bestOctaveShiftDown (med shift : Int) : Int :=
  if h : octave (med + 12 * shift) > MaxOctave then bestOctaveShiftDown med (shift - 1) else shift
termination_by (med + 12 * shift - 107).toNat
decreasing_by have := (octave_gt_max (med + 12 * shift)).1 h; omega

/-- Old loop (before the closed form `octavesInto`), kept as the specification of the closed form.
`bestOctaveShift` in `rtttl/rtttl.go`, from the result of `weightedMedian`. -/
def bestOctaveShift : Option Int → Int
  | none => 0
  | some med => bestOctaveShiftDown med (bestOctaveShiftUp med 0)

theorem bestOctaveShiftUp_spec (med s : Int) :
    60 ≤ med + 12 * bestOctaveShiftUp med s ∧ (60 ≤ med + 12 * s → bestOctaveShiftUp med s = s) ∧
      (med + 12 * s < 60 → med + 12 * bestOctaveShiftUp med s < 72) := by
  rw [bestOctaveShiftUp]
  split
  · rename_i h
    have hf := (octave_lt_min _).1 h
    have ih := bestOctaveShiftUp_spec med (s + 1)
    omega
  · rename_i h
    have := mt (octave_lt_min _).2 h
    omega
termination_by (60 - med - 12 * s).toNat

theorem bestOctaveShiftDown_spec (med s : Int) :
    med + 12 * bestOctaveShiftDown med s ≤ 107 ∧ (med + 12 * s ≤ 107 → bestOctaveShiftDown med s = s) ∧
      (107 < med + 12 * s → 95 < med + 12 * bestOctaveShiftDown med s) := by
  rw [bestOctaveShiftDown]
  split
  · rename_i h
    have hf := (octave_gt_max _).1 h
    have ih := bestOctaveShiftDown_spec med (s - 1)
    omega
  · rename_i h
    have := mt (octave_gt_max _).2 h
    omega
termination_by (med + 12 * s - 107).toNat

/-- `bestOctaveShift` puts the median in octaves 4 to 7 (MIDI 60 to 107), and it is the fewest whole
octaves that do so. -/
theorem bestOctaveShift_spec (med : Int) :
    let s := bestOctaveShift (some med)
    60 ≤ med + 12 * s ∧ med + 12 * s ≤ 107 ∧
      ∀ k, 60 ≤ med + 12 * k → med + 12 * k ≤ 107 → s = 0 ∨ (0 < s ∧ s ≤ k) ∨ (s < 0 ∧ k ≤ s) := by
  simp only [bestOctaveShift]
  have h1 := bestOctaveShiftUp_spec med 0
  have h2 := bestOctaveShiftDown_spec med (bestOctaveShiftUp med 0)
  refine ⟨by omega, by omega, fun k hk1 hk2 => by omega⟩

/-- Theorem 1 applied to `Encode` (GitHub issue 3): if the notes in octaves 4 to 7 (MIDI 60 to 107)
carry more than half of the pitched time, `bestOctaveShift` is 0. -/
theorem bestOctaveShift_no_shift (ps : List Item) (hw : ∀ x ∈ ps, 0 ≤ x.2)
    (hmaj : totalWeight ps < 2 * weightOf (fun v => decide (60 ≤ v ∧ v ≤ 107)) ps) :
    bestOctaveShift (weightedMedian ps) = 0 := by
  obtain ⟨v, hv, hlo, hhi⟩ := weightedMedian_mem_interval ps 60 107 hw hmaj
  rw [hv]
  have h := bestOctaveShift_spec v
  simp only at h
  have h3 := h.2.2 0 (by omega) (by omega)
  omega

/-! ## 2b. Closed form (current Go code, `octavesInto`)

The Go code now computes the octave count in one step. The theorems below prove that the closed
form gives the same result as the old loops for every integer. The model uses unbounded `Int`; in
Go, `r.Lo - v + r.PerOctave - 1` in `Range.octavesInto` wraps near the lowest `int` value. -/

/-- Models the current Go code. `indexesPerOctave` in `opendisplay/opendisplay.go`. -/
def indexesPerOctave : Int := 24

/-- Models the current Go code. `Range.octavesInto` in `internal/octaverule/octaverule.go`, with
the `Range` of `shiftIntoRange` in `opendisplay/opendisplay.go`. Go division truncates toward zero, so the model uses `Int.tdiv`. -/
def opendisplay.octavesInto (index : Int) : Int :=
  if index < MinIndex then (MinIndex - index + indexesPerOctave - 1).tdiv indexesPerOctave
  else if index > MaxIndex then -((index - MaxIndex + indexesPerOctave - 1).tdiv indexesPerOctave)
  else 0

/-- Models the current Go code. `shift` of `octaverule.Move` in `shiftIntoRange`: `octavesInto(med)`, or 0 when
`weightedMedian` gives no median. -/
def opendisplay.shiftIntoRangeOctaves : Option Int → Int
  | none => 0
  | some med => opendisplay.octavesInto med

/-- Models the current Go code. The new `Index` of one note in `shiftIntoRange`, from
`octaverule.Move` with its `Range`: `Value += PerOctave * shift`, then
`Value += PerOctave * octavesInto(Value)`. -/
def opendisplay.shiftIntoRangeNote (octaves x : Int) : Int :=
  let y := x + indexesPerOctave * octaves
  y + indexesPerOctave * opendisplay.octavesInto y

/-- Models the current Go code. `lowestInRange` in `rtttl/rtttl.go`. -/
def rtttl.lowestInRange : Int := 12 * (MinOctave + 1)

/-- Models the current Go code. `highestInRange` in `rtttl/rtttl.go`. -/
def rtttl.highestInRange : Int := 12 * (MaxOctave + 2) - 1

/-- Models the current Go code. `Range.octavesInto` in `internal/octaverule/octaverule.go`, with
the `Range` of `moveIntoRange` in `rtttl/rtttl.go` and `Int.tdiv` for the Go division. -/
def rtttl.octavesInto (m : Int) : Int :=
  if m < rtttl.lowestInRange then (rtttl.lowestInRange - m + 11).tdiv 12
  else if m > rtttl.highestInRange then -((m - rtttl.highestInRange + 11).tdiv 12)
  else 0

/-- Models the current Go code. `shift` of `octaverule.Move` in `moveIntoRange` (`rtttl/rtttl.go`): `octavesInto(med)`, or 0
when `weightedMedian` gives no median. -/
def rtttl.bestOctaveShift : Option Int → Int
  | none => 0
  | some med => rtttl.octavesInto med

/-- Models the current Go code. The new MIDI value of one note in `octaverule.Move` with the `Range` of
`moveIntoRange`: `Value += 12 * shift`, then `Value += 12 * octavesInto(Value)`. -/
def rtttl.encodeNote (shift m : Int) : Int :=
  let y := m + 12 * shift
  y + 12 * rtttl.octavesInto y

theorem shiftIntoRangeFoldUp_of_ge (lo x : Int) (h : lo ≤ x) : shiftIntoRangeFoldUp lo x = x := by
  rw [shiftIntoRangeFoldUp]
  split
  · omega
  · rfl

theorem shiftIntoRangeFoldDown_of_le (hi x : Int) (h : x ≤ hi) : shiftIntoRangeFoldDown hi x = x := by
  rw [shiftIntoRangeFoldDown]
  split
  · omega
  · rfl

theorem encodeFoldUp_of_ge (f : Int) (h : 60 ≤ f) : encodeFoldUp f = f := by
  rw [encodeFoldUp]
  split
  · rename_i h'
    have := (octave_lt_min f).1 h'
    omega
  · rfl

theorem encodeFoldDown_of_le (f : Int) (h : f ≤ 107) : encodeFoldDown f = f := by
  rw [encodeFoldDown]
  split
  · rename_i h'
    have := (octave_gt_max f).1 h'
    omega
  · rfl

/-- Closed form, opendisplay: for every integer `x`, `x + 24 * octavesInto x` is the value of
the old fold loops with `[MinIndex, MaxIndex] = [117, 234]`. -/
theorem octavesInto_eq_fold_opendisplay (x : Int) :
    x + indexesPerOctave * opendisplay.octavesInto x =
      shiftIntoRangeFoldDown MaxIndex (shiftIntoRangeFoldUp MinIndex x) := by
  have h1 := shiftIntoRangeFoldUp_spec MinIndex x
  have h2 := shiftIntoRangeFoldUp_of_ge MinIndex x
  have h3 := shiftIntoRangeFoldDown_spec MaxIndex (shiftIntoRangeFoldUp MinIndex x)
  have h4 := shiftIntoRangeFoldDown_of_le MaxIndex (shiftIntoRangeFoldUp MinIndex x)
  unfold opendisplay.octavesInto
  simp only [MinIndex, MaxIndex, indexesPerOctave] at *
  by_cases ha : x < 117
  · simp only [ha, ↓reduceIte]
    rw [Int.tdiv_eq_ediv_of_nonneg (by omega)]
    omega
  · by_cases hb : x > 234
    · simp only [ha, hb, ↓reduceIte]
      rw [Int.tdiv_eq_ediv_of_nonneg (by omega)]
      omega
    · simp only [ha, hb, ↓reduceIte]
      omega

/-- Closed form, opendisplay: the octave shift of the median is the result of the old shift loops. -/
theorem octavesInto_eq_shift_opendisplay (med : Int) :
    opendisplay.octavesInto med = shiftIntoRangeOctaves MinIndex MaxIndex (some med) := by
  have h1 := shiftIntoRangeOctavesUp_spec MinIndex med 0
  have h2 := shiftIntoRangeOctavesDown_spec MaxIndex med (shiftIntoRangeOctavesUp MinIndex med 0)
  simp only [shiftIntoRangeOctaves]
  unfold opendisplay.octavesInto
  simp only [MinIndex, MaxIndex, indexesPerOctave] at *
  by_cases ha : med < 117
  · simp only [ha, ↓reduceIte]
    rw [Int.tdiv_eq_ediv_of_nonneg (by omega)]
    omega
  · by_cases hb : med > 234
    · simp only [ha, hb, ↓reduceIte]
      rw [Int.tdiv_eq_ediv_of_nonneg (by omega)]
      omega
    · simp only [ha, hb, ↓reduceIte]
      omega

/-- The current `shiftIntoRange` gives the same shift and the same note values as the old loops. -/
theorem shiftIntoRange_eq_loops_opendisplay (med : Option Int) (x : Int) :
    opendisplay.shiftIntoRangeOctaves med = shiftIntoRangeOctaves MinIndex MaxIndex med ∧
      opendisplay.shiftIntoRangeNote (opendisplay.shiftIntoRangeOctaves med) x =
        shiftIntoRangeNote MinIndex MaxIndex (shiftIntoRangeOctaves MinIndex MaxIndex med) x := by
  have hs : opendisplay.shiftIntoRangeOctaves med = shiftIntoRangeOctaves MinIndex MaxIndex med := by
    cases med with
    | none => rfl
    | some m => exact octavesInto_eq_shift_opendisplay m
  refine ⟨hs, ?_⟩
  rw [hs]
  unfold opendisplay.shiftIntoRangeNote shiftIntoRangeNote
  simp only [octavesInto_eq_fold_opendisplay]
  rfl

/-- Theorems 1 and 2 hold for the current code: every note ends in `[MinIndex, MaxIndex]`, and a
melody with more than half of its pitched time in range does not move. -/
theorem shiftIntoRange_current (ps : List Item) (x : Int) :
    MinIndex ≤ opendisplay.shiftIntoRangeNote (opendisplay.shiftIntoRangeOctaves (weightedMedian ps)) x ∧
      opendisplay.shiftIntoRangeNote (opendisplay.shiftIntoRangeOctaves (weightedMedian ps)) x ≤ MaxIndex ∧
      ((∀ x ∈ ps, 0 ≤ x.2) →
        totalWeight ps < 2 * weightOf (fun v => decide (MinIndex ≤ v ∧ v ≤ MaxIndex)) ps →
        opendisplay.shiftIntoRangeOctaves (weightedMedian ps) = 0) := by
  have h := shiftIntoRange_eq_loops_opendisplay (weightedMedian ps) x
  have hr := shiftIntoRangeNote_range_go (shiftIntoRangeOctaves MinIndex MaxIndex (weightedMedian ps)) x
  rw [h.2]
  exact ⟨hr.1, hr.2.1, fun hw hmaj => h.1 ▸ shiftIntoRange_no_shift ps hw hmaj⟩

/-- Closed form, rtttl: for every integer `m`, also a negative one, `m + 12 * octavesInto m` is
the value of the old fold loops with `octave` by `Int.tdiv`. -/
theorem octavesInto_eq_fold_rtttl (m : Int) :
    m + 12 * rtttl.octavesInto m = encodeFoldDown (encodeFoldUp m) := by
  have h1 := encodeFoldUp_spec m
  have h2 := encodeFoldUp_of_ge m
  have h3 := encodeFoldDown_spec (encodeFoldUp m)
  have h4 := encodeFoldDown_of_le (encodeFoldUp m)
  unfold rtttl.octavesInto rtttl.lowestInRange rtttl.highestInRange
  simp only [MinOctave, MaxOctave] at *
  by_cases ha : m < 12 * (4 + 1)
  · simp only [ha, ↓reduceIte]
    rw [Int.tdiv_eq_ediv_of_nonneg (by omega)]
    omega
  · by_cases hb : m > 12 * (7 + 2) - 1
    · simp only [ha, hb, ↓reduceIte]
      rw [Int.tdiv_eq_ediv_of_nonneg (by omega)]
      omega
    · simp only [ha, hb, ↓reduceIte]
      omega

/-- Closed form, rtttl: the octave shift of the median is the result of the old shift loops. -/
theorem octavesInto_eq_shift_rtttl (med : Int) :
    rtttl.octavesInto med = bestOctaveShift (some med) := by
  have h1 := bestOctaveShiftUp_spec med 0
  have h2 := bestOctaveShiftDown_spec med (bestOctaveShiftUp med 0)
  simp only [bestOctaveShift]
  unfold rtttl.octavesInto rtttl.lowestInRange rtttl.highestInRange
  simp only [MinOctave, MaxOctave] at *
  by_cases ha : med < 12 * (4 + 1)
  · simp only [ha, ↓reduceIte]
    rw [Int.tdiv_eq_ediv_of_nonneg (by omega)]
    omega
  · by_cases hb : med > 12 * (7 + 2) - 1
    · simp only [ha, hb, ↓reduceIte]
      rw [Int.tdiv_eq_ediv_of_nonneg (by omega)]
      omega
    · simp only [ha, hb, ↓reduceIte]
      omega

/-- The current `Encode` gives the same shift and the same notes as the old loops. -/
theorem encode_eq_loops_rtttl (med : Option Int) (m : Int) :
    rtttl.bestOctaveShift med = bestOctaveShift med ∧
      rtttl.encodeNote (rtttl.bestOctaveShift med) m = encodeNote (bestOctaveShift med) m := by
  have hs : rtttl.bestOctaveShift med = bestOctaveShift med := by
    cases med with
    | none => rfl
    | some x => exact octavesInto_eq_shift_rtttl x
  refine ⟨hs, ?_⟩
  rw [hs]
  unfold rtttl.encodeNote encodeNote
  simp only [octavesInto_eq_fold_rtttl]

/-- Theorems 1 and 2 hold for the current `Encode`: every note ends in octaves 4 to 7, also from a
negative input, and a melody with more than half of its pitched time in range does not move. -/
theorem encode_current (ps : List Item) (m : Int) :
    MinOctave ≤ octave (rtttl.encodeNote (rtttl.bestOctaveShift (weightedMedian ps)) m) ∧
      octave (rtttl.encodeNote (rtttl.bestOctaveShift (weightedMedian ps)) m) ≤ MaxOctave ∧
      ((∀ x ∈ ps, 0 ≤ x.2) →
        totalWeight ps < 2 * weightOf (fun v => decide (60 ≤ v ∧ v ≤ 107)) ps →
        rtttl.bestOctaveShift (weightedMedian ps) = 0) := by
  have h := encode_eq_loops_rtttl (weightedMedian ps) m
  have hr := encodeNote_range (bestOctaveShift (weightedMedian ps)) m
  rw [h.2]
  exact ⟨hr.1, hr.2.1, fun hw hmaj => h.1 ▸ bestOctaveShift_no_shift ps hw hmaj⟩

/-! ## 3. Fit grid (time only) -/

/-- Models the current Go code.
`UnitMS` in `opendisplay/opendisplay.go`. -/
def UnitMS : Int := 5

/-- Models the current Go code.
Go `math.Round(float64(n) / float64(d))` for `d > 0`, in exact arithmetic: round half away
from zero. For `0 ≤ n < 5 * 2^49` the float64 value of `n / 5` is close enough that Go gives the
same result. -/
def mathRound (n d : Int) : Int :=
  if 0 ≤ n then (2 * n + d) / (2 * d) else -((2 * (-n) + d) / (2 * d))

example : mathRound 5 2 = 3 := by decide
example : mathRound (-5) 2 = -3 := by decide
example : mathRound 7 5 = 1 := by decide
example : mathRound 8 5 = 2 := by decide

/-- Models the current Go code.
`boundary := int(math.Round(float64(t)/UnitMS)) * UnitMS` in `onGrid`. -/
def boundary (t : Int) : Int := mathRound t UnitMS * UnitMS

/-- Models the current Go code.
The time part of the loop of `onGrid` (`opendisplay/opendisplay.go`):
`t += n.MS; boundary := ...; n.MS, end = boundary-end, boundary`. It gives the new `n.MS` of
each note, before `onGrid` drops, merges or splits a step. `prevEnd` is Go `end`. -/
def onGridMS : Int → Int → List Int → List Int
  | _, _, [] => []
  | t, prevEnd, d :: ds =>
    let t' := t + d
    let b := boundary t'
    (b - prevEnd) :: onGridMS t' b ds

theorem boundary_near (t : Int) : t - 2 ≤ boundary t ∧ boundary t ≤ t + 2 ∧ 5 ∣ boundary t := by
  unfold boundary mathRound UnitMS
  split <;> omega

theorem boundary_mono (s t : Int) (h : s ≤ t) : boundary s ≤ boundary t := by
  unfold boundary mathRound UnitMS
  split <;> split <;> omega

theorem onGridMS_nonneg (t e : Int) (ds : List Int) (he : e = boundary t) (hd : ∀ d ∈ ds, 0 ≤ d) :
    ∀ o ∈ onGridMS t e ds, 0 ≤ o ∧ 5 ∣ o := by
  induction ds generalizing t e with
  | nil => simp [onGridMS]
  | cons d ds ih =>
    intro o ho
    simp only [onGridMS, List.mem_cons] at ho
    have hd0 := hd d (by simp)
    rcases ho with rfl | ho
    · have h1 := boundary_mono t (t + d) (by omega)
      have h2 := boundary_near t
      have h3 := boundary_near (t + d)
      omega
    · exact ih (t + d) _ rfl (fun x hx => hd x (by simp [hx])) o ho

theorem onGridMS_sum (t e : Int) (ds : List Int) (he : e = boundary t) :
    (onGridMS t e ds).sum = boundary (t + ds.sum) - e := by
  induction ds generalizing t e with
  | nil => simp [onGridMS, he]
  | cons d ds ih =>
    simp only [onGridMS, List.sum_cons]
    rw [ih (t + d) _ rfl, Int.add_assoc]
    omega

theorem onGridMS_take (t e : Int) (ds : List Int) (k : Nat) :
    (onGridMS t e ds).take k = onGridMS t e (ds.take k) := by
  induction ds generalizing t e k with
  | nil => simp [onGridMS]
  | cons d ds ih =>
    cases k with
    | zero => simp [onGridMS]
    | succ k => simp [onGridMS, ih]

/-- Theorem 3. Take durations `d_i ≥ 0` in ms. Each new duration is `≥ 0` and a multiple of 5 ms. -/
theorem onGrid_step (ds : List Int) (hd : ∀ d ∈ ds, 0 ≤ d) :
    ∀ o ∈ onGridMS 0 0 ds, 0 ≤ o ∧ 5 ∣ o :=
  onGridMS_nonneg 0 0 ds (by decide) hd

/-- Theorem 3. The new durations add up to the last boundary `b_n = 5 * round(T_n / 5)`. -/
theorem onGrid_sum (ds : List Int) : (onGridMS 0 0 ds).sum = boundary ds.sum := by
  rw [onGridMS_sum 0 0 ds (by decide)]
  simp

/-- Theorem 3, no drift. After any number `k` of notes, the end of note `k` on the grid is at most
2 ms from its true end, whatever `k` is. -/
theorem onGrid_no_drift (ds : List Int) (k : Nat) :
    (ds.take k).sum - 2 ≤ ((onGridMS 0 0 ds).take k).sum ∧
      ((onGridMS 0 0 ds).take k).sum ≤ (ds.take k).sum + 2 := by
  rw [onGridMS_take, onGrid_sum]
  have := boundary_near (ds.take k).sum
  omega

/-! ## 4. Split -/

/-- Models the current Go code.
`MaxNoteMS` in `opendisplay/opendisplay.go`. -/
def MaxNoteMS : Int := 1275

/-- Models the current Go code.
The inner loop of `splitAndCut` (`opendisplay/opendisplay.go`) when it cuts nothing:
`for n.MS > 0 { piece.MS = min(n.MS, MaxNoteMS); n.MS -= piece.MS; res = append(res, piece) }`.
It gives the `MS` of each piece. -/
def splitAndCutPieces (ms : Int) : List Int :=
  if _h : ms > 0 then
    let piece := min ms MaxNoteMS
    piece :: splitAndCutPieces (ms - piece)
  else []
termination_by ms.toNat
decreasing_by simp only [MaxNoteMS]; omega

theorem splitAndCutPieces_spec (ms : Int) (h : 0 ≤ ms) :
    (∀ p ∈ splitAndCutPieces ms, 1 ≤ p ∧ p ≤ MaxNoteMS) ∧ (splitAndCutPieces ms).sum = ms ∧
      ((splitAndCutPieces ms).length : Int) = (ms + MaxNoteMS - 1) / MaxNoteMS := by
  rw [splitAndCutPieces]
  split
  · rename_i hpos
    have hp : 0 < min ms MaxNoteMS := by simp only [MaxNoteMS]; omega
    have ih := splitAndCutPieces_spec (ms - min ms MaxNoteMS) (by simp only [MaxNoteMS]; omega)
    simp only [MaxNoteMS] at ih hp ⊢
    refine ⟨?_, ?_, ?_⟩
    · intro p hp'
      simp only [List.mem_cons] at hp'
      rcases hp' with rfl | hp'
      · omega
      · exact ih.1 p hp'
    · simp only [List.sum_cons]
      omega
    · simp only [List.length_cons]
      omega
  · simp [MaxNoteMS]
    omega
termination_by ms.toNat
decreasing_by simp only [MaxNoteMS]; omega

/-- Theorem 4. A duration `n > 0` splits into pieces of 1 to 1275 ms that add up to `n`, and the
number of pieces is `ceil(n / 1275)`. -/
theorem splitAndCut_split (n : Int) (h : 0 < n) :
    (∀ p ∈ splitAndCutPieces n, 1 ≤ p ∧ p ≤ 1275) ∧ (splitAndCutPieces n).sum = n ∧
      ((splitAndCutPieces n).length : Int) = (n + 1274) / 1275 := by
  have := splitAndCutPieces_spec n (by omega)
  simp only [MaxNoteMS] at this
  exact ⟨this.1, this.2.1, by omega⟩

/-! ## 5. Viterbi optimality

The model uses exact integer scores. Go uses `float64` scores, so a rounding error can change a
comparison in Go. Column `c` and time `t` are natural numbers; `n` is the number of columns
(`nc`) and `T` is the last time (`rows - 1`). `e t c` is `row[c]` after `values(t, row)`. -/

/-- Models the current Go code.
`jumpCostPerSemitone*math.Abs(float64(c-p))` in `viterbi` (`salience.go`), with an integer `k`. -/
def jumpCost (k : Int) (c p : Nat) : Int := k * (((c : Int) - (p : Int)).natAbs : Int)

/-- Models the current Go code.
The inner loop of `viterbi` (`salience.go`) on the first `m` columns:
`best, arg := math.Inf(-1), 0; for p := range m { if s := f(p); s > best { best, arg = s, p } }`.
It gives `(arg, best)`. The first column always replaces `-Inf`, so the start value `(0, f 0)` gives
the same result for `m ≥ 1`. The strict `>` keeps the lowest column of a tie. -/
def viterbiBest (f : Nat → Int) : Nat → Nat × Int
  | 0 => (0, f 0)
  | m + 1 => if f m > (viterbiBest f m).2 then (m, f m) else viterbiBest f m

/-- Models the current Go code.
`score` in `viterbi` after time `t`: `score := row(0)`, then
`next[c] = best + row[c]`, with `best` from `viterbiBest` over all `n` previous columns. -/
def viterbiScore (n : Nat) (k : Int) (e : Nat → Nat → Int) : Nat → Nat → Int
  | 0 => e 0
  | t + 1 => fun c => (viterbiBest (fun p => viterbiScore n k e t p - jumpCost k c p) n).2 + e (t + 1) c

/-- Models the current Go code.
`bestPrev[(t+1)*nc+c]` in `viterbi`: the previous column at time `t` of the best path to
column `c` at time `t + 1`. Go stores it as `uint8`; `FromPCM` keeps `nc ≤ 127`, so it fits. -/
def viterbiPrev (n : Nat) (k : Int) (e : Nat → Nat → Int) (t c : Nat) : Nat :=
  (viterbiBest (fun p => viterbiScore n k e t p - jumpCost k c p) n).1

/-- Models the current Go code.
The back-pointer loop of `viterbi`: `path[t-1] = bestPrev[t*nc+path[t]]`, from `path[T] = cT`. -/
def viterbiTrace (n : Nat) (k : Int) (e : Nat → Nat → Int) (T cT t : Nat) : Nat :=
  if t < T then viterbiPrev n k e t (viterbiTrace n k e T cT (t + 1)) else cT
termination_by T - t

/-- Models the current Go code.
`viterbi` in `salience.go`: `path[T] = slices.Index(score, slices.Max(score))`, the first column
with the highest final score (see `viterbiBest_first`), then the back-pointer loop. -/
def viterbi (n : Nat) (k : Int) (e : Nat → Nat → Int) (T : Nat) : Nat → Nat :=
  viterbiTrace n k e T (viterbiBest (viterbiScore n k e T) n).1

/-- Proof helper, not Go code.
The total score of a path `π` up to time `t`: the scores of its cells minus its jump costs. -/
def pathScore (k : Int) (e : Nat → Nat → Int) (π : Nat → Nat) : Nat → Int
  | 0 => e 0 (π 0)
  | t + 1 => pathScore k e π t - jumpCost k (π (t + 1)) (π t) + e (t + 1) (π (t + 1))

theorem viterbiBest_spec (f : Nat → Int) (m : Nat) :
    (viterbiBest f m).2 = f (viterbiBest f m).1 ∧ (viterbiBest f m).1 ≤ m - 1 ∧
      ∀ p, p < m → f p ≤ (viterbiBest f m).2 := by
  induction m with
  | zero => simp [viterbiBest]
  | succ m ih =>
    simp only [viterbiBest]
    split
    · refine ⟨rfl, by omega, fun p hp => ?_⟩
      rcases Nat.lt_succ_iff_lt_or_eq.1 hp with hp | rfl
      · have := ih.2.2 p hp
        omega
      · exact Int.le_refl _
    · refine ⟨ih.1, by omega, fun p hp => ?_⟩
      rcases Nat.lt_succ_iff_lt_or_eq.1 hp with hp | rfl
      · exact ih.2.2 p hp
      · omega

/-- Tie rule: every column below the chosen one has a strictly lower value. Go breaks ties the
same way (strict `>`; `slices.Index` gives the first maximum). -/
theorem viterbiBest_first (f : Nat → Int) (m : Nat) :
    ∀ p, p < (viterbiBest f m).1 → f p < (viterbiBest f m).2 := by
  induction m with
  | zero => simp [viterbiBest]
  | succ m ih =>
    simp only [viterbiBest]
    split
    · intro p hp
      have := (viterbiBest_spec f m).2.2 p hp
      omega
    · exact ih

/-- No path scores more than the DP value at its last cell. -/
theorem pathScore_le_viterbiScore (n : Nat) (k : Int) (e : Nat → Nat → Int) (π : Nat → Nat) (t : Nat)
    (hπ : ∀ s, s ≤ t → π s < n) : pathScore k e π t ≤ viterbiScore n k e t (π t) := by
  induction t with
  | zero => simp [pathScore, viterbiScore]
  | succ t ih =>
    simp only [pathScore, viterbiScore]
    have h1 := ih (fun s hs => hπ s (by omega))
    have h2 := (viterbiBest_spec (fun p => viterbiScore n k e t p - jumpCost k (π (t + 1)) p) n).2.2
      (π t) (hπ t (by omega))
    omega

theorem viterbiTrace_lt (n : Nat) (k : Int) (e : Nat → Nat → Int) (T cT t : Nat) (hn : 1 ≤ n)
    (hc : cT < n) : viterbiTrace n k e T cT t < n := by
  rw [viterbiTrace]
  split
  · have := (viterbiBest_spec (fun p => viterbiScore n k e t p -
      jumpCost k (viterbiTrace n k e T cT (t + 1)) p) n).2.1
    unfold viterbiPrev
    omega
  · exact hc

/-- The back-pointer path from `(T, cT)` scores exactly the DP value at every time up to `T`. -/
theorem pathScore_viterbiTrace (n : Nat) (k : Int) (e : Nat → Nat → Int) (T cT t : Nat) (ht : t ≤ T) :
    pathScore k e (viterbiTrace n k e T cT) t = viterbiScore n k e t (viterbiTrace n k e T cT t) := by
  induction t with
  | zero => simp [pathScore, viterbiScore]
  | succ t ih =>
    have hprev : viterbiTrace n k e T cT t = viterbiPrev n k e t (viterbiTrace n k e T cT (t + 1)) := by
      rw [viterbiTrace]
      split
      · rfl
      · omega
    have h := (viterbiBest_spec (fun p => viterbiScore n k e t p -
      jumpCost k (viterbiTrace n k e T cT (t + 1)) p) n).1
    simp only [pathScore, viterbiScore, ih (by omega)]
    unfold viterbiPrev at hprev
    rw [hprev]
    omega

/-- Theorem 5. Take `n ≥ 1` columns. The path of `viterbi` stays in the columns, its total score is
the best final DP value, and no other path of the same length scores more. So the DP value equals
the best total over all paths, and the back-pointer path reaches it. -/
theorem viterbi_optimal (n : Nat) (k : Int) (e : Nat → Nat → Int) (T : Nat) (hn : 1 ≤ n) :
    (∀ t, viterbi n k e T t < n) ∧
      pathScore k e (viterbi n k e T) T = (viterbiBest (viterbiScore n k e T) n).2 ∧
      ∀ σ : Nat → Nat, (∀ s, s ≤ T → σ s < n) → pathScore k e σ T ≤ pathScore k e (viterbi n k e T) T := by
  have hb := viterbiBest_spec (viterbiScore n k e T) n
  have hc : (viterbiBest (viterbiScore n k e T) n).1 < n := by omega
  have hend : viterbi n k e T T = (viterbiBest (viterbiScore n k e T) n).1 := by
    unfold viterbi
    rw [viterbiTrace]
    split
    · omega
    · rfl
  have hval : pathScore k e (viterbi n k e T) T = (viterbiBest (viterbiScore n k e T) n).2 := by
    unfold viterbi
    rw [pathScore_viterbiTrace n k e T _ T (Nat.le_refl T)]
    rw [← viterbi, hend, hb.1]
  refine ⟨fun t => viterbiTrace_lt n k e T _ t hn hc, hval, fun σ hσ => ?_⟩
  have h1 := pathScore_le_viterbiScore n k e σ T hσ
  have h2 := hb.2.2 (σ T) (hσ T (Nat.le_refl T))
  omega

/-! ## 6. Viterbi in three linear passes (planned Go code)

The planned `viterbi` replaces the inner search over all previous columns with three passes:
`left[c]` (forward), `right[c]` (backward) and one compare. The theorems below prove that in
exact integer arithmetic the three passes give the same back pointer and the same DP value as
the old loop, for every `nc ≥ 1`, every column, every integer `k` and every score.

The proof uses one fact that float64 can break: in exact arithmetic
`jump(c, p) = jump(c - 1, p) - k` for all `p < c` (and `jump(c, p) = jump(c + 1, p) - k` for all
`p > c`). So the best `p < c` for column `c` is the best `p < c` for column `c - 1`, and the
forward pass can reuse `left[c - 1]`. With float64 rounding, the two sides of this equation can
differ in the last bit, so on a near-tie the reused index can differ from the index that the old
loop finds. -/

/-- Models the planned Go code. `jump(c, p) = score[p] - jumpCostPerSemitone*math.Abs(float64(c-p))`
in the planned `viterbi`, with an integer `k`. -/
def viterbiJump (k : Int) (score : Nat → Int) (c p : Nat) : Int := score p - jumpCost k c p

/-- Models the planned Go code. The forward pass:
`left[c] = c; if c > 0 && jump(c, left[c-1]) >= jump(c, c) { left[c] = left[c-1] }`. -/
def viterbiLeft (j : Nat → Nat → Int) : Nat → Nat
  | 0 => 0
  | c + 1 => if j (c + 1) (viterbiLeft j c) ≥ j (c + 1) (c + 1) then viterbiLeft j c else c + 1

/-- Models the planned Go code. The backward pass:
`right[c] = c; if c < nc-1 && jump(c, right[c+1]) > jump(c, c) { right[c] = right[c+1] }`. -/
def viterbiRight (j : Nat → Nat → Int) (nc c : Nat) : Nat :=
  if c + 1 < nc then
    if j c (viterbiRight j nc (c + 1)) > j c c then viterbiRight j nc (c + 1) else c
  else c
termination_by nc - c

/-- Models the planned Go code. `arg := left[c]; if jump(c, right[c]) > jump(c, arg) { arg = right[c] }`. -/
def viterbiArg3 (j : Nat → Nat → Int) (nc c : Nat) : Nat :=
  if j c (viterbiRight j nc c) > j c (viterbiLeft j c) then viterbiRight j nc c else viterbiLeft j c

/-- Proof helper, not Go code. `a` is the smallest index below `n` that reaches the largest `f p`. -/
def IsFirstMax (f : Nat → Int) (n a : Nat) : Prop :=
  a < n ∧ (∀ p, p < n → f p ≤ f a) ∧ (∀ p, p < a → f p < f a)

theorem jumpCost_succ_left (k : Int) (c p : Nat) (h : p ≤ c) :
    jumpCost k (c + 1) p = jumpCost k c p + k := by
  unfold jumpCost
  have : ((((c + 1 : Nat) : Int) - (p : Int)).natAbs : Int) = (((c : Int) - (p : Int)).natAbs : Int) + 1 := by
    omega
  rw [this, Int.mul_add, Int.mul_one]

theorem jumpCost_succ_right (k : Int) (c p : Nat) (h : c + 1 ≤ p) :
    jumpCost k c p = jumpCost k (c + 1) p + k := by
  unfold jumpCost
  have : (((c : Int) - (p : Int)).natAbs : Int) = ((((c + 1 : Nat) : Int) - (p : Int)).natAbs : Int) + 1 := by
    omega
  rw [this, Int.mul_add, Int.mul_one]

/-- The exact-arithmetic fact: moving the column by one changes every jump from the other side by
the same `k`. Float64 rounding can break it. -/
theorem viterbiJump_shift (k : Int) (score : Nat → Int) :
    (∀ c p, p ≤ c → viterbiJump k score (c + 1) p = viterbiJump k score c p - k) ∧
      (∀ c p, c + 1 ≤ p → viterbiJump k score c p = viterbiJump k score (c + 1) p - k) := by
  refine ⟨fun c p h => ?_, fun c p h => ?_⟩
  · unfold viterbiJump
    rw [jumpCost_succ_left k c p h]
    omega
  · unfold viterbiJump
    rw [jumpCost_succ_right k c p h]
    omega

/-- The forward pass gives the smallest index in `[0, c]` that reaches the largest jump. -/
theorem viterbiLeft_spec (j : Nat → Nat → Int) (k : Int)
    (hs : ∀ c p, p ≤ c → j (c + 1) p = j c p - k) (c : Nat) :
    viterbiLeft j c ≤ c ∧ (∀ p, p ≤ c → j c p ≤ j c (viterbiLeft j c)) ∧
      (∀ p, p < viterbiLeft j c → j c p < j c (viterbiLeft j c)) := by
  induction c with
  | zero =>
    refine ⟨Nat.le_refl 0, fun p hp => ?_, fun p hp => ?_⟩
    · have : p = 0 := by omega
      subst this
      exact Int.le_refl _
    · simp [viterbiLeft] at hp
  | succ c ih =>
    obtain ⟨hl, hb, hf⟩ := ih
    have hL := hs c (viterbiLeft j c) hl
    simp only [viterbiLeft]
    split
    · rename_i hge
      refine ⟨by omega, fun p hp => ?_, fun p hp => ?_⟩
      · rcases Nat.lt_or_ge p (c + 1) with hp' | hp'
        · have := hs c p (by omega)
          have := hb p (by omega)
          omega
        · have : p = c + 1 := by omega
          subst this
          omega
      · have := hs c p (by omega)
        have := hf p hp
        omega
    · rename_i hlt
      refine ⟨Nat.le_refl _, fun p hp => ?_, fun p hp => ?_⟩
      · rcases Nat.lt_or_ge p (c + 1) with hp' | hp'
        · have := hs c p (by omega)
          have := hb p (by omega)
          omega
        · have : p = c + 1 := by omega
          subst this
          exact Int.le_refl _
      · have := hs c p (by omega)
        have := hb p (by omega)
        omega

/-- The backward pass gives the smallest index in `[c, nc)` that reaches the largest jump. -/
theorem viterbiRight_spec (j : Nat → Nat → Int) (k : Int)
    (hs : ∀ c p, c + 1 ≤ p → j c p = j (c + 1) p - k) (nc c : Nat) (hc : c < nc) :
    c ≤ viterbiRight j nc c ∧ viterbiRight j nc c < nc ∧
      (∀ p, c ≤ p → p < nc → j c p ≤ j c (viterbiRight j nc c)) ∧
      (∀ p, c ≤ p → p < viterbiRight j nc c → j c p < j c (viterbiRight j nc c)) := by
  rw [viterbiRight]
  split
  · rename_i hnext
    obtain ⟨hr1, hr2, hb, hf⟩ := viterbiRight_spec j k hs nc (c + 1) hnext
    have hR := hs c (viterbiRight j nc (c + 1)) hr1
    split
    · rename_i hgt
      refine ⟨by omega, hr2, fun p hp1 hp2 => ?_, fun p hp1 hp2 => ?_⟩
      · rcases Nat.lt_or_ge c p with hp' | hp'
        · have := hs c p (by omega)
          have := hb p (by omega) hp2
          omega
        · have : p = c := by omega
          subst this
          omega
      · rcases Nat.lt_or_ge c p with hp' | hp'
        · have := hs c p (by omega)
          have := hf p (by omega) hp2
          omega
        · have : p = c := by omega
          subst this
          omega
    · rename_i hle
      refine ⟨Nat.le_refl c, hc, fun p hp1 hp2 => ?_, fun p hp1 hp2 => by omega⟩
      rcases Nat.lt_or_ge c p with hp' | hp'
      · have := hs c p (by omega)
        have := hb p (by omega) hp2
        omega
      · have : p = c := by omega
        subst this
        exact Int.le_refl _
  · refine ⟨Nat.le_refl c, hc, fun p hp1 hp2 => ?_, fun p hp1 hp2 => by omega⟩
    have : p = c := by omega
    subst this
    exact Int.le_refl _
termination_by nc - c

/-- The three passes give the smallest index below `nc` that reaches the largest jump. It needs
only the shift fact, so it holds for every integer `k`. -/
theorem viterbiArg3_isFirstMax (j : Nat → Nat → Int) (k : Int)
    (hl : ∀ c p, p ≤ c → j (c + 1) p = j c p - k) (hr : ∀ c p, c + 1 ≤ p → j c p = j (c + 1) p - k)
    (nc c : Nat) (hc : c < nc) : IsFirstMax (j c) nc (viterbiArg3 j nc c) := by
  obtain ⟨l1, lb, lf⟩ := viterbiLeft_spec j k hl c
  obtain ⟨r1, r2, rb, rf⟩ := viterbiRight_spec j k hr nc c hc
  unfold viterbiArg3
  split
  · rename_i hgt
    refine ⟨r2, fun p hp => ?_, fun p hp => ?_⟩
    · rcases Nat.lt_or_ge p c with hp' | hp'
      · have := lb p (by omega)
        omega
      · exact rb p hp' hp
    · rcases Nat.lt_or_ge p c with hp' | hp'
      · have := lb p (by omega)
        omega
      · exact rf p hp' hp
  · rename_i hle
    refine ⟨by omega, fun p hp => ?_, lf⟩
    rcases Nat.lt_or_ge c p with hp' | hp'
    · have := rb p (by omega) hp
      omega
    · exact lb p hp'

theorem isFirstMax_unique (f g : Nat → Int) (n a b : Nat) (hfg : ∀ p, p < n → f p = g p)
    (ha : IsFirstMax f n a) (hb : IsFirstMax g n b) : a = b := by
  obtain ⟨ha1, ha2, ha3⟩ := ha
  obtain ⟨hb1, hb2, hb3⟩ := hb
  rcases Nat.lt_trichotomy a b with h | h | h
  · have := hb3 a h
    have := ha2 b hb1
    have := hfg a ha1
    have := hfg b hb1
    omega
  · exact h
  · have := ha3 b h
    have := hb2 a ha1
    have := hfg a ha1
    have := hfg b hb1
    omega

theorem viterbiBest_isFirstMax (f : Nat → Int) (n : Nat) (hn : 1 ≤ n) :
    IsFirstMax f n (viterbiBest f n).1 := by
  obtain ⟨h1, h2, h3⟩ := viterbiBest_spec f n
  refine ⟨by omega, fun p hp => h1 ▸ h3 p hp, fun p hp => h1 ▸ viterbiBest_first f n p hp⟩

/-- Theorem 6a. For every `nc ≥ 1`, every column `c < nc`, every integer `k` and every score, the
three passes give the same back pointer as the old loop: the smallest `p` with the largest
`jump(c, p)`. -/
theorem viterbiArg3_eq_viterbiBest (k : Int) (score : Nat → Int) (nc c : Nat) (hn : 1 ≤ nc)
    (hc : c < nc) :
    viterbiArg3 (viterbiJump k score) nc c = (viterbiBest (viterbiJump k score c) nc).1 :=
  isFirstMax_unique _ _ nc _ _ (fun _ _ => rfl)
    (viterbiArg3_isFirstMax _ k (viterbiJump_shift k score).1 (viterbiJump_shift k score).2 nc c hc)
    (viterbiBest_isFirstMax _ nc hn)

/-- Models the planned Go code. `score` after time `t`: `next[c] = jump(c, arg) + row[c]` with `arg`
from the three passes. -/
def viterbiScore3 (n : Nat) (k : Int) (e : Nat → Nat → Int) : Nat → Nat → Int
  | 0 => e 0
  | t + 1 => fun c =>
    viterbiJump k (viterbiScore3 n k e t) c (viterbiArg3 (viterbiJump k (viterbiScore3 n k e t)) n c) + e (t + 1) c

/-- Models the planned Go code. `bestPrev[(t+1)*nc+c] = uint8(arg)` with `arg` from the three passes. -/
def viterbiPrev3 (n : Nat) (k : Int) (e : Nat → Nat → Int) (t c : Nat) : Nat :=
  viterbiArg3 (viterbiJump k (viterbiScore3 n k e t)) n c

theorem viterbiBest_congr (f g : Nat → Int) (n m : Nat) (hn : 1 ≤ n) (hm : m ≤ n)
    (hfg : ∀ p, p < n → f p = g p) : viterbiBest f m = viterbiBest g m := by
  induction m with
  | zero => simp [viterbiBest, hfg 0 (by omega)]
  | succ m ih =>
    simp only [viterbiBest, ih (by omega), hfg m (by omega)]

/-- Theorem 6b. The DP values and the back pointers of the three passes equal those of the old loop,
at every time and in every column. -/
theorem viterbiScore3_eq (n : Nat) (k : Int) (e : Nat → Nat → Int) (hn : 1 ≤ n) (t : Nat) :
    ∀ c, c < n → viterbiScore3 n k e t c = viterbiScore n k e t c ∧
      viterbiPrev3 n k e t c = viterbiPrev n k e t c := by
  induction t with
  | zero =>
    intro c hc
    refine ⟨rfl, ?_⟩
    unfold viterbiPrev3 viterbiPrev
    exact isFirstMax_unique _ _ n _ _
      (fun p hp => by simp only [viterbiJump, viterbiScore3, viterbiScore])
      (viterbiArg3_isFirstMax _ k (viterbiJump_shift k _).1 (viterbiJump_shift k _).2 n c hc)
      (viterbiBest_isFirstMax _ n hn)
  | succ t ih =>
    have hjump : ∀ c p, p < n →
        viterbiJump k (viterbiScore3 n k e t) c p = viterbiScore n k e t p - jumpCost k c p := by
      intro c p hp
      simp only [viterbiJump, (ih p hp).1]
    have harg : ∀ c, c < n → viterbiArg3 (viterbiJump k (viterbiScore3 n k e t)) n c =
        (viterbiBest (fun p => viterbiScore n k e t p - jumpCost k c p) n).1 := fun c hc =>
      isFirstMax_unique _ _ n _ _ (hjump c)
        (viterbiArg3_isFirstMax _ k (viterbiJump_shift k _).1 (viterbiJump_shift k _).2 n c hc)
        (viterbiBest_isFirstMax _ n hn)
    have hscore : ∀ c, c < n → viterbiScore3 n k e (t + 1) c = viterbiScore n k e (t + 1) c := by
      intro c hc
      have hb := (viterbiBest_spec (fun p => viterbiScore n k e t p - jumpCost k c p) n).2.1
      simp only [viterbiScore3, viterbiScore, harg c hc,
        (viterbiBest_spec (fun p => viterbiScore n k e t p - jumpCost k c p) n).1]
      rw [hjump c _ (by omega)]
    intro c hc
    refine ⟨hscore c hc, ?_⟩
    unfold viterbiPrev3 viterbiPrev
    exact isFirstMax_unique _ _ n _ _
      (fun p hp => by simp only [viterbiJump, hscore p hp])
      (viterbiArg3_isFirstMax _ k (viterbiJump_shift k _).1 (viterbiJump_shift k _).2 n c hc)
      (viterbiBest_isFirstMax _ n hn)

/-- Models the planned Go code. The back-pointer loop over `bestPrev` of the three passes. -/
def viterbiTrace3 (n : Nat) (k : Int) (e : Nat → Nat → Int) (T cT t : Nat) : Nat :=
  if t < T then viterbiPrev3 n k e t (viterbiTrace3 n k e T cT (t + 1)) else cT
termination_by T - t

/-- Models the planned Go code. The planned `viterbi`: the first column with the highest final score,
then the back-pointer loop. -/
def viterbi3 (n : Nat) (k : Int) (e : Nat → Nat → Int) (T : Nat) : Nat → Nat :=
  viterbiTrace3 n k e T (viterbiBest (viterbiScore3 n k e T) n).1

theorem viterbiTrace3_eq (n : Nat) (k : Int) (e : Nat → Nat → Int) (hn : 1 ≤ n) (T cT t : Nat)
    (hc : cT < n) : viterbiTrace3 n k e T cT t = viterbiTrace n k e T cT t := by
  rw [viterbiTrace3, viterbiTrace]
  split
  · rw [viterbiTrace3_eq n k e hn T cT (t + 1) hc]
    exact (viterbiScore3_eq n k e hn t _ (viterbiTrace_lt n k e T cT (t + 1) hn hc)).2
  · rfl
termination_by T - t

/-- Theorem 6c. The planned `viterbi` gives the same path as the old one, so `viterbi_optimal` holds
for it too. -/
theorem viterbi3_eq_viterbi (n : Nat) (k : Int) (e : Nat → Nat → Int) (T : Nat) (hn : 1 ≤ n) :
    viterbi3 n k e T = viterbi n k e T := by
  have hpick : viterbiBest (viterbiScore3 n k e T) n = viterbiBest (viterbiScore n k e T) n :=
    viterbiBest_congr _ _ n n hn (Nat.le_refl n) (fun p hp => (viterbiScore3_eq n k e hn T p hp).1)
  have hc : (viterbiBest (viterbiScore n k e T) n).1 < n := by
    have := (viterbiBest_spec (viterbiScore n k e T) n).2.1
    omega
  funext t
  unfold viterbi3 viterbi
  rw [hpick]
  exact viterbiTrace3_eq n k e hn T _ t hc

/-! ## 7. Test vectors

`lean --run docs/lean/Piezotone.lean`, from the repository root, writes the outputs of the model
definitions above for fixed inputs. Go tests replay them against the Go code. The inputs are
exhaustive grids in small ranges around the boundaries of each function. -/

/-- Models the current Go code. `MIDIIndex` in `opendisplay/opendisplay.go`. -/
def MIDIIndex (m : Int) : Int := 2 * m - 18

/-- Models the current Go code. `folded` of `octaverule.Move` with the `Range` of
`shiftIntoRange`: the notes that move again after the shift of the melody. -/
def opendisplay.folded (shift : Int) (xs : List Int) : Nat :=
  (xs.filter fun x => opendisplay.octavesInto (x + indexesPerOctave * shift) != 0).length

/-- Models the current Go code. `folded` of `octaverule.Move` with the `Range` of
`moveIntoRange`. -/
def rtttl.folded (shift : Int) (ms : List Int) : Nat :=
  (ms.filter fun m => rtttl.octavesInto (m + 12 * shift) != 0).length

/-- Test vector helper, not Go code. A JSON array of integers. -/
def jsonInts (xs : List Int) : String := "[" ++ ",".intercalate (xs.map toString) ++ "]"

/-- Test vector helper, not Go code. A JSON object; each value is JSON text. -/
def jsonObj (fields : List (String × String)) : String :=
  "{" ++ ",".intercalate (fields.map fun (k, v) => "\"" ++ k ++ "\":" ++ v) ++ "}"

/-- Test vector helper, not Go code. Every list of length `n` with elements from `xs`. -/
def tuples {α : Type} (xs : List α) : Nat → List (List α)
  | 0 => [[]]
  | n + 1 => xs.flatMap fun x => (tuples xs n).map (x :: ·)

/-- Test vector helper, not Go code. The integers `lo` to `hi`. -/
def ints (lo hi : Int) : List Int := (List.range (hi - lo + 1).toNat).map fun i => lo + Int.ofNat i

/-- Test vector, `Fit`: pitched notes `(midi, ms)` and the shift, the fold count and the index
of each note after `shiftIntoRange`. -/
def fitOctaveVector (notes : List (Int × Int)) : String :=
  let xs := notes.map fun n => MIDIIndex n.1
  let shift := opendisplay.shiftIntoRangeOctaves (weightedMedian (notes.map fun n => (MIDIIndex n.1, n.2)))
  jsonObj [("kind", "\"octave\""), ("midi", jsonInts (notes.map (·.1))),
    ("ms", jsonInts (notes.map (·.2))), ("shift", toString shift),
    ("folded", toString (opendisplay.folded shift xs)),
    ("index", jsonInts (xs.map (opendisplay.shiftIntoRangeNote shift)))]

/-- Test vector, `Fit`: note lengths in ms and their lengths on the 5 ms grid (`onGridMS`). -/
def fitGridVector (ds : List Int) : String :=
  jsonObj [("kind", "\"grid\""), ("ms", jsonInts ds), ("grid", jsonInts (onGridMS 0 0 ds))]

/-- Test vector, `Fit`: the length of one note in ms and its pieces (`splitAndCutPieces`). -/
def fitSplitVector (ms : Int) : String :=
  jsonObj [("kind", "\"split\""), ("note", toString ms), ("pieces", jsonInts (splitAndCutPieces ms))]

/-- Test vector, `Encode`: pitched notes `(midi, ms)` and the shift, the fold count and the
MIDI key of each note after `moveIntoRange`. -/
def encodeVector (notes : List (Int × Int)) : String :=
  let ms := notes.map (·.1)
  let shift := rtttl.bestOctaveShift (weightedMedian notes)
  jsonObj [("midi", jsonInts ms), ("ms", jsonInts (notes.map (·.2))), ("shift", toString shift),
    ("folded", toString (rtttl.folded shift ms)), ("key", jsonInts (ms.map (rtttl.encodeNote shift)))]

/-- Test vector, `viterbi`: `nc` columns, the rows of values `m`, the path, its score and the
number of paths with that score. Go gets the values `m * scale` and a jump cost of 0.15 per
semitone; the model gets the integer values `unit * m` and a jump cost `k`, with
`scale / unit = 0.15 / k`. -/
def viterbiVector (scale : String) (unit k : Int) (nc : Nat) (rows : List (List Int)) : String :=
  let e := fun (t c : Nat) => unit * (rows.getD t []).getD c 0
  let T := rows.length - 1
  let path := (List.range rows.length).map (viterbi nc k e T)
  let score := fun (p : List Nat) => pathScore k e (fun t => p.getD t 0) T
  let optimal := (tuples (List.range nc) rows.length).filter fun p => score p == score path
  jsonObj [("scale", scale), ("unit", toString unit), ("k", toString k), ("nc", toString nc),
    ("values", "[" ++ ",".intercalate (rows.map jsonInts) ++ "]"),
    ("path", jsonInts (path.map Int.ofNat)), ("score", toString (score path)),
    ("optimal", toString optimal.length)]

/-- Test vector helper, not Go code. The text of a JSON Lines file. -/
def jsonLines (xs : List String) : String := String.join (xs.map (· ++ "\n"))

/-- Test vector helper, not Go code. The vectors of `Fit`. The octave notes are in range,
1 or 2 octaves out (MIDI 67 and 56, 127 and 139), or far out. -/
def fitVectors : List String :=
  let single := ((ints (-2) 140).filter (· != -1) ++ [-1000000, 1000000]).map fun m => [(m, 5)]
  let s := [0, 56, 67, 68, 126, 127]
  let pairs := (tuples s 2).flatMap fun ms => (tuples [5, 10] 2).map fun ws => ms.zip ws
  let triples := (tuples s 3).map fun ms => ms.map fun m => (m, 5)
  let splits := (ints 1 10 ++ ints 250 260 ++ ints 505 515 ++ ints 760 770).map (5 * ·)
  (single ++ pairs ++ triples).map fitOctaveVector
    ++ ((List.range 3).flatMap fun n => tuples (ints 0 7) (n + 1)).map fitGridVector
    ++ splits.map fitSplitVector

/-- Test vector helper, not Go code. The vectors of `Encode`. The notes are in range, 1 or 2
octaves out (MIDI 59 and 47, 108 and 120), or far out. -/
def encodeVectors : List String :=
  let single := ((ints (-2) 130).filter (· != -1) ++ [-1000000, 1000000]).map fun m => [(m, 100)]
  let s := [0, 48, 59, 60, 107, 108]
  let pairs := (tuples s 2).flatMap fun ms => (tuples [100, 200] 2).map fun ws => ms.zip ws
  let triples := (tuples s 3).map fun ms => ms.map fun m => (m, 100)
  (single ++ pairs ++ triples).map encodeVector

/-- Test vector helper, not Go code. The vectors of `viterbi`, on 1 to 3 columns. First, every
grid of 1 to 3 rows with the values 0 and 1/8: a value step is smaller than a jump of one
semitone. Then every grid of 2 rows with values in units of the jump cost, 0 or 1 in the first
row and 0 to 2 in the second: many paths tie. With 2 rows and these values, each float64 score
in Go is its exact score, rounded once, so Go sees the same ties. -/
def viterbiVectors : List String :=
  ((List.range 3).flatMap fun r => (List.range 3).flatMap fun c =>
    (tuples (tuples [0, 1] (c + 1)) (r + 1)).map (viterbiVector "0.125" 5 6 (c + 1)))
  ++ (List.range 3).flatMap fun c =>
    ((tuples [0, 1] (c + 1)).flatMap fun r0 => (tuples [0, 1, 2] (c + 1)).map fun r1 => [r0, r1]).map
      (viterbiVector "0.15" 1 1 (c + 1))

end Piezotone

/-- Writes the test vectors of section 7 into the testdata folders of the Go packages. -/
def main : IO Unit := do
  IO.FS.writeFile "opendisplay/testdata/lean-fit.jsonl" (Piezotone.jsonLines Piezotone.fitVectors)
  IO.FS.writeFile "rtttl/testdata/lean-encode.jsonl" (Piezotone.jsonLines Piezotone.encodeVectors)
  IO.FS.writeFile "testdata/lean-viterbi.jsonl" (Piezotone.jsonLines Piezotone.viterbiVectors)
