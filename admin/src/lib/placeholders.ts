// Placeholders in site strings (ADR 0040): {name} in a string's text,
// which a template fills in. The string translation screen (ADR 0046)
// warns when a translation drops one its source has, or names one the
// source does not (a misspelling, usually). It is the check
// internal/sitestrings makes on the server, for an import.

const placeholder = /\{([A-Za-z_][A-Za-z0-9_]*)\}/g;

// placeholders lists the placeholders of text, each once, in order.
export function placeholders(text: string): string[] {
    const out: string[] = [];
    for (const m of text.matchAll(placeholder)) {
        if (!out.includes(m[1])) {
            out.push(m[1]);
        }
    }
    return out;
}

// placeholderProblems compares a translation's placeholders with its
// source's: missing are in the source only, unknown in the translation
// only. An empty translation has none.
export function placeholderProblems(source: string, translation: string): { missing: string[]; unknown: string[] } {
    if (translation === '') {
        return { missing: [], unknown: [] };
    }
    const want = placeholders(source);
    const have = placeholders(translation);
    return {
        missing: want.filter((name) => !have.includes(name)),
        unknown: have.filter((name) => !want.includes(name)),
    };
}
