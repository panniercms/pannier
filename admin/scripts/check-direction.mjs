// Fails when the admin uses a physical left/right style where a logical one
// (start/end) belongs, so the admin keeps working right to left (ADR 0036,
// section 7). In left-to-right languages the logical form looks the same.
//
// It flags:
//   - Tailwind classes in .ts/.tsx strings and in @apply: ml-/mr-, pl-/pr-,
//     left-/right-, text-left/right, rounded-l/r/tl/tr/bl/br, border-l/r,
//     float-/clear-left/right, scroll-ml/mr/pl/pr, origin-*left/right,
//     bg-/object-*left/right and translate-x-;
//   - keys of a JSX style={{…}} object: marginLeft, paddingRight, left,
//     borderLeft…, and textAlign or float set to 'left' or 'right';
//   - the same properties in .css files.
// A class under an ltr: or rtl: variant is direction-specific on purpose and
// passes. Anything else that must stay physical (a chart's x axis, centring
// with left-1/2 and -translate-x-1/2) carries `direction-ok: <why>` in a
// comment on the same or the previous line; the reason is required.
//
//   node scripts/check-direction.mjs          check
//   node scripts/check-direction.mjs --list   print the allowed exceptions
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import ts from 'typescript';

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', 'src');
const listOnly = process.argv.includes('--list');

// A value of a spacing or inset utility: 4, 0.5, 1/2, px, auto, full, [3px], (--x).
const value = String.raw`(\d+(\.\d+)?(\/\d+)?|px|auto|full|\[[^\]]*\]|\([^)]*\))`;
const physicalClass = [
    [new RegExp(String.raw`^(scroll-)?[mp][lr]-${value}$`), 'use ms-/me-/ps-/pe-'],
    [new RegExp(String.raw`^(left|right)-${value}$`), 'use start-/end-'],
    [/^text-(left|right)$/, 'use text-start/text-end'],
    [/^rounded-([lr]|tl|tr|bl|br)(-[\w.[\]()/-]+)?$/, 'use rounded-s/e/ss/se/es/ee'],
    [/^border-[lr](-[\w.[\]()/-]+)?$/, 'use border-s/border-e'],
    [/^(float|clear)-(left|right)$/, 'use float-start/end'],
    [/^origin-([a-z]+-)?(left|right)$/, 'mirror it under rtl:'],
    [/^(bg|object)-([a-z]+-)?(left|right)(-[a-z]+)?$/, 'mirror it under rtl:'],
    [new RegExp(String.raw`^translate-x-${value}$`), 'pair it with rtl: or mark it direction-ok'],
];
const physicalStyleKey =
    /^(margin|padding|border|scrollMargin|scrollPadding)(Left|Right)|^(left|right)$|^border(Top|Bottom)(Left|Right)Radius$/;
