import type { TimelineLane, TimelineProps } from '@/types';

// agendaFree is the lanes free on a day of the phone's agenda: neither
// taken by a record nor blocked by an imported calendar. With the records
// cut short ('records'), or the blocked dates cut short or unread
// ('blocks'), a lane that looks free may not be, so none is listed and
// unknown says why. A lane without a title is one the person may not
// read, whose blocked dates were not asked for: never free, as on Today.
export function agendaFree(
    data: Pick<TimelineProps, 'truncated' | 'blocksFailed' | 'blocksTruncated'>,
    lanes: TimelineLane[],
    taken: Set<string>,
    blocked: Set<string>,
): { free: TimelineLane[]; unknown: 'records' | 'blocks' | null } {
    if (data.truncated) {
        return { free: [], unknown: 'records' };
    }
    if (data.blocksFailed || data.blocksTruncated) {
        return { free: [], unknown: 'blocks' };
    }
    const free = lanes.filter((l) => l.id !== '' && l.title != null && !taken.has(l.id) && !blocked.has(l.id));
    return { free, unknown: null };
}
