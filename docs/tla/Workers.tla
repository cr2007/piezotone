------------------------------ MODULE Workers ------------------------------
(* inBlocks in pitch.go and its use in FromPCM. min(GOMAXPROCS, blocks)    *)
(* workers start. Each worker gets its own buffers from worker(), then     *)
(* takes blocks of B frames with an atomic fetch-and-add on next. At the   *)
(* end of each block it adds its voiced count and best contrast to the     *)
(* shared values under the mutex. Contrast[i] is the contrast of frame     *)
(* i - 1. A frame is voiced when its contrast is >= V. B and W (GOMAXPROCS) *)
(* are chosen from Bs and Ws.                                               *)
EXTENDS Integers, Sequences, FiniteSets

CONSTANTS V, Bs, Ws

Contrast == <<2, 0, 1, 2, 1>>

N == Len(Contrast)
Frames == 0..N - 1
Max(a, b) == IF a > b THEN a ELSE b
Min(a, b) == IF a < b THEN a ELSE b
MaxW == CHOOSE x \in Ws : \A y \in Ws : y <= x
Slots == 1..MaxW

RECURSIVE MaxOf(_)
MaxOf(S) == IF S = {} THEN 0 ELSE LET x == CHOOSE y \in S : TRUE IN Max(x, MaxOf(S \ {x}))

WantVoiced == Cardinality({i \in Frames : Contrast[i + 1] >= V})
WantBest == MaxOf({Contrast[i + 1] : i \in Frames})

VARIABLES b, w, pc, next, to, cur, lv, lm, reg, lock, total, best, count, buf, bufs
vars == <<b, w, pc, next, to, cur, lv, lm, reg, lock, total, best, count, buf, bufs>>

Active == 1..Min(w, (N + b - 1) \div b)

Init ==
    /\ b \in Bs /\ w \in Ws
    /\ pc = [k \in Slots |-> IF k <= Min(w, (N + b - 1) \div b) THEN "alloc" ELSE "off"]
    /\ next = 0 /\ to = [k \in Slots |-> 0] /\ cur = [k \in Slots |-> 0]
    /\ lv = [k \in Slots |-> 0] /\ lm = [k \in Slots |-> 0]
    /\ reg = [k \in Slots |-> <<0, 0>>] /\ lock = 0 /\ total = 0 /\ best = 0
    /\ count = [i \in Frames |-> 0] /\ buf = [k \in Slots |-> 0] /\ bufs = 0

Alloc(k) ==
    /\ pc[k] = "alloc"
    /\ bufs' = bufs + 1 /\ buf' = [buf EXCEPT ![k] = bufs + 1]
    /\ pc' = [pc EXCEPT ![k] = "fetch"]
    /\ UNCHANGED <<b, w, next, to, cur, lv, lm, reg, lock, total, best, count>>

Fetch(k) ==
    /\ pc[k] = "fetch"
    /\ next' = next + b
    /\ IF next < N
       THEN /\ pc' = [pc EXCEPT ![k] = "work"]
            /\ cur' = [cur EXCEPT ![k] = next] /\ to' = [to EXCEPT ![k] = Min(next + b, N)]
            /\ lv' = [lv EXCEPT ![k] = 0] /\ lm' = [lm EXCEPT ![k] = 0]
       ELSE pc' = [pc EXCEPT ![k] = "done"] /\ UNCHANGED <<cur, to, lv, lm>>
    /\ UNCHANGED <<b, w, reg, lock, total, best, count, buf, bufs>>

Work(k) ==
    LET i == cur[k] IN
    /\ pc[k] = "work"
    /\ count' = [count EXCEPT ![i] = @ + 1]
    /\ lv' = [lv EXCEPT ![k] = @ + (IF Contrast[i + 1] >= V THEN 1 ELSE 0)]
    /\ lm' = [lm EXCEPT ![k] = Max(@, Contrast[i + 1])]
    /\ cur' = [cur EXCEPT ![k] = i + 1]
    /\ pc' = [pc EXCEPT ![k] = IF i + 1 = to[k] THEN "lock" ELSE "work"]
    /\ UNCHANGED <<b, w, next, to, reg, lock, total, best, buf, bufs>>

Lock(k) ==
    /\ pc[k] = "lock" /\ lock = 0
    /\ lock' = k /\ pc' = [pc EXCEPT ![k] = "read"]
    /\ UNCHANGED <<b, w, next, to, cur, lv, lm, reg, total, best, count, buf, bufs>>

Read(k) ==
    /\ pc[k] = "read"
    /\ reg' = [reg EXCEPT ![k] = <<total, best>>] /\ pc' = [pc EXCEPT ![k] = "write"]
    /\ UNCHANGED <<b, w, next, to, cur, lv, lm, lock, total, best, count, buf, bufs>>

Write(k) ==
    /\ pc[k] = "write"
    /\ total' = reg[k][1] + lv[k] /\ best' = Max(reg[k][2], lm[k])
    /\ lock' = 0 /\ pc' = [pc EXCEPT ![k] = "fetch"]
    /\ UNCHANGED <<b, w, next, to, cur, lv, lm, reg, count, buf, bufs>>

AllDone == \A k \in Active : pc[k] = "done"

Terminated == AllDone /\ UNCHANGED vars

Next == (\E k \in Slots : Alloc(k) \/ Fetch(k) \/ Work(k) \/ Lock(k) \/ Read(k) \/ Write(k))
        \/ Terminated
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)

NoFrameTwice == \A i \in Frames : count[i] <= 1

EveryFrameOnce == AllDone => \A i \in Frames : count[i] = 1

OwnBuffers == \A j, k \in Active :
                  j # k /\ pc[j] \notin {"alloc", "off"} /\ pc[k] \notin {"alloc", "off"}
                      => buf[j] # buf[k]

OneInMutex == Cardinality({k \in Slots : pc[k] \in {"read", "write"}}) <= 1

SameResult == AllDone => total = WantVoiced /\ best = WantBest

Termination == <>AllDone
=============================================================================