const physicalCss = [
    /(^|[\s;{])(margin|padding|border|scroll-margin|scroll-padding)-(left|right)\s*:/,
    /(^|[\s;{])(left|right)\s*:/,
    /(^|[\s;{])(text-align|float|clear)\s*:\s*(left|right)\b/,
    /(^|[\s;{])border-(top|bottom)-(left|right)-radius\s*:/,
];

function walk(dir) {
    return fs.readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
        const p = path.join(dir, e.name);
        if (e.isDirectory()) return e.name === 'locales' ? [] : walk(p);
        return /\.(tsx?|css)$/.test(e.name) && !/\.test\.tsx?$/.test(e.name) ? [p] : [];
    });
}

// The utility of a class without its variants (md:, hover:, [&>svg]:), its
// important mark and its minus sign; null when a variant is ltr: or rtl:.
function utility(token) {
    const parts = [];
    let depth = 0;
    let start = 0;
    for (let i = 0; i < token.length; i++) {
        const ch = token[i];
        if (ch === '[' || ch === '(') depth++;
        else if (ch === ']' || ch === ')') depth--;
        else if (ch === ':' && depth === 0) {
            parts.push(token.slice(start, i));
            start = i + 1;
        }
    }
    if (parts.some((v) => v === 'ltr' || v === 'rtl')) return null;
    return token.slice(start).replace(/^!|!$/g, '').replace(/^-/, '');
}

function classProblem(token) {
    const u = utility(token);
    if (!u) return null;
    for (const [re, fix] of physicalClass) if (re.test(u)) return `${token} (${fix})`;
    return null;
}

const problems = [];
const allowed = [];
for (const file of walk(root)) {
    const text = fs.readFileSync(file, 'utf8');
    const lines = text.split('\n');
    const rel = path.relative(path.join(root, '..'), file);
    // report records a finding at a 0-based line, unless that line or the one
    // above it says direction-ok with a reason.
    const report = (line, what) => {
        for (const l of [lines[line] ?? '', lines[line - 1] ?? '']) {
            const m = /direction-ok\b:?\s*(.*?)\s*(\*\/|\}|$)/.exec(l);
            if (!m) continue;
            if (m[1].length < 8) {
                problems.push(`${rel}:${line + 1}: ${what} — direction-ok needs a reason`);
            } else {
                allowed.push(`${rel}:${line + 1}: ${what} — ${m[1]}`);
            }
            return;
        }
        problems.push(`${rel}:${line + 1}: ${what}`);
    };
    const checkClasses = (s, line) => {
        for (const token of s.split(/\s+/)) {
            const p = token && classProblem(token);
            if (p) report(line, p);
        }
    };

    if (file.endsWith('.css')) {
        lines.forEach((l, i) => {
            const code = l.replace(/\/\*.*?\*\//g, '');
            const apply = /@apply\s+([^;]+)/.exec(code);
            if (apply) checkClasses(apply[1], i);
            for (const re of physicalCss) {
                const m = re.exec(code);
                if (m) report(i, `${m[0].trim()} (use the inline-start/end property)`);
            }
        });
        continue;
    }

    const sf = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
    const lineOf = (node) => sf.getLineAndCharacterOfPosition(node.getStart(sf)).line;
    const visit = (node) => {
        if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) {
            checkClasses(node.text, lineOf(node));
        } else if (ts.isTemplateHead(node) || ts.isTemplateMiddle(node) || ts.isTemplateTail(node)) {
            // A class split by ${} is not a whole token at the edges; those
            // are rare and still checked whole in the rest of the string.
            checkClasses(node.text, lineOf(node));
        } else if (
            ts.isJsxAttribute(node) &&
            node.name.getText(sf) === 'style' &&
            node.initializer &&
            ts.isJsxExpression(node.initializer) &&
            node.initializer.expression &&
            ts.isObjectLiteralExpression(node.initializer.expression)
        ) {
            for (const prop of node.initializer.expression.properties) {
                if (!ts.isPropertyAssignment(prop) && !ts.isShorthandPropertyAssignment(prop)) continue;
                const key = prop.name.getText(sf).replace(/['"]/g, '');
                const init = ts.isPropertyAssignment(prop) ? prop.initializer : null;
                if (physicalStyleKey.test(key)) {
                    report(lineOf(prop), `style ${key} (use the inline-start/end property)`);
                } else if (
                    /^(textAlign|float|clear)$/.test(key) &&
                    init &&
                    ts.isStringLiteral(init) &&
                    /^(left|right)$/.test(init.text)
                ) {
                    report(lineOf(prop), `style ${key}: '${init.text}' (use start/end)`);
                }
            }
        }
        ts.forEachChild(node, visit);
    };
    visit(sf);
}

if (listOnly) {
    console.log(allowed.join('\n'));
    process.exit(0);
}
if (problems.length > 0) {
    console.error(
        `direction: ${problems.length} physical left/right style(s); use start/end (docs/translating.md, Right to left):\n` +
            problems.join('\n'),
    );
    process.exit(1);
}
console.log(`direction: no physical left/right styles (${allowed.length} marked direction-ok)`);
