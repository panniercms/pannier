// Measuring a search result (ADR 0033). Results cut a title at about 600
// pixels and a description at about two lines, some 920 pixels on a
// desktop, so the editor's preview measures the text in the font sizes
// results use and shows what would be cut. These are guidance, never
// validation: search engines set no limit and rewrite titles.

// The widths and fonts a result is measured in.
export const titleLimit = 600;
export const descriptionLimit = 920;
export const titleFont = '20px Arial, sans-serif';
export const descriptionFont = '14px Arial, sans-serif';

// A Measure returns how many pixels wide a text is.
export type Measure = (text: string) => number;

// Fit is a text split where it stops fitting.
export interface Fit {
    // The part that fits, and the part past the limit.
    shown: string;
    rest: string;
    // The whole text's width in pixels, and its length in characters.
    width: number;
    chars: number;
}

// fit splits text at the last character that ends within limit pixels.
// It measures prefixes, so a narrow letter after a wide one is measured
// as the font draws them together.
export function fit(text: string, limit: number, measure: Measure): Fit {
    const chars = Array.from(text);
    const width = measure(text);
    if (width <= limit) {
        return { shown: text, rest: '', width, chars: chars.length };
    }
    // The longest prefix that fits, by binary search: widths grow with
    // length.
    let lo = 0;
    let hi = chars.length;
    while (lo < hi) {
        const mid = Math.ceil((lo + hi) / 2);
        if (measure(chars.slice(0, mid).join('')) <= limit) {
            lo = mid;
        } else {
            hi = mid - 1;
        }
    }
    return { shown: chars.slice(0, lo).join(''), rest: chars.slice(lo).join(''), width, chars: chars.length };
}

// canvasMeasure measures text in a CSS font with a canvas. Without one
// (a test, or a browser that refuses), it guesses half the font size per
// character.
export function canvasMeasure(font: string): Measure {
    const size = Number.parseFloat(font) || 16;
    let context: CanvasRenderingContext2D | null = null;
    try {
        context = typeof document === 'undefined' ? null : document.createElement('canvas').getContext('2d');
    } catch {
        context = null;
    }
    if (!context) {
        return (text) => Array.from(text).length * size * 0.5;
    }
    const ctx = context;
    ctx.font = font;
    return (text) => ctx.measureText(text).width;
}

// breadcrumb writes a URL the way results show it: the host, then each
// part of the path, as "example.com › articles › the-harbour".
export function breadcrumb(url: string): string {
    let parsed: URL;
    try {
        parsed = new URL(url);
    } catch {
        return url;
    }
    const parts = parsed.pathname
        .split('/')
        .filter(Boolean)
        .map((part) => {
            try {
                return decodeURIComponent(part);
            } catch {
                return part;
            }
        });
    return [parsed.host, ...parts].join(' › ');
}
