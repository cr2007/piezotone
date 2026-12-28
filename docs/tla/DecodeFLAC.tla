----------------------------- MODULE DecodeFLAC -----------------------------
(* decodeFLAC in decode.go. The environment is flac.New and ParseNext of     *)
(* github.com/mewkiz/flac v1.0.14. Each call returns any value in a small    *)
(* domain. Promises limits the values to what the library promises.         *)
(* Bytes is the length of the input. A frame is the sample count of each     *)
(* subframe. A frame has a rate of its own, or 0 for the rate of the stream. *)
(* CapPerHz stands for 30 min and LimitRate for 48000 Hz.          *)
(* The recover in Decode turns a library panic into the end state            *)
(* badFile. SamplesBounded: at any rate, the loop holds at most one frame    *)
(* past the limit at LimitRate.                                              *)
EXTENDS Integers, Sequences

CONSTANTS Bytes, MaxCh, MaxK, Rates, CapPerHz, LimitRate, Promises

Max(a, b) == IF a > b THEN a ELSE b
Min(a, b) == IF a < b THEN a ELSE b
Cap(r) == CapPerHz * Min(r, LimitRate)
Samples(id, n) == [i \in 1..n |-> id]

Keeps(p) == p \in Promises

StreamRates == IF Keeps("RatePositive") THEN Rates ELSE {0} \cup Rates
Subframes == IF Keeps("EqualSubframes")
             THEN UNION {[1..c -> {k}] : c \in 1..MaxCh, k \in 0..MaxK}
             ELSE UNION {[1..c -> 0..MaxK] : c \in 0..MaxCh}
UsedOf(left) == IF Keeps("Progress") THEN 1..left ELSE 0..left

RECURSIVE MaxOf(_)
MaxOf(s) == IF s = <<>> THEN 0 ELSE Max(Head(s), MaxOf(Tail(s)))

FirstSubframeOK(f) == Len(f) >= 1
IndexOK(f) == \A j \in 1..Len(f) : f[j] >= f[1]

VARIABLES pc, left, rate, out, got, calls, result, panic, last, frameRates
vars == <<pc, left, rate, out, got, calls, result, panic, last, frameRates>>

Init ==
    /\ pc = "open" /\ left = Bytes /\ rate = 0 /\ out = <<>> /\ got = <<>>
    /\ calls = 0 /\ result = "none" /\ panic = "none" /\ last = <<>>
    /\ frameRates = {}

Stop(res) == pc' = "done" /\ result' = res

Open ==
    /\ pc = "open"
    /\ \/ Stop("newError") /\ UNCHANGED rate
       \/ Stop("badBits") /\ UNCHANGED rate
       \/ Stop("badFile") /\ UNCHANGED rate
       \/ pc' = "loop" /\ result' = "none" /\ rate' \in StreamRates
    /\ UNCHANGED <<left, out, got, calls, panic, last, frameRates>>

Frame(f, used, r) ==
    LET o2 == out \o Samples(calls + 1, IF Len(f) >= 1 THEN f[1] ELSE 0)
    IN
    /\ left' = left - used
    /\ got' = got \o Samples(calls + 1, MaxOf(f))
    /\ frameRates' = IF r = 0 THEN frameRates ELSE frameRates \cup {r}
    /\ IF r # 0 /\ r # rate THEN Stop("rateChange") /\ UNCHANGED <<out, panic, last>>
       ELSE IF ~FirstSubframeOK(f) THEN Stop("panic") /\ panic' = "subframe0" /\ last' = f
                                   /\ UNCHANGED out
       ELSE IF ~IndexOK(f) THEN Stop("panic") /\ panic' = "subframeIndex" /\ last' = f
                                /\ UNCHANGED out
       ELSE IF Len(o2) > Cap(rate) THEN Stop("tooLong") /\ out' = o2
                                        /\ UNCHANGED <<panic, last>>
       ELSE out' = o2 /\ UNCHANGED <<pc, result, panic, last>>

ParseNext ==
    /\ pc = "loop"
    /\ calls' = calls + 1
    /\ UNCHANGED rate
    /\ \/ Stop("ok") /\ UNCHANGED <<left, out, got, panic, last, frameRates>>
       \/ Stop("libError") /\ UNCHANGED <<left, out, got, panic, last, frameRates>>
       \/ Stop("badFile") /\ UNCHANGED <<left, out, got, panic, last, frameRates>>
       \/ \E f \in Subframes, used \in UsedOf(left), r \in {0} \cup Rates : Frame(f, used, r)

Terminated == pc = "done" /\ UNCHANGED vars

Next == Open \/ ParseNext \/ Terminated
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)

BoundedSteps == calls <= Bytes + 1

FirstSubframeExists == panic # "subframe0"

SubframeIndexInBounds == panic # "subframeIndex"

DataKept == result = "ok" => out = got

CapHolds == /\ result = "ok" => Len(out) <= Cap(rate)
            /\ result = "tooLong" => Len(out) > Cap(rate)

RateKnown == result \in {"ok", "tooLong"} => rate > 0

OneRate == result = "ok" => frameRates \subseteq {rate}

SamplesBounded == Len(out) <= CapPerHz * LimitRate + MaxK

Termination == <>(pc = "done")
=============================================================================
