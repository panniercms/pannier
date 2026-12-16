// Decorative rich text images (ADR 0033, note of 2026-12-10). A rich text
// image with alt "" is decorative (ADR 0026), but every request the admin
// sends has its empty strings turned into null on the way in, which would
// make it use the library's alt text again. keepDecorative marks such an
// image with decorative: true as well, which the server stores as alt ""
// and does not keep.

// keepDecorative returns v with decorative: true on every rich text image
// whose alt is "", at any depth (a rich text field, or one inside a group
// or blocks item). Anything else is returned as it was, so a value without
// such an image is the same object.
export function keepDecorative<T>(v: T): T {
    return mark(v) as T;
}

function mark(v: unknown): unknown {
    if (Array.isArray(v)) {
        let changed = false;
        const out = v.map((item) => {
            const next = mark(item);
            changed ||= next !== item;
            return next;
        });
        return changed ? out : v;
    }
    if (typeof v !== 'object' || v === null) {
        return v;
    }
    const o = v as Record<string, unknown>;
    if (o.type === 'image' && isAttrs(o.attrs) && 'media' in o.attrs) {
        return o.attrs.alt === '' && o.attrs.decorative !== true
            ? { ...o, attrs: { ...o.attrs, decorative: true } }
            : v;
    }
    let changed = false;
    const out: Record<string, unknown> = {};
    for (const [k, item] of Object.entries(o)) {
        const next = mark(item);
        changed ||= next !== item;
        out[k] = next;
    }
    return changed ? out : v;
}

function isAttrs(v: unknown): v is Record<string, unknown> {
    return typeof v === 'object' && v !== null && !Array.isArray(v);
}
