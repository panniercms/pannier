Every computer needs somewhere to keep the numbers it is working on. The first electronic machines used whatever could be made to work: rows of vacuum tubes, pulses of sound travelling through tubes of mercury, spots of charge on the face of a cathode-ray tube. All of them were expensive, fragile or awkward to use.

From the mid-1950s to the mid-1970s, most computers used something far simpler: thousands of tiny rings of magnetic material, threaded on a grid of wires.

## One ring, one bit

Each ring, called a core, was made of ferrite and measured a few millimetres across or less. It could be magnetised in one of two directions, clockwise or anticlockwise, and that direction stood for a 0 or a 1. Once set, it stayed set, with no power needed.

The trick was in how the wires were arranged. Each core sat where a horizontal wire crossed a vertical one. Sending half the current needed to flip a core along each of the two wires meant that only the core where they crossed received enough to change. Every other core on those wires got half, and stayed as it was. This arrangement, called coincident-current selection, let a machine reach any bit directly, as quickly as any other.

## Reading by writing

To read a core, the machine tried to set it to 0. If it already held 0, little happened. If it held 1, it flipped, and the change induced a small pulse in a third wire, the sense wire. Reading therefore destroyed the value, and the machine wrote it straight back. That read-then-restore cycle set the pace of the memory.

## Who made it

Several people worked on magnetic memory around 1950. An Wang developed ways of using magnetic cores to store and transfer data. Jay Forrester's group at MIT developed coincident-current core memory and installed it in the Whirlwind computer in 1953, where it proved faster and far more reliable than the memory it replaced.

Making core memory was handwork. Wires had to be threaded through thousands of cores, often under magnification, much of it by women working in factories. It took great patience and precision.

## What it left behind

Semiconductor memory chips arrived in the early 1970s and were soon cheaper and denser. By the end of the decade core memory was disappearing from new machines.

It left a few things behind:

- the habit, in some places, of calling main memory "core"
- the phrase "core dump", for a copy of a program's memory written out when it crashes
- the expectation that any part of memory can be reached as quickly as any other

The next time a program crashes and leaves a core dump behind, it is remembering a grid of little rings.
