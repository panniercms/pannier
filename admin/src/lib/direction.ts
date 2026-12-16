// Right to left (ADR 0036, section 7). <html dir> comes from the language
// registry; the layout follows it through logical CSS (start/end). Code that
// reads arrow keys or pointer positions uses these, so "next" is the way the
// text runs.

// isRtl tells whether el, or the page when el is missing, is laid out right
// to left.
export function isRtl(el?: Element | null): boolean {
    const node = el ?? document.documentElement;
    return getComputedStyle(node).direction === 'rtl';
}

// inlineArrow returns ArrowLeft and ArrowRight as they would be in a
// left-to-right page: right to left, ArrowLeft goes forward (to the end), so
// it comes back as ArrowRight. Every other key is returned as it is. Handlers
// then read 'ArrowRight' as "forward, deeper, next".
export function inlineArrow(key: string, rtl: boolean): string {
    if (!rtl) {
        return key;
    }
    if (key === 'ArrowLeft') {
        return 'ArrowRight';
    }
    if (key === 'ArrowRight') {
        return 'ArrowLeft';
    }
    return key;
}
