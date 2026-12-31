------------------------------ MODULE Workers ------------------------------
(* inBlocks in pitch.go. min(GOMAXPROCS, blocks) workers start. Each       *)
(* worker gets its own buffers from worker(), then takes blocks of B frames*)
(* with an atomic fetch-and-add on next. A worker writes only the results  *)
(* of its own frames; FromPCM reads them after the last worker, so the     *)
(* order of the workers does not change them. B and W (GOMAXPROCS) are     *)
(* chosen from Bs and Ws.                                                  *)
EXTENDS Integers, FiniteSets

CONSTANTS N, Bs, Ws

Frames == 0..N - 1
Min(a, b) == IF a < b THEN a ELSE b
MaxW == CHOOSE x \in Ws : \A y \in Ws : y <= x
Slots == 1..MaxW

VARIABLES b, w, pc, next, to, cur, count, buf, bufs
vars == <<b, w, pc, next, to, cur, count, buf, bufs>>

Active == 1..Min(w, (N + b - 1) \div b)

Init ==
    /\ b \in Bs /\ w \in Ws
    /\ pc = [k \in Slots |-> IF k <= Min(w, (N + b - 1) \div b) THEN "alloc" ELSE "off"]
    /\ next = 0 /\ to = [k \in Slots |-> 0] /\ cur = [k \in Slots |-> 0]
    /\ count = [i \in Frames |-> 0] /\ buf = [k \in Slots |-> 0] /\ bufs = 0

Alloc(k) ==
    /\ pc[k] = "alloc"
    /\ bufs' = bufs + 1 /\ buf' = [buf EXCEPT ![k] = bufs + 1]
    /\ pc' = [pc EXCEPT ![k] = "fetch"]
    /\ UNCHANGED <<b, w, next, to, cur, count>>

Fetch(k) ==
    /\ pc[k] = "fetch"
    /\ next' = next + b
    /\ IF next < N
       THEN /\ pc' = [pc EXCEPT ![k] = "work"]
            /\ cur' = [cur EXCEPT ![k] = next] /\ to' = [to EXCEPT ![k] = Min(next + b, N)]
       ELSE pc' = [pc EXCEPT ![k] = "done"] /\ UNCHANGED <<cur, to>>
    /\ UNCHANGED <<b, w, count, buf, bufs>>

Work(k) ==
    LET i == cur[k] IN
    /\ pc[k] = "work"
    /\ count' = [count EXCEPT ![i] = @ + 1]
    /\ cur' = [cur EXCEPT ![k] = i + 1]
    /\ pc' = [pc EXCEPT ![k] = IF i + 1 = to[k] THEN "fetch" ELSE "work"]
    /\ UNCHANGED <<b, w, next, to, buf, bufs>>

AllDone == \A k \in Active : pc[k] = "done"

Terminated == AllDone /\ UNCHANGED vars

Next == (\E k \in Slots : Alloc(k) \/ Fetch(k) \/ Work(k)) \/ Terminated
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)

NoFrameTwice == \A i \in Frames : count[i] <= 1

EveryFrameOnce == AllDone => \A i \in Frames : count[i] = 1

OwnBuffers == \A j, k \in Active :
                  j # k /\ pc[j] \notin {"alloc", "off"} /\ pc[k] \notin {"alloc", "off"}
                      => buf[j] # buf[k]

Termination == <>AllDone
=============================================================================
