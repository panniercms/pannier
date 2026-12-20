// The timeline's grid of days (ideas #41), apart from the drawing so it can
// be tested: which days and bars the keyboard stops on in a lane, which
// days can be chosen for a new record, and how far a choice reaches.

// GridItem is what a lane shows over its days: a record's bar, or a range
// an imported calendar blocks. Columns are day indexes in the range shown,
// from included, to excluded.
export interface GridItem {
    id: string;
    from: number;
    to: number;
    track: number;
    // A record, which the keyboard stops on; a blocked range is not one.
    record: boolean;
    // Whether it keeps its days from being chosen: a record that holds
    // its lane (as NoOverlap counts it), or a blocked range.
    holds: boolean;
}

export type GridStop = { kind: 'day'; day: number } | { kind: 'bar'; item: GridItem };

// stopsOf is a lane's stops in order: each day no record covers (when the
// lane has days to stop on), and each record once, at its first column.
// A day under a record that leaves its lane free (a cancelled stay) is the
// record's: its bar covers it.
export function stopsOf(items: GridItem[], days: number, withDays: boolean): GridStop[] {
    const records = items.filter((i) => i.record);
    const out: { at: number; track: number; stop: GridStop }[] = [];
    if (withDays) {
        for (let d = 0; d < days; d++) {
            if (!records.some((r) => r.from <= d && d < r.to)) {
                out.push({ at: d, track: -1, stop: { kind: 'day', day: d } });
            }
        }
    }
    for (const r of records) {
        out.push({ at: r.from, track: r.track, stop: { kind: 'bar', item: r } });
    }
    return out.sort((a, b) => a.at - b.at || a.track - b.track).map((s) => s.stop);
}

// holders are, for each day, what keeps it from being chosen, or null when
// it is free.
export function holders(items: GridItem[], days: number): (GridItem | null)[] {
    return Array.from({ length: days }, (_, d) => items.find((i) => i.holds && i.from <= d && d < i.to) ?? null);
}

// reach is how far a choice that starts on anchor (a free day) goes toward
// target: up to target, or to the last free day before a day something
// holds, which it names.
export function reach(
    held: (GridItem | null)[],
    anchor: number,
    target: number,
): { end: number; stop: GridItem | null } {
    const step = target < anchor ? -1 : 1;
    let end = anchor;
    const last = Math.max(0, Math.min(held.length - 1, target));
    while (end !== last) {
        const next = end + step;
        const holder = held[next];
        if (holder) {
            return { end, stop: holder };
        }
        end = next;
    }
    return { end, stop: null };
}

// stopAt is the stop of a lane at column c: the free day, or the lowest
// bar over it; else the nearest stop.
export function stopAt(stops: GridStop[], c: number): GridStop | undefined {
    const span = (s: GridStop) => (s.kind === 'day' ? [s.day, s.day + 1] : [s.item.from, s.item.to]);
    const over = stops.find((s) => {
        const [from, to] = span(s);
        return from! <= c && c < to!;
    });
    if (over) {
        return over;
    }
    let best: GridStop | undefined;
    let distance = Infinity;
    for (const s of stops) {
        const [from, to] = span(s);
        const d = c < from! ? from! - c : c - (to! - 1);
        if (d < distance) {
            best = s;
            distance = d;
        }
    }
    return best;
}
