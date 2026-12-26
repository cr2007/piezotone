-------------------------------- MODULE CLI --------------------------------
(* cli and run in cmd/piezotone/main.go. Each stage has a nondeterministic  *)
(* result. Stderr is a sequence of line kinds. err is the error class that  *)
(* run returns. A decoder panic is a decode error (the recover in Decode).  *)
(* PartialWrites: a write can fail after some bytes. readInput refuses a    *)
(* file that is not regular or is past the input limit, before it reads.    *)
(* NoWarningWithNoSteps is a witness: TLC must find a state that breaks it  *)
(* (docs/tla/mutants.sh), so the Fit warnings print also with no step.      *)
EXTENDS Integers, Sequences

CONSTANTS PartialWrites

Formats == {"opendisplay", "rtttl", "midi"}

VARIABLES stage, format, err, output, stderr, exit
vars == <<stage, format, err, output, stderr, exit>>

Init ==
    /\ stage = "parse" /\ format = "none" /\ err = "none"
    /\ output = "none" /\ stderr = <<>> /\ exit = -1

Fail(e) == err' = e /\ stage' = "cli"

Go(s) == stage' = s /\ UNCHANGED err

Print(lines) == stderr' = stderr \o lines

Parse ==
    /\ stage = "parse"
    /\ \/ \E f \in Formats \cup {"other"} : format' = f /\ Go("args") /\ Print(<<>>)
       \/ Fail("help") /\ Print(<<"usage">>) /\ UNCHANGED format
       \/ Fail("flag") /\ Print(<<"flagMsg", "usage">>) /\ UNCHANGED format
    /\ UNCHANGED <<output, exit>>

Args ==
    /\ stage = "args"
    /\ \/ Go("format") /\ Print(<<>>)
       \/ Fail("args") /\ Print(<<"usage">>)
       \/ Fail("maxNotes") /\ Print(<<>>)
    /\ UNCHANGED <<format, output, exit>>

Format ==
    /\ stage = "format"
    /\ IF format \in Formats THEN Go("read") \/ Fail("sameFile") ELSE Fail("format")
    /\ UNCHANGED <<format, output, stderr, exit>>

Read ==
    /\ stage = "read"
    /\ \/ Go("convert")
       \/ Fail("read")
       \/ Fail("notRegular")
       \/ Fail("tooLarge")
    /\ UNCHANGED <<format, output, stderr, exit>>

Convert ==
    /\ stage = "convert"
    /\ \/ Go("encode")
       \/ Fail("fromMIDI")
       \/ Fail("decode")
       \/ Fail("noNotes")
       \/ Fail("fromPCM")
    /\ UNCHANGED <<format, output, stderr, exit>>

Warnings == Print(<<>>) \/ Print(<<"warn">>)

Encode ==
    /\ stage = "encode"
    /\ CASE format = "opendisplay" -> (Go("write") \/ Fail("noSteps")) /\ Warnings
         [] format = "rtttl" -> Go("write") /\ Warnings
         [] format = "midi" -> (Go("write") \/ Fail("midiWrite")) /\ Print(<<>>)
    /\ UNCHANGED <<format, output, exit>>

Write ==
    /\ stage = "write"
    /\ \/ output' = "full" /\ stage' = "done" /\ exit' = 0 /\ UNCHANGED err
       \/ Fail("write") /\ UNCHANGED <<output, exit>>
       \/ PartialWrites /\ output' = "partial" /\ Fail("write") /\ UNCHANGED exit
    /\ UNCHANGED <<format, stderr>>

Cli ==
    /\ stage = "cli"
    /\ Print((IF err \in {"help", "flag"} THEN <<>> ELSE <<"error">>)
             \o (IF err = "noNotes" THEN <<"hint">> ELSE <<>>))
    /\ exit' = IF err = "help" THEN 0 ELSE 2
    /\ stage' = "done"
    /\ UNCHANGED <<format, err, output>>

Terminated == stage = "done" /\ UNCHANGED vars

Next == Parse \/ Args \/ Format \/ Read \/ Convert \/ Encode \/ Write \/ Cli \/ Terminated
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)

ErrorLines == Len(SelectSeq(stderr, LAMBDA l : l \in {"flagMsg", "error"}))

ExactlyOne ==
    stage = "done" =>
        \/ output = "full" /\ ErrorLines = 0
        \/ output = "none" /\ ErrorLines = 1
        \/ output = "partial" /\ ErrorLines = 1 /\ err = "write"
        \/ err = "help" /\ output = "none" /\ stderr = <<"usage">>

HintIffNoNotes ==
    stage = "done" => ((\E i \in 1..Len(stderr) : stderr[i] = "hint") <=> err = "noNotes")

ExitCode ==
    stage = "done" => /\ exit \in {0, 2}
                      /\ exit = 0 <=> err \in {"none", "help"}

NoWarningWithNoSteps == ~(err = "noSteps" /\ \E i \in 1..Len(stderr) : stderr[i] = "warn")

Termination == <>(stage = "done")
=============================================================================
