// Fails when a pair of colour tokens in src/app.css drops below its WCAG 2.2
// AA contrast threshold, in the light theme (:root) or the dark one (.dark).
//
// It reads the oklch() values from app.css itself, converts them to sRGB the
// way a browser does (oklch -> OKLab -> linear sRGB, clipped to the gamut),
// composites translucent colours over the surface they sit on, and computes
// the WCAG relative-luminance ratio. No dependency.
//
//   4.5  text (1.4.3), including subtle, muted, placeholders and badges
//   3    large text, and non-text UI (1.4.11): field edges, toggles, the
//        focus ring, chart bars
//
// Tile and Avatar colours depend on a hue taken from a name, so they are
// checked for every whole hue from 0 to 359.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const css = fs
    .readFileSync(path.join(path.dirname(fileURLToPath(import.meta.url)), '..', 'src', 'app.css'), 'utf8')
    .replace(/\/\*[\s\S]*?\*\//g, '');

// tokensIn reads the custom properties of the first rule with this selector.
function tokensIn(selector) {
    const start = css.indexOf(`${selector} {`);
    if (start < 0) {
        throw new Error(`app.css has no "${selector}" rule`);
    }
    const body = css.slice(start, css.indexOf('\n}', start));
    const out = {};
    for (const m of body.matchAll(/--([\w-]+):\s*([^;]+);/g)) {
        out[m[1]] = m[2].trim();
    }
    return out;
}

const light = tokensIn(':root');
const themes = { light, dark: { ...light, ...tokensIn('.dark') } };

// --- Colour maths --------------------------------------------------------

// rgba is [r, g, b, alpha] with r, g, b gamma-encoded sRGB in 0..1.
function oklchToRgba(l, c, h, alpha = 1) {
    const a = c * Math.cos((h * Math.PI) / 180);
    const b = c * Math.sin((h * Math.PI) / 180);
    const l_ = (l + 0.3963377774 * a + 0.2158037573 * b) ** 3;
    const m_ = (l - 0.1055613458 * a - 0.0638541728 * b) ** 3;
    const s_ = (l - 0.0894841775 * a - 1.291485548 * b) ** 3;
    const lin = [
        4.0767416621 * l_ - 3.3077115913 * m_ + 0.2309699292 * s_,
        -1.2684380046 * l_ + 2.6097574011 * m_ - 0.3413193965 * s_,
        -0.0041960863 * l_ - 0.7034186147 * m_ + 1.707614701 * s_,
    ];
    const encode = (x) => (x <= 0.0031308 ? 12.92 * x : 1.055 * x ** (1 / 2.4) - 0.055);
    return [...lin.map((x) => Math.min(1, Math.max(0, encode(Math.max(0, x))))), alpha];
}

// parse reads "oklch(L C H)" or "oklch(L C H / A)", or a var() of a token.
function parse(value, tokens) {
    const v = value.trim();
    const ref = v.match(/^var\(--([\w-]+)\)$/);
    if (ref) {
        return parse(tokens[ref[1]], tokens);
    }
    const m = v.match(/^oklch\(\s*([\d.]+)\s+([\d.]+)\s+([\d.]+)\s*(?:\/\s*([\d.]+)\s*)?\)$/);
    if (!m) {
        throw new Error(`cannot read colour "${value}"`);
    }
    return oklchToRgba(+m[1], +m[2], +m[3], m[4] === undefined ? 1 : +m[4]);
}

// over composites a colour over an opaque one, as the browser does in sRGB.
function over([r, g, b, a], [r2, g2, b2]) {
    return [r * a + r2 * (1 - a), g * a + g2 * (1 - a), b * a + b2 * (1 - a), 1];
}

function luminance([r, g, b]) {
    const lin = (x) => (x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4);
    return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

function ratio(a, b) {
    const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p);
    return (x + 0.05) / (y + 0.05);
}

// --- The pairs that must pass ---------------------------------------------

// Every surface a piece of text or a control can sit on. The sidebar redefines
// --hover as --shell-hover and --accent-soft as --shell-active.
const pageSurfaces = ['surface', 'raised', 'canvas', 'hover'];
const allSurfaces = [...pageSurfaces, 'shell', 'shell-hover'];

// [foreground, backgrounds, threshold, what]. A background may be "a on b",
// a translucent token composited over another.
/** @type {[string, string[], number, string][]} */
const pairs = [
    ['fg', [...allSurfaces, 'shell-active', 'accent-soft'], 4.5, 'body text'],
    ['muted', [...allSurfaces, 'accent-soft'], 4.5, 'secondary text'],
    ['subtle', allSurfaces, 4.5, 'hints, counts, captions, placeholders'],
    ['accent-fg', ['accent', 'accent-hover'], 4.5, 'primary button text'],
    ['accent-text', ['accent-soft', 'shell-active', ...allSurfaces], 4.5, 'selected item, links'],
    ['accent', pageSurfaces, 4.5, 'check marks and drop hints in the accent'],
    ['white', ['danger-solid'], 4.5, 'danger button text'],
    ['danger', [...pageSurfaces, 'danger-soft on surface', 'danger-soft on raised'], 4.5, 'danger text and badge'],
    ['success', [...pageSurfaces, 'success-soft on surface', 'success-soft on raised'], 4.5, 'success text and badge'],
    ['warning', [...pageSurfaces, 'warning-soft on surface', 'warning-soft on raised'], 4.5, 'warning text and badge'],
    ['accent-text', ['accent-soft on hover'], 4.5, 'badge on a hovered row'],
    ['muted', ['hover on accent-soft'], 4.5, 'neutral badge in the palette’s chosen row'],
    ['line-field', ['surface', 'raised', 'canvas'], 3, 'text input and select edge (1.4.11)'],
    ['accent', [...allSurfaces, 'shell-active', 'accent-soft'], 3, 'focus ring (1.4.11, 2.4.7)'],
    ['accent', ['surface', 'raised'], 3, 'switch on, checkbox, changed-field bar'],
    ['line-field', ['surface', 'raised'], 3, 'switch off'],
    ['chart-1', ['surface', 'hover'], 3, 'chart bars, first series'],
    ['chart-2', ['surface', 'hover'], 3, 'chart bars, second series'],
    ['chart-1', ['chart-2'], 3, 'chart series told apart from each other'],
];

function resolve(name, tokens) {
    if (name === 'white') {
        return [1, 1, 1, 1];
    }
    const [top, , under] = name.split(' ');
    const colour = parse(`var(--${top})`, tokens);
    return under ? over(colour, resolve(under, tokens)) : colour;
}

const failures = [];
let checked = 0;
for (const [theme, tokens] of Object.entries(themes)) {
    for (const [fg, bgs, min, what] of pairs) {
        for (const bg of bgs) {
            const back = resolve(bg, tokens);
            const r = ratio(over(resolve(fg, tokens), back), back);
            checked++;
            if (r < min) {
                failures.push(`${theme}: --${fg} on --${bg} is ${r.toFixed(2)}:1, needs ${min}:1 (${what})`);
            }
        }
    }

    // Tile: --tile-fg text on --tile-bg, the hue from the collection's name.
    // Avatar: white initials on --avatar-bg.
    const [tileBg, tileFg, avatarBg] = ['tile-bg', 'tile-fg', 'avatar-bg'].map((t) =>
        tokens[t].split(/\s+/).map(Number),
    );
    let worstTile = Infinity;
    let worstAvatar = Infinity;
    for (let h = 0; h < 360; h++) {
        worstTile = Math.min(
            worstTile,
            ratio(oklchToRgba(tileFg[0], tileFg[1], h), oklchToRgba(tileBg[0], tileBg[1], h)),
        );
        worstAvatar = Math.min(worstAvatar, ratio([1, 1, 1, 1], oklchToRgba(avatarBg[0], avatarBg[1], h)));
        checked += 2;
    }
    if (worstTile < 4.5) {
        failures.push(
            `${theme}: a collection tile's letter is ${worstTile.toFixed(2)}:1 at its worst hue, needs 4.5:1`,
        );
    }
    if (worstAvatar < 4.5) {
        failures.push(`${theme}: an avatar's initials are ${worstAvatar.toFixed(2)}:1 at its worst hue, needs 4.5:1`);
    }
    if (process.argv.includes('--verbose')) {
        console.log(`${theme}: tile ${worstTile.toFixed(2)}:1, avatar ${worstAvatar.toFixed(2)}:1 at worst`);
    }
}

if (process.argv.includes('--verbose')) {
    for (const [theme, tokens] of Object.entries(themes)) {
        for (const [fg, bgs, min] of pairs) {
            const line = bgs.map((bg) => {
                const back = resolve(bg, tokens);
                return `${bg} ${ratio(over(resolve(fg, tokens), back), back).toFixed(2)}`;
            });
            console.log(`${theme.padEnd(5)} ${fg.padEnd(11)} ≥${min}  ${line.join(', ')}`);
        }
    }
}

if (failures.length > 0) {
    console.error(`${failures.length} colour pair(s) below WCAG 2.2 AA:\n  ${failures.join('\n  ')}`);
    process.exit(1);
}
console.log(`contrast: ${checked} colour pairs meet WCAG 2.2 AA in both themes.`);
