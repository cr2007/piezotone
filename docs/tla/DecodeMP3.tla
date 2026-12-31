----------------------------- MODULE DecodeMP3 -----------------------------
(* The loop of decodeMP3 in decode.go. For a plain stream it stops at the   *)
(* first samples: decodePlainMP3 gives the same samples (docs/adr/0004).    *)
(* The environment is DecodeFrame of                                        *)
(* github.com/tphakala/go-mp3 v0.6.0. Each call returns any value in a      *)
(* small domain. Promises limits the values to what the library promises.  *)
(* Err "nil" stands for nil and ErrUnsupported: the loop treats them alike. *)
(* Bytes is len(b) after the ID3v1 cut. CapPerHz stands for 30 min and     *)
(* LimitRate for 48000 Hz in tooLong. The recover in Decode turns a         *)
(* library panic into the end state badFile.                                *)
EXTENDS Integers, Sequences

CONSTANTS Bytes, MaxN, Rates, CapPerHz, LimitRate, Promises

PcmLen == 2 * MaxN
Min(a, b) == IF a < b THEN a ELSE b
Cap(r) == CapPerHz * Min(r, LimitRate)
Samples(id, n) == [i \in 1..n |-> id]

Trim(o, skip, pad) ==
    LET a == SubSeq(o, Min(skip, Len(o)) + 1, Len(o))
    IN SubSeq(a, 1, Len(a) - Min(pad, Len(a)))

Keeps(p) == p \in Promises

FrameBytesOf(left) == IF Keeps("FrameBounds") THEN 1..left ELSE -1..left + 1
OffsetsOf(left, fb) == IF Keeps("FrameBounds") THEN 0..fb ELSE -1..left + 1
Counts == IF Keeps("Samples") THEN 0..MaxN ELSE -1..MaxN
ChannelsOf(n) == IF n = 0 THEN {0} ELSE IF Keeps("Samples") THEN {1, 2} ELSE 0..3
RatesOf(n) == IF n = 0 THEN {0} ELSE IF Keeps("RatePositive") THEN Rates ELSE {0} \cup Rates
Errors == IF Keeps("OnlyUnsupported") THEN {"nil"} ELSE {"nil", "other"}

NoTag == [tag |-> FALSE, skip |-> 0, pad |-> 0]
LameTags == {NoTag} \cup [tag : {TRUE}, skip : 0..2, pad : 0..2]
TagsOf(n, first) == IF n # 0 /\ first THEN LameTags ELSE {NoTag}

FrameSliceOK(f, left) == 0 <= f.off /\ f.off <= f.fb /\ f.fb <= left
PcmSliceOK(f) == 0 <= f.n * f.ch /\ f.n * f.ch <= PcmLen
MonoOK(f) == f.ch >= 1

VARIABLES pc, pos, rate, skip, pad, out, calls, frames, result, panic, last
vars == <<pc, pos, rate, skip, pad, out, calls, frames, result, panic, last>>

Init ==
    /\ pc = IF Bytes > 0 THEN "loop" ELSE "done"
    /\ pos = 0 /\ rate = 0 /\ skip = 0 /\ pad = 0 /\ out = <<>>
    /\ calls = 0 /\ frames = <<>> /\ panic = "none" /\ last = <<>>
    /\ result = IF Bytes > 0 THEN "none" ELSE "noFrames"

Exit(p, r, s, d, o) ==
    /\ pc' = "done" /\ pos' = p /\ rate' = r /\ skip' = s /\ pad' = d
    /\ IF r = 0 THEN result' = "noFrames" /\ out' = o
                ELSE result' = "ok" /\ out' = Trim(o, s, d)
    /\ UNCHANGED <<panic, last>>

Continue(p, r, s, d, o) ==
    IF p < Bytes
    THEN /\ pos' = p /\ rate' = r /\ skip' = s /\ pad' = d /\ out' = o
         /\ UNCHANGED <<pc, result, panic, last>>
    ELSE Exit(p, r, s, d, o)

Stop(res, r, o) ==
    /\ pc' = "done" /\ result' = res /\ rate' = r /\ out' = o
    /\ UNCHANGED <<pos, skip, pad, panic, last>>

Panic(why, f) ==
    /\ pc' = "done" /\ result' = "panic" /\ panic' = why /\ last' = f
    /\ UNCHANGED <<pos, rate, skip, pad, out>>

Body(f) ==
    LET left  == Bytes - pos
        p2    == pos + f.fb
        first == rate = 0
        s2    == IF first THEN f.skip ELSE skip
        d2    == IF first THEN f.pad ELSE pad
        o2    == out \o Samples(calls + 1, f.n)
    IN
    /\ frames' = IF f.n > 0
                 THEN Append(frames, [id |-> calls + 1, n |-> f.n, rate |-> f.rate,
                                      tag |-> f.tag, skip |-> f.skip, pad |-> f.pad])
                 ELSE frames
    /\ IF f.err = "other" THEN Stop("libError", rate, out)
       ELSE IF f.fb = 0 THEN Exit(pos, rate, skip, pad, out)
       ELSE IF ~FrameSliceOK(f, left) THEN Panic("frameSlice", f)
       ELSE IF f.n = 0 THEN Continue(p2, rate, skip, pad, out)
       ELSE IF first /\ f.tag THEN Continue(p2, f.rate, s2, d2, out)
       ELSE IF rate # 0 /\ f.rate # rate THEN Stop("rateChange", rate, out)
       ELSE IF ~PcmSliceOK(f) THEN Panic("pcmSlice", f)
       ELSE IF ~MonoOK(f) THEN Panic("monoDivide", f)
       ELSE IF Len(o2) > Cap(f.rate) THEN Stop("tooLong", f.rate, o2)
       ELSE Continue(p2, f.rate, s2, d2, o2)

DecodeFrame ==
    /\ pc = "loop"
    /\ calls' = calls + 1
    /\ \/ Stop("badFile", rate, out) /\ UNCHANGED frames
       \/ \E fb \in FrameBytesOf(Bytes - pos), n \in Counts, err \in Errors :
          \E off \in OffsetsOf(Bytes - pos, fb), ch \in ChannelsOf(n), r \in RatesOf(n),
             t \in TagsOf(n, rate = 0) :
             Body([n |-> n, ch |-> ch, rate |-> r, off |-> off, fb |-> fb, err |-> err,
                   tag |-> t.tag, skip |-> t.skip, pad |-> t.pad])

Terminated == pc = "done" /\ UNCHANGED vars

Next == DecodeFrame \/ Terminated
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)

RECURSIVE Flat(_)
Flat(fs) == IF fs = <<>> THEN <<>>
            ELSE Samples(Head(fs).id, Head(fs).n) \o Flat(Tail(fs))

Want == IF frames # <<>> /\ frames[1].tag
        THEN Trim(Flat(Tail(frames)), frames[1].skip, frames[1].pad)
        ELSE Flat(frames)

BoundedSteps == calls <= Bytes

FrameSliceInBounds == panic # "frameSlice"

PcmSliceInBounds == panic # "pcmSlice"

MonoChannels == panic # "monoDivide"

DataKept == result = "ok" => out = Want

CapHolds == /\ result = "ok" => Len(out) <= Cap(rate)
            /\ result = "tooLong" => Len(out) > Cap(rate)

RateKnown == result \in {"ok", "tooLong"} => rate > 0

OneRate == result = "ok" => \A i \in 1..Len(frames) : frames[i].rate = rate

Termination == <>(pc = "done")
=============================================================================
