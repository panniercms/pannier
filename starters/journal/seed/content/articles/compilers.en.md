In the early 1950s, programming a computer meant writing in the machine's own codes: numbers for instructions, numbers for addresses, every detail worked out by hand. It was slow and error-prone, and every program was tied to one kind of machine.

A compiler changes that. It is a program that translates instructions written in a language people can read into the codes a machine runs.

## Letting the machine do the work

In 1952 Grace Hopper, working on the UNIVAC I at Remington Rand, wrote a system called A-0. It took a list of calls to routines kept in a library, found them and assembled them into a single program. She called it a compiler, because it compiled a program from parts. It was closer to what we would now call a linker, but the idea underneath was the important one: let the computer do the tedious work of preparing programs.

Not everyone was convinced. Many people at the time believed that computers could only do arithmetic, and that writing programs was a job for people, not for machines.

## Words instead of numbers

Hopper's team went on to build FLOW-MATIC, released in the late 1950s, which let business programs be written with English words such as `COMPARE` and `TRANSFER`. Her view was that the people who worked with data, not only mathematicians, should be able to write programs.

At IBM, a team led by John Backus was working on a language for scientific calculation. FORTRAN, short for Formula Translation, was released for the IBM 704 in 1957. Its compiler was the real achievement: it produced programs that ran nearly as fast as those written by hand, which persuaded sceptical programmers to use it. A small FORTRAN program of that era looked something like this:

```fortran
C     AREA OF A CIRCLE
      READ 10, R
   10 FORMAT (F10.4)
      A = 3.14159 * R ** 2
      PRINT 20, R, A
   20 FORMAT (2F12.4)
      STOP
      END
```

The columns mattered, because the program was punched onto cards, one line per card.

## COBOL

In 1959 a committee of computer makers and users, with backing from the US Department of Defense, met to design a common language for business data processing. Drawing heavily on FLOW-MATIC, it produced COBOL. Its first specification was published in 1960, and before the year was out the same COBOL program had run on computers from two different manufacturers. A program could now outlive the machine it was written for.

## What compilers gave us

Compilers made programs portable, cheaper to write and easier to read. They also changed who could program. Almost every language since rests on the same idea: people should write for people, and the machine should do the translating.
