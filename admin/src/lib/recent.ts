// The documents opened lately in this browser, newest first, for the
// command palette and home. They live in localStorage per user, so they
// survive a reload but never leave the browser. Private windows and
// blocked storage simply remember nothing.

export interface RecentDocument {
    collection: string;
    id: string;
    // The title when it was last opened; the list shows it as it was.
    title: string;
    // When it was last opened, as an ISO date.
    at: string;
}

const limit = 8;

function key(user: string): string {
    return `pannier.recent.${user}`;
}

export function readRecent(user: string): RecentDocument[] {
    try {
        const saved: unknown = JSON.parse(localStorage.getItem(key(user)) ?? '[]');
        if (!Array.isArray(saved)) {
            return [];
        }
        return saved.filter(
            (d): d is RecentDocument =>
                typeof d === 'object' &&
                d !== null &&
                typeof d.collection === 'string' &&
                typeof d.id === 'string' &&
                typeof d.title === 'string' &&
                typeof d.at === 'string',
        );
    } catch {
        return [];
    }
}

// rememberDocument puts a document at the top of the user's recent list.
export function rememberDocument(user: string, doc: Omit<RecentDocument, 'at'>) {
    const rest = readRecent(user).filter((d) => !(d.collection === doc.collection && d.id === doc.id));
    const next = [{ ...doc, at: new Date().toISOString() }, ...rest].slice(0, limit);
    try {
        localStorage.setItem(key(user), JSON.stringify(next));
    } catch {
        // Nothing to do: the list is a convenience.
    }
}

// forgetDocument takes a document off the list, such as one found deleted.
export function forgetDocument(user: string, collection: string, id: string) {
    const all = readRecent(user);
    const rest = all.filter((d) => !(d.collection === collection && d.id === id));
    if (rest.length === all.length) {
        return;
    }
    try {
        localStorage.setItem(key(user), JSON.stringify(rest));
    } catch {
        // As above.
    }
}
