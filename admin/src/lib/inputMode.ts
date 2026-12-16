// The strong focus ring is for people moving through the admin with the
// keyboard (WCAG 2.4.7). Browsers also show :focus-visible on every text
// field that is clicked, and on whatever a script focuses after any key
// was pressed (typing, Cmd+S), which a mouse user reads as noise. So the
// admin keeps its own note of how someone is moving: Tab, or an arrow,
// Home, End or Page key outside a text field, means the keyboard, until
// the next press of a mouse, pen or finger. <html data-nav="keys"> turns
// the strong ring on (app.css: the key-focus and key-visible variants).
// Until then a text field shows a darker border where the cursor is.

const moveKeys = new Set([
    'Tab',
    'ArrowUp',
    'ArrowDown',
    'ArrowLeft',
    'ArrowRight',
    'Home',
    'End',
    'PageUp',
    'PageDown',
]);

function editable(target: EventTarget | null): boolean {
    if (!(target instanceof HTMLElement)) {
        return false;
    }
    if (target.isContentEditable || target instanceof HTMLTextAreaElement) {
        return true;
    }
    return (
        target instanceof HTMLInputElement &&
        !['checkbox', 'radio', 'button', 'submit', 'reset', 'range', 'color', 'file'].includes(target.type)
    );
}

export function installInputMode(root: HTMLElement = document.documentElement) {
    const set = (mode: 'keys' | 'pointer') => {
        if (root.dataset.nav !== mode) {
            root.dataset.nav = mode;
        }
    };
    document.addEventListener(
        'keydown',
        (event) => {
            if (event.key === 'Tab' || (moveKeys.has(event.key) && !editable(event.target))) {
                set('keys');
            }
        },
        true,
    );
    document.addEventListener('pointerdown', () => set('pointer'), true);
}
