----------------------------- MODULE DecodeOgg -----------------------------
(* decodeOgg in decode.go. The environment is NewReader and Reader.Read of  *)
(* github.com/jfreymuth/oggvorbis v1.0.6. Each call returns any value in a  *)
(* small domain. Promises limits the values to what the library promises.  *)
(* BufFrames stands for the 4096 frames of buf. CapPerHz stands for 30 min *)
(* and LimitRate for 48000 Hz. The order of the checks after a read is the  *)
(* order of the Go switch. FullCh stands for fullLengthChannels: ChCap is   *)
(* the limit for more channels. The recover in Decode turns a library      *)
(* panic into the end state badFile. A library call that never returns is  *)
(* not in the model (GitHub issue 28). Each read is mixed down at once: s   *)
(* holds mono frames, got holds every value that the library returned.     *)
EXTENDS Integers, Sequences

CONSTANTS MaxCh, FullCh, BufFrames, Rates, CapPerHz, LimitRate, Promises

Min(a, b) == IF a < b THEN a ELSE b
Cap(r) == CapPerHz * Min(r, LimitRate)
ChCap(r, c) == (Cap(r) * FullCh) \div (IF c > FullCh THEN c ELSE FullCh)
Samples(id, n) == [i \in 1..n |-> id]
MaxRate == CHOOSE r \in Rates : \A x \in Rates : x <= r

Keeps(p) == p \in Promises

StreamChannels == IF Keeps("ChannelsPositive") THEN 1..MaxCh ELSE 0..MaxCh
StreamRates == {0} \cup Rates
Counts(c) == IF Keeps("ReadBounds")
             THEN {n \in 0..BufFrames * c : c = 0 \/ n % c = 0}
             ELSE -1..BufFrames * c + 1
ErrorsOf(n) == IF Keeps("NoEmptyRead") /\ n = 0 THEN {"eof", "other"}
               ELSE {"nil", "eof", "other"}

VARIABLES pc, ch, rate, s, got, calls, result, panic, last
vars == <<pc, ch, rate, s, got, calls, result, panic, last>>

BufSliceOK(n) == 0 <= n /\ n <= BufFrames * ch
DivideOK == ch # 0

Init ==
    /\ pc = "open" /\ ch = 0 /\ rate = 0 /\ s = <<>> /\ got = <<>>
    /\ calls = 0 /\ result = "none" /\ panic = "none" /\ last = 0

Stop(res) == pc' = "done" /\ result' = res

Open ==
    /\ pc = "open"
    /\ \/ Stop("newError") /\ UNCHANGED <<ch, rate>>
       \/ Stop("badFile") /\ UNCHANGED <<ch, rate>>
       \/ \E c \in StreamChannels, r \in StreamRates :
             /\ ch' = c /\ rate' = r
             /\ IF r <= 0 THEN Stop("rateError") ELSE pc' = "loop" /\ result' = "none"
    /\ UNCHANGED <<s, got, calls, panic, last>>

Panic(why, n) == Stop("panic") /\ panic' = why /\ last' = n

Body(n, err) ==
    IF ~BufSliceOK(n) THEN Panic("bufSlice", n) /\ UNCHANGED <<s, got>>
    ELSE IF ~DivideOK THEN Panic("divide", n) /\ UNCHANGED <<s, got>>
    ELSE LET s2 == s \o Samples(calls + 1, n \div ch)
         IN /\ s' = s2
            /\ got' = got \o Samples(calls + 1, n)
            /\ IF Len(s2) > Cap(rate) THEN Stop("tooLong") /\ UNCHANGED <<panic, last>>
               ELSE IF Len(s2) > ChCap(rate, ch) THEN Stop("tooManyChannels") /\ UNCHANGED <<panic, last>>
               ELSE IF err = "eof" THEN Stop("ok") /\ UNCHANGED <<panic, last>>
               ELSE IF err = "other" THEN Stop("libError") /\ UNCHANGED <<panic, last>>
               ELSE IF n = 0 THEN Stop("noProgress") /\ UNCHANGED <<panic, last>>
               ELSE UNCHANGED <<pc, result, panic, last>>

Read ==
    /\ pc = "loop"
    /\ calls' = calls + 1
    /\ UNCHANGED <<ch, rate>>
    /\ \/ Stop("badFile") /\ UNCHANGED <<s, got, panic, last>>
       \/ \E n \in Counts(ch) : \E err \in ErrorsOf(n) : Body(n, err)

Terminated == pc = "done" /\ UNCHANGED vars

Next == Open \/ Read \/ Terminated
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)

BoundedSteps == calls <= (Cap(MaxRate) + 1) * MaxCh + 1

BufSliceInBounds == panic # "bufSlice"

ChannelsNotZero == panic # "divide"

DataKept == result = "ok" => Len(s) * ch = Len(got)

CapHolds == /\ result = "ok" => Len(s) <= Cap(rate)
            /\ result = "tooLong" => Len(s) > Cap(rate)

WorkBounded == Len(got) <= CapPerHz * LimitRate * FullCh + BufFrames * MaxCh

RateKnown == result \in {"ok", "tooLong", "tooManyChannels"} => rate > 0

Termination == <>(pc = "done")
=============================================================================
