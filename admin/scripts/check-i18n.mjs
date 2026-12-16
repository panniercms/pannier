// Fails when a .tsx file has user-visible text that is not wrapped in t().
//
// It flags, using the TypeScript parser:
//   - JSX text with letters (<p>Save</p>)
//   - string literals and template literals in JSX expression containers
//     ({'Save'}, {cond ? 'On' : 'Off'}) and in the attributes title,
//     placeholder, aria-label, alt, label and aria-description
// Put `i18n-ignore` in a comment on the same or the previous line for text that
// must stay literal (for example a key name inside <kbd>).
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import ts from 'typescript';

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', 'src');
const textAttrs = new Set(['title', 'placeholder', 'aria-label', 'alt', 'label', 'aria-description']);
const hasLetters = (s) => /\p{L}/u.test(s);

function walk(dir) {
    return fs.readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
        const p = path.join(dir, e.name);
        return e.isDirectory() ? walk(p) : p.endsWith('.tsx') ? [p] : [];
    });
}

const problems = [];
for (const file of walk(root)) {
    const text = fs.readFileSync(file, 'utf8');
    const lines = text.split('\n');
    const sf = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
    const report = (node, what) => {
        const { line } = sf.getLineAndCharacterOfPosition(node.getStart(sf));
        if (/i18n-ignore/.test(lines[line] ?? '') || /i18n-ignore/.test(lines[line - 1] ?? '')) return;
        problems.push(`${path.relative(path.join(root, '..'), file)}:${line + 1}: ${what}`);
    };
    // literalsIn finds string literals that can end up on screen from an
    // expression, looking through ?:, &&, || and parentheses only.
    const literalsIn = (expr, out = []) => {
        if (ts.isStringLiteral(expr) || ts.isNoSubstitutionTemplateLiteral(expr) || ts.isTemplateExpression(expr)) {
            out.push(expr);
        } else if (ts.isParenthesizedExpression(expr)) {
            literalsIn(expr.expression, out);
        } else if (ts.isConditionalExpression(expr)) {
            literalsIn(expr.whenTrue, out);
            literalsIn(expr.whenFalse, out);
        } else if (
            ts.isBinaryExpression(expr) &&
            [
                ts.SyntaxKind.AmpersandAmpersandToken,
                ts.SyntaxKind.BarBarToken,
                ts.SyntaxKind.QuestionQuestionToken,
            ].includes(expr.operatorToken.kind)
        ) {
            literalsIn(expr.left, out);
            literalsIn(expr.right, out);
        }
        return out;
    };
    // The fixed text of a literal; for a template, the text between its ${}.
    const litText = (lit) =>
        ts.isTemplateExpression(lit)
            ? lit.head.text + lit.templateSpans.map((span) => span.literal.text).join('')
            : lit.text;
    const visit = (node) => {
        if (ts.isJsxText(node) && hasLetters(node.text)) {
            report(node, `JSX text: ${node.text.trim().slice(0, 50)}`);
        } else if (ts.isJsxExpression(node) && node.expression && !ts.isJsxAttribute(node.parent)) {
            for (const lit of literalsIn(node.expression)) {
                if (hasLetters(litText(lit))) report(lit, `literal in JSX: ${litText(lit).slice(0, 50)}`);
            }
        } else if (ts.isJsxAttribute(node) && textAttrs.has(node.name.getText(sf)) && node.initializer) {
            const init = node.initializer;
            const lits = ts.isStringLiteral(init)
                ? [init]
                : ts.isJsxExpression(init) && init.expression
                  ? literalsIn(init.expression)
                  : [];
            for (const lit of lits) {
                if (hasLetters(litText(lit))) report(lit, `${node.name.getText(sf)}="${litText(lit).slice(0, 50)}"`);
            }
        }
        ts.forEachChild(node, visit);
    };
    visit(sf);
}

if (problems.length > 0) {
    console.error(`i18n: ${problems.length} user-visible string(s) not wrapped in t():\n` + problems.join('\n'));
    process.exit(1);
}
console.log('i18n: no untranslated JSX strings');
