------------------------------ MODULE Stream ------------------------------
(* The FromPCM stages of pitch.go as a stream over frames. Frames arrive    *)
(* one at a time. Each stage gives the output of frame i, in frame order,   *)
(* when all frames that this output needs have arrived. need[s] is the      *)
(* largest number of frames that stage s must hold at one time. A frame is  *)
(* "v" (voiced, in a note) or "r". An input has at most 2 changes between   *)
(* "v" and "r". Window stages need frames i - back .. i + ahead. Frame      *)
(* lengths at 10 ms: MinF 6 (-min-note 60), SnapF 8 and ScoopF 8 (80 ms).   *)
EXTENDS Integers, FiniteSets

CONSTANTS N

MinF == 6
SnapF == 8
ScoopF == 8

Window == [salience |-> <<0, 0>>, shortLogSpec |-> <<0, 0>>, median5 |-> <<2, 2>>,
           segment |-> <<0, MinF - 1>>, onsetPeaksLocal |-> <<11, 10>>,
           drumOnsetsLocal |-> <<19, 18>>, splitRepeatsFrames |-> <<3, MinF - 1>>,
           absorbScoops |-> <<0, 3 * ScoopF - 1>>, snapStarts |-> <<0, SnapF>>]

Kind == [viterbi |-> "run", splitRepeatsSteps |-> "step", fixSpikes |-> "nextNote",
         silenceFloor |-> "all", onsetTop |-> "all", drumRange |-> "all"]

Stages == DOMAIN Window \cup DOMAIN Kind
K(s) == Window[s][1] + Window[s][2] + 1
Max(a, b) == IF a > b THEN a ELSE b
Min(a, b) == IF a < b THEN a ELSE b

Cuts == {{}} \cup {{c} : c \in 2..N} \cup {{c, d} : c \in 2..N, d \in 2..N}
Flip(x) == IF x = "v" THEN "r" ELSE "v"
Input(first, cuts) ==
    [i \in 1..N |-> IF Cardinality({c \in cuts : c <= i}) % 2 = 0 THEN first ELSE Flip(first)]

RECURSIVE RunLo(_, _), RunHi(_, _)
RunLo(in, i) == IF i = 1 \/ in[i - 1] # in[i] THEN i ELSE RunLo(in, i - 1)
RunHi(in, i) == IF i = N \/ in[i + 1] # in[i] THEN i ELSE RunHi(in, i + 1)
NextNote(in, i) ==
    LET later == {j \in RunHi(in, i) + 1..N : in[j] = "v"}
    IN IF later = {} THEN N ELSE CHOOSE j \in later : \A x \in later : j <= x

VARIABLES in, lo, hi, nx, t, e, need
vars == <<in, lo, hi, nx, t, e, need>>

DepLo(s, i) ==
    IF s \in DOMAIN Window THEN Max(1, i - Window[s][1])
    ELSE CASE Kind[s] = "run" -> IF in[i] = "v" THEN lo[i] ELSE i
           [] Kind[s] = "step" -> lo[i]
           [] Kind[s] = "nextNote" -> i
           [] Kind[s] = "all" -> 1

DepHi(s, i) ==
    IF s \in DOMAIN Window THEN Min(N, i + Window[s][2])
    ELSE CASE Kind[s] = "run" -> IF in[i] = "v" THEN hi[i] ELSE i
           [] Kind[s] = "step" -> hi[i]
           [] Kind[s] = "nextNote" -> IF in[i] = "v" THEN nx[i] ELSE i
           [] Kind[s] = "all" -> N

Init ==
    /\ \E first \in {"v", "r"}, cuts \in Cuts : in = Input(first, cuts)
    /\ lo = [i \in 1..N |-> RunLo(in, i)]
    /\ hi = [i \in 1..N |-> RunHi(in, i)]
    /\ nx = [i \in 1..N |-> NextNote(in, i)]
    /\ t = 0 /\ e = [s \in Stages |-> 0] /\ need = [s \in Stages |-> 0]

Emitted(s, now) ==
    LET waiting == {i \in e[s] + 1..now : DepHi(s, i) > now}
    IN IF waiting = {} THEN now ELSE (CHOOSE i \in waiting : \A x \in waiting : i <= x) - 1

Arrive ==
    /\ t < N
    /\ t' = t + 1
    /\ e' = [s \in Stages |-> Emitted(s, t + 1)]
    /\ need' = [s \in Stages |-> IF e[s] < t + 1 THEN Max(need[s], t + 1 - DepLo(s, e[s] + 1) + 1)
                                                ELSE need[s]]
    /\ UNCHANGED <<in, lo, hi, nx>>

Terminated == t = N /\ UNCHANGED vars

Next == Arrive \/ Terminated
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)

AllEmitted == t = N => \A s \in Stages : e[s] = N

WindowStagesWithinK == \A s \in DOMAIN Window : need[s] <= K(s)

SmallestK == t = N => \A s \in DOMAIN Window : need[s] = K(s)

GlobalNeedsAll == t = N => \A s \in {"silenceFloor", "onsetTop", "drumRange"} : need[s] = N

LongRunNeedsAll ==
    t = N /\ (\A i \in 1..N : in[i] = "v")
        => need["viterbi"] = N /\ need["splitRepeatsSteps"] = N

LongRestNeedsAll ==
    t = N /\ in[1] = "v" /\ (\A i \in 2..N : in[i] = "r") => need["fixSpikes"] = N

Termination == <>(t = N)
=============================================================================
