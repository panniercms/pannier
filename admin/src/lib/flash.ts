// The shell toasts the message a handler flashed after a save
// (components/Studio.tsx). A view that says what a save did in a toast of
// its own, such as a restore in the comparison of versions with its Undo,
// mutes the next "saved" message while its request runs, so one change
// does not show two toasts. Errors are never muted.

let muted = 0;

export function muteSaved(on: boolean) {
    muted = Math.max(0, muted + (on ? 1 : -1));
}

export function savedMuted(): boolean {
    return muted > 0;
}
